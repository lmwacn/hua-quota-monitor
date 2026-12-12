//go:build darwin && cgo

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type preferences struct {
	Desktop string `json:"desktop"`
	CLI     string `json:"cli"`
	Model   string `json:"model"`
	Startup string `json:"startup"`
}

func inspectPreferences(store accountStore, model string) preferences {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		home = filepath.Dir(store.canonical)
	}
	key := filepath.Join(store.root, "gateway.key")
	state := preferences{Desktop: "无法检测", CLI: "无法检测", Model: modelFiles(store.root, model)}
	state.Startup, _ = startupState()
	raw, err := readRegular(filepath.Join(home, "tide.config.toml"))
	switch {
	case errors.Is(err, os.ErrNotExist):
		state.CLI = "未配置"
	case err == nil && bytes.Equal(raw, gatewayProfile(key)):
		state.CLI = "已配置"
	case err == nil:
		state.CLI = "配置不同"
	}
	if _, err := os.Stat(filepath.Join(home, "config.toml")); errors.Is(err, os.ErrNotExist) {
		state.Desktop = "未注册"
	} else if binary, err := desktopCLI(); err == nil {
		switch gatewayProvider(binary, home, key, false) {
		case nil:
			state.Desktop = "已注册"
		case errProviderMissing:
			state.Desktop = "未注册"
		case errProviderConflict:
			state.Desktop = "配置冲突"
		}
	}
	return state
}

func modelFiles(root, model string) string {
	var files []string
	switch model {
	case "":
		return "未启用"
	case "astrlink":
		files = []string{"env/bin/python", "model_int8.onnx", "model_int8.onnx_data", "tokenizer.json"}
	case "privacy-filter":
		files = []string{"pf-serve", "privacy-filter-q8-80efc1803eda.gguf"}
	default:
		return "无法检测"
	}
	for i, name := range files {
		file, err := os.Stat(filepath.Join(root, "privacy", model, name))
		if errors.Is(err, os.ErrNotExist) {
			return "文件不全"
		}
		if err != nil {
			return "无法检测"
		}
		if !file.Mode().IsRegular() || file.Size() == 0 || (i == 0 && file.Mode().Perm()&0111 == 0) {
			return "文件不全"
		}
	}
	return "文件齐全"
}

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

func releaseVersion(value string) ([3]int, error) {
	var parsed [3]int
	parts := strings.Split(strings.TrimPrefix(value, "v"), ".")
	if len(parts) < 2 || len(parts) > 3 {
		return parsed, errors.New("无法比较版本号")
	}
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 31)
		if err != nil {
			return parsed, errors.New("无法比较版本号")
		}
		parsed[i] = int(n)
	}
	return parsed, nil
}

func checkRelease(current string) (string, error) {
	client := http.Client{Timeout: 10 * time.Second}
	response, err := client.Get("https://api.github.com/repos/lmwacn/codex-tide/releases/latest")
	if err != nil {
		return "", errors.New("无法连接 GitHub，请稍后重试")
	}
	defer response.Body.Close()
	return releaseMessage(current, response.StatusCode, response.Body)
}

func releaseMessage(current string, status int, body io.Reader) (string, error) {
	if status == http.StatusNotFound {
		return "GitHub 暂无可用的正式发行版", nil
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("检查更新失败，GitHub 返回 HTTP %d", status)
	}
	var release struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(body, 1<<20)).Decode(&release); err != nil {
		return "", errors.New("无法读取 GitHub 发行版信息")
	}
	local, err := releaseVersion(current)
	if err != nil {
		return "", err
	}
	latest, err := releaseVersion(release.Tag)
	if err != nil {
		return "", err
	}
	if slices.Compare(latest[:], local[:]) > 0 {
		return "发现新版本 " + release.Tag + "，可前往 GitHub 下载", nil
	}
	return "已是最新版本", nil
}
