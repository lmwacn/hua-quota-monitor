//go:build darwin && cgo

package main

/*
#include <sys/types.h>
#include <sys/sysctl.h>
#include <stdlib.h>
*/
import "C"

import (
	"bytes"
	"context"
	"encoding/binary"

	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type desktopApp struct {
	PID    int    `json:"pid"`
	Bundle string `json:"bundle"`
}

type appServer struct {
	PID     int
	Started time.Time
}

func processArguments(pid int) ([][]byte, [][]byte, error) {
	mib := [3]C.int{C.CTL_KERN, C.KERN_PROCARGS2, C.int(pid)}
	var size C.size_t
	if code, err := C.sysctl(&mib[0], 3, nil, &size, nil, 0); code != 0 {
		return nil, nil, err
	}
	buffer := C.malloc(size)
	if buffer == nil {
		return nil, nil, errors.New("无法分配进程参数缓冲区")
	}
	defer C.free(buffer)
	if code, err := C.sysctl(&mib[0], 3, buffer, &size, nil, 0); code != 0 {
		return nil, nil, err
	}
	raw := C.GoBytes(buffer, C.int(size))
	if len(raw) < 4 {
		return nil, nil, errors.New("Codex 进程参数不完整")
	}
	count := int(binary.NativeEndian.Uint32(raw))
	_, args, _ := bytes.Cut(raw[4:], []byte{0})
	fields := bytes.Split(bytes.TrimLeft(args, "\x00"), []byte{0})
	if count < 1 || count >= len(fields) {
		return nil, nil, errors.New("Codex 进程参数不完整")
	}
	return fields[1:count], fields[count:], nil
}

func pathInside(path, dir string) bool {
	relative, err := filepath.Rel(dir, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, "../")
}

func desktopServers(app desktopApp, home string) (map[appServer]bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ps := exec.CommandContext(ctx, "/bin/ps", "-ww", "-axo", "pid=,ppid=,uid=,lstart=,comm=")
	ps.Env = []string{"LC_ALL=C"}
	output, err := ps.Output()
	if err != nil {
		return nil, err
	}
	parents := map[int]int{}
	candidates := map[appServer]bool{}
	resources := filepath.Join(app.Bundle, "Contents", "Resources")
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 9 || fields[2] != strconv.Itoa(os.Getuid()) {
			continue
		}
		pid, _ := strconv.Atoi(fields[0])
		parent, _ := strconv.Atoi(fields[1])
		parents[pid] = parent
		command := strings.Join(fields[8:], " ")
		if filepath.Base(command) == "codex" && pathInside(command, resources) {
			started, err := time.ParseInLocation("Mon Jan 2 15:04:05 2006", strings.Join(fields[3:8], " "), time.Local)
			if err == nil {
				candidates[appServer{PID: pid, Started: started}] = true
			}
		}
	}
	if _, alive := parents[app.PID]; !alive {
		return nil, errors.New("ChatGPT 已退出，请重新发起切换")
	}
	servers := make(map[appServer]bool)
	for process := range candidates {
		ancestor := parents[process.PID]
		for steps := 0; ancestor > 1 && ancestor != app.PID && steps < len(parents); steps++ {
			ancestor = parents[ancestor]
		}
		if ancestor != app.PID {
			continue
		}
		args, environment, err := processArguments(process.PID)
		if errors.Is(err, syscall.ESRCH) || errors.Is(err, syscall.ENOENT) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !isDesktopServer(args) {
			continue
		}
		var sysHome, codexHome string
		for _, field := range environment {
			key, value, ok := bytes.Cut(field, []byte("="))
			if !ok {
				continue
			}
			switch string(key) {
			case "HOME":
				sysHome = string(value)
			case "CODEX_HOME":
				codexHome = string(value)
			}
		}
		if codexHome == "" && sysHome != "" {
			codexHome = filepath.Join(sysHome, ".codex")
		}
		if filepath.IsAbs(codexHome) {
			resolved, err := filepath.EvalSymlinks(codexHome)
			if err == nil && resolved == home {
				servers[process] = true
			}
		}
	}
	return servers, nil
}

