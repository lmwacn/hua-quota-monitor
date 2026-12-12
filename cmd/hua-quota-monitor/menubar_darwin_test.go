//go:build darwin && cgo

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRolloutGuardIgnoresOldAndNestedTurns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout-test.jsonl")
	now := time.Now().UTC().Truncate(time.Second)
	started := func(at time.Time) string {
		return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"task_started","turn_id":"main","root_turn_id":"main"}}`, at.Format(time.RFC3339))
	}
	write := func(lines ...string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(started(now.Add(-time.Minute)))
	if busy, err := rolloutBusy(path, now); err != nil || busy {
		t.Fatalf("已退出服务遗留的回合不应阻止切换：%v %v", busy, err)
	}
	write(started(now), `{"type":"event_msg","payload":{"type":"task_complete","turn_id":"sub","root_turn_id":"main"}}`)
	if busy, err := rolloutBusy(path, now); err != nil || !busy {
		t.Fatalf("子回合结束不能清除主回合：%v %v", busy, err)
	}
	write(started(now), `{"type":"event_msg","payload":{"type":"turn_aborted","turn_id":"main","root_turn_id":"main"}}`)
	if busy, err := rolloutBusy(path, now); err != nil || busy {
		t.Fatalf("退出后的回合应当空闲：%v %v", busy, err)
	}
	if !isDesktopServer([][]byte{[]byte("-c"), []byte("sample"), []byte("app-server"), []byte("--analytics-default-enabled")}) ||
		isDesktopServer([][]byte{[]byte("app-server"), []byte("--listen"), []byte("stdio://")}) ||
		isDesktopServer([][]byte{[]byte("app-server"), []byte("daemon")}) {
		t.Fatal("桌面进程参数识别错误")
	}
}

func TestBrowserAuthorizationUsesIsolatedHome(t *testing.T) {
	executable := filepath.Join(t.TempDir(), "codex")
	script := `#!/bin/sh
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
read -r start
printf '%s\n' '{"id":2,"result":{"loginId":"test","authUrl":"https://auth.openai.com/oauth/authorize?test=1"}}'
printf '%s\n' '{"auth_mode":"chatgpt","tokens":{"access_token":"token","account_id":"test-id"}}' > "$CODEX_HOME/auth.json"
printf '%s\n' '{"method":"account/login/completed","params":{"loginId":"test","success":true}}'
`
	if err := os.WriteFile(executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	unrelated := t.TempDir()
	t.Setenv("CODEX_HOME", unrelated)
	var opened bool
	result, err := isolatedLogin(context.Background(), executable, func(url string) {
		opened = url == "https://auth.openai.com/oauth/authorize?test=1"
	})
	if err != nil || !opened || !strings.Contains(string(result), "test-id") {
		t.Fatalf("网页授权协议验证失败：%v", err)
	}
	if _, err := os.Stat(filepath.Join(unrelated, "auth.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("授权修改了原 Codex home")
	}
}
