//go:build darwin && cgo

package main

/*
#include <sys/types.h>
#include <sys/sysctl.h>
#include <stdlib.h>
*/
import "C"

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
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

func isDesktopServer(args [][]byte) bool {
	for len(args) >= 2 && (string(args[0]) == "-c" || string(args[0]) == "--config") {
		args = args[2:]
	}
	if len(args) == 0 || string(args[0]) != "app-server" {
		return false
	}
	if len(args) > 1 && !bytes.HasPrefix(args[1], []byte("-")) {
		return false
	}
	for _, arg := range args[1:] {
		if string(arg) == "--listen" || bytes.HasPrefix(arg, []byte("--listen=")) {
			return false
		}
	}
	return true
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

func rolloutBusy(path string, started time.Time) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	lines := bufio.NewScanner(file)
	lines.Buffer(make([]byte, 65536), 64<<20)
	busy := false
	for lines.Scan() {
		line := lines.Bytes()
		if !bytes.Contains(line, []byte("task_started")) && !bytes.Contains(line, []byte("task_complete")) &&
			!bytes.Contains(line, []byte("turn_aborted")) {
			continue
		}
		var event struct {
			Type      string    `json:"type"`
			Timestamp time.Time `json:"timestamp"`
			Payload   struct {
				Type string `json:"type"`
				Turn string `json:"turn_id"`
				Root string `json:"root_turn_id"`
			} `json:"payload"`
		}
		if err := json.Unmarshal(line, &event); err != nil {
			return false, err
		}
		if event.Type != "event_msg" || (event.Payload.Root != "" && event.Payload.Root != event.Payload.Turn) {
			continue
		}
		switch event.Payload.Type {
		case "task_started":
			busy = event.Timestamp.IsZero() || !event.Timestamp.Before(started.Add(-2*time.Second))
		case "task_complete", "turn_aborted":
			busy = false
		}
	}
	return busy, lines.Err()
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

type reloadError struct{ error }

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
	for server := range servers {
		if err := syscall.Kill(server.PID, syscall.SIGTERM); err != nil {
			return reloadError{fmt.Errorf("无法让 ChatGPT 重新连接，请正常退出再打开：%w", err)}
		}
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		current, err := desktopServers(app, home)
		if err != nil {
			return reloadError{err}
		}
		replacement := len(current) > 0
		for server := range servers {
			replacement = replacement && !current[server]
		}
		if replacement {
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
		time.Sleep(250 * time.Millisecond)
	}
	return reloadError{errors.New("ChatGPT 未在 10 秒内重新连接，请正常退出并重新打开")}
}
