package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

var switchSessionID = syscall.NewLazyDLL("kernel32.dll").NewProc("ProcessIdToSessionId")

func windowsSessionID(pid uint32) (uint32, error) {
	var id uint32
	if ok, _, err := switchSessionID.Call(uintptr(pid), uintptr(unsafe.Pointer(&id))); ok == 0 {
		return 0, err
	}
	return id, nil
}

func windowsCodexProcess(name string) bool {
	switch strings.ToLower(name) {
	case "codex.exe", "chatgpt.exe", "codex-app-server.exe", "codex-x86_64-pc-windows-msvc.exe", "codex-aarch64-pc-windows-msvc.exe":
		return true
	}
	return false
}

func windowsCodexRunning() (bool, error) {
	pid := uint32(os.Getpid())
	session, err := windowsSessionID(pid)
	if err != nil {
		return false, err
	}
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, err
	}
	defer syscall.CloseHandle(snap)
	var p syscall.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	for err = syscall.Process32First(snap, &p); err == nil; err = syscall.Process32Next(snap, &p) {
		// Tide 本身会临时启动 Codex 配置服务，不能把它当作用户会话。
		if p.ProcessID == pid || p.ParentProcessID == pid || !windowsCodexProcess(syscall.UTF16ToString(p.ExeFile[:])) {
			continue
		}
		owner, e := windowsSessionID(p.ProcessID)
		if e != nil {
			return false, e
		}
		if owner == session {
			return true, nil
		}
	}
	if !errors.Is(err, syscall.ERROR_NO_MORE_FILES) {
		return false, err
	}
	return false, nil
}

func (c *menuController) activate(name string) error {
	return c.switchWindowsAccount(name, windowsCodexRunning, confirm)
}

func (c *menuController) switchWindowsAccount(name string, running func() (bool, error), proceed func(string, string) bool) error {
	check := func() (bool, error) {
		busy, err := running()
		if err != nil {
			return false, fmt.Errorf("无法确认 Codex 是否已退出，已取消切换：%w", err)
		}
		return busy, nil
	}
	busy, err := check()
	if err != nil {
		return err
	}
	if busy {
		if !proceed("请先正常退出 Codex", "请等任务完成，退出 Codex、ChatGPT 和相关 CLI 会话，再点「确定」继续切换。") {
			return nil
		}
		if busy, err = check(); err != nil {
			return err
		} else if busy {
			return errors.New("仍检测到 Codex 或 ChatGPT 进程。请完全退出后重试")
		}
	}
	if c.services.watch {
		if _, err := c.services.request("sync"); err != nil {
			return err
		}
		if busy, err = check(); err != nil {
			return err
		} else if busy {
			return errors.New("同步期间 Codex 或 ChatGPT 已启动，已取消切换")
		}
	}
	return c.store.change(name, "activate", "", nil)
}

func (c *menuController) switchMessage() string {
	if c.services.watch {
		return "退出 Codex 后同步项目并切换，再打开客户端。"
	}
	return "退出 Codex 后切换，下次启动生效。"
}
