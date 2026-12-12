//go:build darwin && cgo

package main

import (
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

func startupState() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "无法检测", err
	}
	path := filepath.Join(home, "Library/LaunchAgents", startupLabel+".plist")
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
