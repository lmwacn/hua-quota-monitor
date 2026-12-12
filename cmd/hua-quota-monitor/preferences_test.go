//go:build darwin && cgo

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreferencesLaunchOverrides(t *testing.T) {
	for _, tc := range []struct {
		value    string
		want     string
		disabled bool
	}{
		{"disabled", "已关闭", false}, {"enabled", "已开启", true}, {"true", "已关闭", false}, {"false", "已开启", true},
	} {
		state, err := parseStartup("disabled services = {\n\t\""+startupLabel+"\" => "+tc.value+"\n}", tc.disabled)
		if err != nil || state != tc.want {
			t.Fatalf("override %s: %s %v", tc.value, state, err)
		}
	}
	if got, err := parseStartup("disabled services = {\n\""+startupLabel+".other\" => disabled\n}", false); got != "已开启" || err != nil {
		t.Fatal(got, err)
	}
	if _, err := parseStartup("", false); err == nil {
		t.Fatal("空结果被视为已启用")
	}
}

func TestPlistKeepsAlive(t *testing.T) {
	for _, raw := range []string{`{"KeepAlive":true}`, `{"KeepAlive":{"SuccessfulExit":false}}`} {
		if !plistKeepsAlive([]byte(raw)) {
			t.Fatal(raw)
		}
	}
	for _, raw := range []string{`{"RunAtLoad":true}`, `{"KeepAlive":false}`, `{"KeepAlive":null}`, `not-json`} {
		if plistKeepsAlive([]byte(raw)) {
			t.Fatal(raw)
		}
	}
}

func TestDropKeepAliveRemovesRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, startupLabel+".plist")
	body := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>KeepAlive</key><true/>
<key>Label</key><string>com.xiaomeng.codexmenubar</string>
<key>RunAtLoad</key><true/>
</dict></plist>`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if err := dropKeepAlive(path); err != nil {
		t.Fatal(err)
	}
	raw, err := readStartupPlist(path)
	var job struct {
		RunAtLoad bool
	}
	if err != nil || plistKeepsAlive(raw) || json.Unmarshal(raw, &job) != nil || !job.RunAtLoad {
		t.Fatal(string(raw), err)
	}
	if err := dropKeepAlive(path); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.plist")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if err := dropKeepAlive(link); !errors.Is(err, os.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestPreferencesInspectIsReadOnly(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("CODEX_HOME", dir)
	store := accountStore{root: dir}
	file := filepath.Join(dir, "tide.config.toml")
	data := gatewayProfile(filepath.Join(dir, "gateway.key"))
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	got := inspectPreferences(store, "astrlink")
	if got.Desktop != "未注册" || got.CLI != "已配置" || got.Model != "文件不全" || got.Startup != "未配置" {
		t.Fatal(got)
	}
	if err := os.WriteFile(file, []byte("custom"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := inspectPreferences(store, ""); got.CLI != "配置不同" {
		t.Fatal(got)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "custom" {
		t.Fatal("检测阶段改写了现有配置")
	}
}

func TestPreferencesReleaseMessages(t *testing.T) {
	for _, tc := range []struct {
		code      int
		tag, want string
	}{
		{200, "v1.10.0", "发现新版本"}, {200, "v1.9.0", "已是最新版本"}, {200, "v1.8", "已是最新版本"}, {404, "", "暂无可用"},
	} {
		got, err := releaseMessage("1.9", tc.code, strings.NewReader(`{"tag_name":"`+tc.tag+`"}`))
		if err != nil || !strings.Contains(got, tc.want) {
			t.Fatal(got, err)
		}
	}
	for _, code := range []int{403, 500, 200} {
		if _, err := releaseMessage("1.0", code, strings.NewReader(`{"tag_name":"unexpected"}`)); err == nil {
			t.Fatal("检查失败被视为已是最新版本")
		}
	}
}

func TestPreferencesDesktopReader(t *testing.T) {
	binary := os.Getenv("TIDE_TEST_CODEX")
	if binary == "" {
		t.Skip("set TIDE_TEST_CODEX to test provider status")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("CODEX_HOME", dir)
	file := filepath.Join(dir, "config.toml")
	key := filepath.Join(dir, "gateway.key")
	const original = "model_provider = \"openai\"\n"
	if err := os.WriteFile(file, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if err := gatewayProvider(binary, dir, key, false); err != errProviderMissing {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(file); err != nil || string(body) != original {
		t.Fatal("检测时不应注册提供商")
	}
	if err := registerGatewayProvider(binary, dir, key); err != nil {
		t.Fatal(err)
	}
	if err := gatewayProvider(binary, dir, key, false); err != nil {
		t.Fatal(err)
	}
	if err := gatewayProvider(binary, dir, key+".other", false); err != errProviderConflict {
		t.Fatal(err)
	}
}
