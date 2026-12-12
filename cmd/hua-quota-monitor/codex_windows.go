package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

func configureCodexProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}

func codexPath(binary string) string { return filepath.Dir(binary) + ";" + os.Getenv("PATH") }
func stopLogin(cmd *exec.Cmd)        { cmd.Process.Kill() }

func sameConfigPath(a, b string) bool {
	normalize := func(path string) string {
		path = filepath.Clean(path)
		if rest, ok := strings.CutPrefix(path, `\\?\UNC\`); ok {
			return `\\` + rest
		}
		return strings.TrimPrefix(path, `\\?\`)
	}
	return strings.EqualFold(normalize(a), normalize(b))
}

func nativeCLI(paths ...string) string {
	for _, path := range paths {
		if !filepath.IsAbs(path) {
			continue
		}
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

// npm 在 Windows 中暴露 .cmd 启动器。直接定位它安装的原生程序，保证能取消对应的 app-server。
func npmCLI(prefix string) string {
	if !filepath.IsAbs(prefix) {
		return ""
	}
	target, arch := "x86_64-pc-windows-msvc", "x64"
	if runtime.GOARCH == "arm64" {
		target, arch = "aarch64-pc-windows-msvc", "arm64"
	}
	scope := filepath.Join(prefix, "node_modules", "@openai")
	vendor := filepath.Join("vendor", target, "codex", "codex.exe")
	name := "codex-win32-" + arch
	return nativeCLI(filepath.Join(scope, name, vendor), filepath.Join(scope, "codex", "node_modules", "@openai", name, vendor), filepath.Join(scope, "codex", vendor))
}

func installedCLI() string {
	if path, err := exec.LookPath("codex.exe"); err == nil && filepath.IsAbs(path) {
		return path
	}
	home, _ := os.UserHomeDir()
	if binary := nativeCLI(filepath.Join(home, ".local", "bin", "codex.exe"), filepath.Join(home, ".codex", "bin", "codex.exe")); binary != "" {
		return binary
	}
	prefixes := []string{os.Getenv("NPM_CONFIG_PREFIX"), filepath.Join(os.Getenv("APPDATA"), "npm"), filepath.Join(os.Getenv("ProgramFiles"), "nodejs")}
	if shim, err := exec.LookPath("codex.cmd"); err == nil {
		prefixes = append([]string{filepath.Dir(shim)}, prefixes...)
	}
	for _, prefix := range prefixes {
		if binary := npmCLI(prefix); binary != "" {
			return binary
		}
	}
	return ""
}

func bundledCLI() string {
	for _, dir := range []string{filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs"), os.Getenv("ProgramFiles")} {
		if binary := nativeCLI(filepath.Join(dir, "Codex", "resources", "codex.exe"), filepath.Join(dir, "Codex", "app", "resources", "codex.exe")); binary != "" {
			return binary
		}
	}
	// 商店包目录带版本号且通常不能枚举，只查询当前用户的安装位置。
	shell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	if !filepath.IsAbs(shell) {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", `[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false); Get-AppxPackage -Name OpenAI.Codex | Select-Object -ExpandProperty InstallLocation`)
	configureCodexProcess(cmd)
	output, err := cmd.Output()
	if err != nil {
		return ""
	}
	for _, dir := range strings.Split(string(output), "\n") {
		dir = strings.TrimSpace(dir)
		if binary := nativeCLI(filepath.Join(dir, "app", "resources", "codex.exe"), filepath.Join(dir, "resources", "codex.exe")); binary != "" {
			return binary
		}
	}
	return ""
}

var errNoWindowsCLI = errors.New("未找到 Codex CLI，请安装 Codex 桌面端或将 codex.exe 加入 PATH")

func findCLI() (string, error) {
	if binary := installedCLI(); binary != "" {
		return binary, nil
	}
	if binary := bundledCLI(); binary != "" {
		return binary, nil
	}
	return "", errNoWindowsCLI
}
func desktopCLI() (string, error) {
	if binary := bundledCLI(); binary != "" {
		return binary, nil
	}
	if binary := installedCLI(); binary != "" {
		return binary, nil
	}
	return "", errNoWindowsCLI
}

const credentialFlag = "--tide-gateway-key"

func gatewayAuth(key string) (string, []any) {
	exe, _ := os.Executable()
	return exe, []any{credentialFlag, key}
}

// Codex 通过匿名管道读取凭据。禁止把密钥直接输出到控制台，也不接受其他文件。
func handleGatewayCredential() bool {
	if len(os.Args) < 2 || os.Args[1] != credentialFlag {
		return false
	}
	if len(os.Args) != 3 {
		os.Exit(2)
	}
	info, err := os.Stdout.Stat()
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		os.Exit(1)
	}
	token, err := gatewayCredential(os.Args[2])
	if err != nil {
		os.Exit(1)
	}
	if _, err := fmt.Fprintln(os.Stdout, token); err != nil {
		os.Exit(1)
	}
	return true
}

func gatewayCredential(path string) (string, error) {
	invalid := errors.New("网关凭据文件无效")
	if !filepath.IsAbs(path) || filepath.Base(path) != "gateway.key" || strings.HasPrefix(path, `\\`) {
		return "", invalid
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 66 {
		return "", invalid
	}
	raw, err := readRegular(path)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(raw))
	if data, err := hex.DecodeString(token); err != nil || len(data) != 32 {
		return "", invalid
	}
	return token, nil
}
