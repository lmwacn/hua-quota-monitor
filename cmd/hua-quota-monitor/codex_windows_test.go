package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// 真实 CLI 集成测试会将测试程序当作配置中的凭据子命令调用。
func TestMain(m *testing.M) {
	if handleGatewayCredential() {
		return
	}
	os.Exit(m.Run())
}

func TestWindowsCredential(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "潮汐 & Tide")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "gateway.key")
	token := strings.Repeat("ab", 32)
	if err := os.WriteFile(path, []byte(token+"\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	exe, args := gatewayAuth(path)
	run := func(file string) (string, error) {
		cmd := exec.Command(exe, args[0].(string), file)
		configureCodexProcess(cmd)
		raw, err := cmd.Output()
		return strings.TrimSpace(string(raw)), err
	}
	if got, err := run(path); err != nil || got != token {
		t.Fatalf("凭据子命令未返回模拟网关密钥 %v", err)
	}
	if strings.Contains(string(gatewayProfile(path)), token) {
		t.Fatal("密钥被写入独立配置")
	}
	other := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(other, []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := run(other); err == nil || got != "" {
		t.Fatal("读取了其他文件")
	}
	if err := os.WriteFile(path, []byte("not-a-key"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := run(path); err == nil || got != "" {
		t.Fatal("输出了无效密钥")
	}
}

func TestWindowsNativeCLI(t *testing.T) {
	dir := t.TempDir()
	target := "x86_64-pc-windows-msvc"
	if runtime.GOARCH == "arm64" {
		target = "aarch64-pc-windows-msvc"
	}
	cli := filepath.Join(dir, "node_modules", "@openai", "codex", "vendor", target, "codex", "codex.exe")
	if err := os.MkdirAll(filepath.Dir(cli), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cli, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := npmCLI(dir); got != cli {
		t.Fatal(got)
	}
	if !sameConfigPath(`\\?\C:\Test\Config.toml`, `c:\test\config.toml`) || sameConfigPath(`C:\Test\Config.toml`, `D:\Test\Config.toml`) {
		t.Fatal("Windows 配置路径匹配错误")
	}
}