func serverBusy(server appServer, home string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-a", "-p",
		strconv.Itoa(server.PID), "-F0n").Output()
	if err != nil {
		return false, err
	}
	for _, field := range bytes.Split(out, []byte{0}) {
		entry := strings.TrimLeft(string(field), "\n")
		path, ok := strings.CutPrefix(entry, "n")
		if !ok || filepath.Ext(path) != ".jsonl" || !strings.HasPrefix(filepath.Base(path), "rollout-") {
			continue
		}
		if pathInside(path, filepath.Join(home, "sessions")) || pathInside(path, filepath.Join(home, "archived_sessions")) {
			busy, err := rolloutBusy(path, server.Started)
			if busy || err != nil {
				return busy, err
			}
		}
	}
	return false, nil
}

func activateInDesktop(store accountStore, name string, app desktopApp, confirmRestart func() bool) error {
	home, err := filepath.EvalSymlinks(filepath.Dir(store.canonical))
	if err != nil {
		return err
	}
	servers, err := desktopServers(app, home)
	if err != nil {
		return err
	}
	if len(servers) == 0 {
		return errors.New("没有找到使用此登录文件的 ChatGPT 后台进程。请打开 Codex 界面后重试")
	}
	taskRunning := false
	for server := range servers {
		busy, err := serverBusy(server, home)
		if err != nil {
			return errors.New("无法确认 Codex 后台是否空闲，请稍后重试")
		}
		taskRunning = taskRunning || busy
	}
	if taskRunning && !confirmRestart() {
		return nil
	}

	check := func() error {
		current, err := desktopServers(app, home)
		if err != nil {
			return err
		}
		if len(current) == len(servers) {
			same := true
			for server := range servers {
				same = same && current[server]
			}
			if same {
				return nil
			}
		}
		return errors.New("ChatGPT 后台进程正在变化，请重试")
	}
	if err := check(); err != nil {
		return err
	}
	if err := store.change(name, "activate", "", nil); err != nil {
		return err
	}
	if err := check(); err != nil {
		return reloadError{err}
	}
	if err := restartServers(app, home, servers, func(stop func() error) error { return stop() }); err != nil {
		return reloadError{err}
	}
	all, err := store.profiles(false)
	if err != nil {
		return reloadError{err}
	}
	for _, item := range all {
		if item.Name == name && item.Active {
			return nil
		}
	}
	return reloadError{errors.New("登录文件在重连期间发生变化，请重新切换")}
}

func platformReload(home string, changed time.Time, commit func(func() error) error) error {
	apps, err := runningDesktops()
	if err != nil || len(apps) == 0 {
		return err
	}
	if len(apps) != 1 {
		return errors.New("检测到多个桌面实例，请关闭多余实例后重试")
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		return err
	}
	app := apps[0]
	servers, err := desktopServers(app, home)
	if err != nil {
		return err
	}
	if len(servers) == 0 {
		return errors.New("未找到匹配的 Codex 后台，请打开桌面端后重试")
	}
	if len(servers) != 1 {
		return errors.New("检测到多个 Codex 后台，请手动重开桌面端")
	}
	for server := range servers {
		if server.Started.After(changed) {
			return nil
		}
		for i := 0; i < 2; i++ {
			busy, err := serverBusy(server, home)
			if err != nil {
				return errors.New("无法确认任务状态，请稍后重试")
			}
			if busy {
				return errReloadBusy
			}
			if i == 0 {
				time.Sleep(1500 * time.Millisecond)
			}
		}
	}
	return restartServers(app, home, servers, commit)
}

func restartServers(app desktopApp, home string, servers map[appServer]bool, commit func(func() error) error) error {
	current, err := desktopServers(app, home)
	if err != nil {
		return err
	}
	if !maps.Equal(current, servers) {
		return errors.New("后台进程已变化，请重试")
	}
	if err := commit(func() error {
		for server := range servers {
			if err := syscall.Kill(server.PID, syscall.SIGTERM); err != nil {
				return fmt.Errorf("无法让 Codex 重新连接：%w", err)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		time.Sleep(250 * time.Millisecond)
		current, err := desktopServers(app, home)
		if err != nil {
			return err
		}
		back := len(current) > 0
		for server := range servers {
			back = back && !current[server]
		}
		if back {
			return nil
		}
	}
	return errors.New("后台未在 10 秒内重连，请重新打开桌面端")
}
