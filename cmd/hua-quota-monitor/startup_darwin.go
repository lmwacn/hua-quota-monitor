//go:build darwin && cgo

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const startupLabel = "com.xiaomeng.codexmenubar"

func startupDomain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

func startupPlistPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", startupLabel+".plist"), nil
}

func startupState() (string, error) {
	path, err := startupPlistPath()
	if err != nil {
		return "无法检测", err
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return "未配置", errors.New("未安装 Tide 登录启动项")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", path).Output()
	if err != nil {
		return "无法检测", errors.New("无法读取 Tide 登录启动项")
	}
	var job struct {
		Label               string
		Program             string
		ProgramArguments    []string
		RunAtLoad, Disabled bool
	}
	exe, err := os.Executable()
	if err != nil {
		return "无法检测", err
	}
	if json.Unmarshal(raw, &job) != nil || job.Label != startupLabel || !job.RunAtLoad || len(job.ProgramArguments) == 0 || job.ProgramArguments[0] != exe || (job.Program != "" && job.Program != exe) {
		return "无法检测", errors.New("登录启动项与当前 Tide 应用不匹配")
	}
	output, err := exec.CommandContext(ctx, "/bin/launchctl", "print-disabled", startupDomain()).Output()
	if err != nil {
		return "无法检测", errors.New("无法读取登录启动状态")
	}
	return parseStartup(string(output), job.Disabled)
}

func parseStartup(output string, disabled bool) (string, error) {
	if !strings.Contains(output, "disabled services") {
		return "无法检测", errors.New("无法识别登录启动状态")
	}
	for _, line := range strings.Split(output, "\n") {
		key, value, ok := strings.Cut(line, "=>")
		if !ok || strings.Trim(strings.TrimSpace(key), `"`) != startupLabel {
			continue
		}
		switch strings.TrimSpace(value) {
		case "enabled", "false":
			return "已开启", nil
		case "disabled", "true":
			return "已关闭", nil
		default:
			return "无法检测", errors.New("无法识别 Tide 登录启动状态")
		}
	}
	if disabled {
		return "已关闭", nil
	}
	return "已开启", nil
}

func setStartup(enabled bool) error {
	if _, err := startupState(); err != nil {
		return err
	}
	op, want := "disable", "已关闭"
	if enabled {
		op, want = "enable", "已开启"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "/bin/launchctl", op, startupDomain()+"/"+startupLabel).Run(); err != nil {
		return errors.New("无法更改 Tide 登录启动项")
	}
	got, err := startupState()
	if err != nil {
		return err
	}
	if got != want {
		return errors.New("登录启动设置未生效")
	}
	return nil
}

// 手动退出后保持退出。已加载的 KeepAlive 会在进程结束后立刻再启动，因此先从登录项删掉它，再卸下本次登录中的任务。
// 下次登录仍按 RunAtLoad 启动，本次也可从 Tide 应用再次打开。
func detachStartup() {
	if path, err := startupPlistPath(); err == nil {
		if owns, ownErr := ownsStartupPlist(path); ownErr == nil && owns {
			_ = dropKeepAlive(path)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, "/bin/launchctl", "bootout", startupDomain()+"/"+startupLabel).Run()
}

func ownsStartupPlist(path string) (bool, error) {
	raw, err := readStartupPlist(path)
	if err != nil {
		return false, err
	}
	exe, err := os.Executable()
	if err != nil {
		return false, err
	}
	var job struct {
		Label            string
		Program          string
		ProgramArguments []string
	}
	if json.Unmarshal(raw, &job) != nil || job.Label != startupLabel || len(job.ProgramArguments) == 0 || job.ProgramArguments[0] != exe || (job.Program != "" && job.Program != exe) {
		return false, nil
	}
	return true, nil
}

func readStartupPlist(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", path).Output()
	if err != nil {
		return nil, errors.New("无法读取 Tide 登录启动项")
	}
	return raw, nil
}

func dropKeepAlive(path string) error {
	raw, err := readStartupPlist(path)
	if err != nil {
		return err
	}
	if !plistKeepsAlive(raw) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "/usr/bin/plutil", "-remove", "KeepAlive", path).Run(); err != nil {
		return errors.New("无法关闭登录项的自动重启")
	}
	return nil
}

func plistKeepsAlive(raw []byte) bool {
	var job struct {
		KeepAlive json.RawMessage `json:"KeepAlive"`
	}
	if json.Unmarshal(raw, &job) != nil {
		return false
	}
	alive := bytes.TrimSpace(job.KeepAlive)
	if len(alive) == 0 || string(alive) == "null" {
		return false
	}
	var enabled bool
	if json.Unmarshal(alive, &enabled) == nil {
		return enabled
	}
	return true
}
