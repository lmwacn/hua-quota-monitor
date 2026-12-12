package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var errWindowsReopen = errors.New("无法安全重连，请正常退出并重新打开 Codex")

type winServer struct {
	pid, parent uint32
	created     windows.Filetime
}

func (s winServer) started() time.Time { return time.Unix(0, s.created.Nanoseconds()) }

// Restart Manager 只查询状态库占用者，不调用关停应用接口。
func (s winServer) holdsHome(home string) bool {
	dll := windows.NewLazySystemDLL("rstrtmgr.dll")
	var session uint32
	var key [33]uint16
	if code, _, _ := dll.NewProc("RmStartSession").Call(uintptr(unsafe.Pointer(&session)), 0, uintptr(unsafe.Pointer(&key[0]))); code != 0 {
		return false
	}
	defer dll.NewProc("RmEndSession").Call(uintptr(session))
	name, err := windows.UTF16PtrFromString(filepath.Join(home, "state_5.sqlite"))
	if err != nil {
		return false
	}
	if code, _, _ := dll.NewProc("RmRegisterResources").Call(uintptr(session), 1, uintptr(unsafe.Pointer(&name)), 0, 0, 0, 0); code != 0 {
		return false
	}
	// RM_PROCESS_INFO 以 RM_UNIQUE_PROCESS (PID + 进程创建时间) 开头。
	var owners [32]struct {
		PID                                uint32
		Created                            windows.Filetime
		AppName                            [256]uint16
		Service                            [64]uint16
		Kind, Status, Session, Restartable uint32
	}
	var need, reboot uint32
	count := uint32(len(owners))
	if code, _, _ := dll.NewProc("RmGetList").Call(uintptr(session), uintptr(unsafe.Pointer(&need)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&owners[0])), uintptr(unsafe.Pointer(&reboot))); code != 0 {
		return false
	}
	for _, p := range owners[:count] {
		if p.PID == s.pid && p.Created == s.created {
			return true
		}
	}
	return false
}

func winProcessInfo(h windows.Handle) (string, windows.Filetime, error) {
	var created, exit, kernel, user windows.Filetime
	var token windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token); err != nil {
		return "", created, err
	}
	defer token.Close()
	other, err := token.GetTokenUser()
	if err != nil {
		return "", created, err
	}
	me, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || !other.User.Sid.Equals(me.User.Sid) {
		return "", created, errWindowsReopen
	}
	path := make([]uint16, 32768)
	size := uint32(len(path))
	if err := windows.QueryFullProcessImageName(h, 0, &path[0], &size); err != nil {
		return "", created, err
	}
	err = windows.GetProcessTimes(h, &created, &exit, &kernel, &user)
	return windows.UTF16ToString(path[:size]), created, err
}

func desktopCommand(h windows.Handle) bool {
	var data struct {
		Command windows.NTUnicodeString
		Buffer  [32768]uint16
	}
	if windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, unsafe.Pointer(&data), uint32(unsafe.Sizeof(data)), nil) != nil {
		return false
	}
	args, err := windows.DecomposeCommandLine(data.Command.String())
	if err != nil || len(args) < 2 {
		return false
	}
	parts := make([][]byte, len(args)-1)
	for i, arg := range args[1:] {
		parts[i] = []byte(arg)
	}
	return isDesktopServer(parts)
}

func matchesDesktop(app, binary string) bool {
	switch strings.ToLower(filepath.Base(app)) {
	case "codex.exe", "chatgpt.exe":
		return sameConfigPath(filepath.Join(filepath.Dir(app), "resources", "codex.exe"), binary)
	}
	return false
}

func windowsServer(binary string) (winServer, error) {
	var result winServer
	session, err := windowsSessionID(uint32(os.Getpid()))
	if err != nil {
		return result, err
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return result, err
	}
	defer windows.CloseHandle(snap)
	var p windows.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	parents := map[uint32]uint32{}
	for err = windows.Process32First(snap, &p); err == nil; err = windows.Process32Next(snap, &p) {
		if !windowsCodexProcess(windows.UTF16ToString(p.ExeFile[:])) {
			continue
		}
		sid, e := windowsSessionID(p.ProcessID)
		if e != nil {
			return result, e
		}
		if sid == session {
			parents[p.ProcessID] = p.ParentProcessID
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return result, err
	}
	for pid, parent := range parents {
		if _, ok := parents[parent]; !ok {
			continue
		}
		h, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if e != nil {
			return result, e
		}
		path, created, e := winProcessInfo(h)
		match := e == nil && sameConfigPath(path, binary) && desktopCommand(h)
		windows.CloseHandle(h)
		if e != nil {
			return result, e
		}
		if !match {
			continue
		}
		ph, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, parent)
		if e != nil {
			return result, e
		}
		app, appStarted, e := winProcessInfo(ph)
		windows.CloseHandle(ph)
		if e != nil || appStarted.Nanoseconds() > created.Nanoseconds() || !matchesDesktop(app, binary) || result.pid != 0 {
			return result, errWindowsReopen
		}
		result = winServer{pid, parent, created}
	}
	return result, nil
}

func windowsRolloutsIdle(home string, started time.Time) error {
	for _, sub := range []string{"sessions", "archived_sessions"} {
		dir := filepath.Join(home, sub)
		if _, err := os.Stat(dir); sub == "archived_sessions" && os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Type()&os.ModeSymlink != 0 {
				return errWindowsReopen
			}
			if d.IsDir() || !strings.HasPrefix(d.Name(), "rollout-") || filepath.Ext(path) != ".jsonl" {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if info.ModTime().Before(started.Add(-2 * time.Second)) {
				return nil
			}
			if time.Since(info.ModTime()) < 3*time.Second {
				return errReloadBusy
			}
			busy, err := rolloutBusy(path, started)
			if err != nil {
				return err
			}
			if busy {
				return errReloadBusy
			}
			return nil
		})
		if err != nil {
			if errors.Is(err, errReloadBusy) {
				return err
			}
			return errWindowsReopen
		}
	}
	return nil
}

func platformReload(home string, changed time.Time, commit func(func() error) error) error {
	running, err := windowsCodexRunning()
	if err != nil {
		return errWindowsReopen
	}
	if !running {
		return nil
	}
	binary := bundledCLI()
	if binary == "" {
		return errWindowsReopen
	}
	s, err := windowsServer(binary)
	if err != nil || s.pid == 0 {
		return errWindowsReopen
	}
	if !s.holdsHome(home) {
		return errWindowsReopen
	}
	if !s.started().Before(changed) {
		return nil
	}
	if err = windowsRolloutsIdle(home, s.started()); err != nil {
		return err
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, s.pid)
	if err != nil {
		return errWindowsReopen
	}
	defer windows.CloseHandle(h)
	// 操作已校验且仍持有的进程句柄，避免 PID 被复用后误关其他程序。
	if path, created, e := winProcessInfo(h); e != nil || created != s.created || !sameConfigPath(path, binary) || !desktopCommand(h) {
		return errWindowsReopen
	}
	if now, e := windowsServer(binary); e != nil || now != s {
		return errWindowsReopen
	}
	if err = windowsRolloutsIdle(home, s.started()); err != nil {
		return err
	}
	if err = commit(func() error {
		if windows.TerminateProcess(h, 0) != nil {
			return errWindowsReopen
		}
		return nil
	}); err != nil {
		return err
	}
	if state, e := windows.WaitForSingleObject(h, 3000); e != nil || state != windows.WAIT_OBJECT_0 {
		return errWindowsReopen
	}
	for until := time.Now().Add(10 * time.Second); time.Now().Before(until); {
		time.Sleep(350 * time.Millisecond)
		next, e := windowsServer(binary)
		if e == nil && next.pid != 0 && next.parent == s.parent && next.started().After(s.started()) && next.holdsHome(home) {
			return nil
		}
	}
	return errors.New("后台未重新连接，请重新打开 Codex")
}
