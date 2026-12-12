package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestReloadDesktopParent(t *testing.T) {
	const exe = `C:\Apps\Codex\resources\codex.exe`
	for _, tc := range []struct {
		parent string
		match  bool
	}{
		{`C:\Apps\Codex\Codex.exe`, true},
		{`c:\apps\codex\ChatGPT.exe`, true},
		{`C:\Apps\Codex\resources\codex.exe`, false},
		{`C:\Apps\External\Codex.exe`, false},
		{`C:\Apps\Codex\powershell.exe`, false},
	} {
		if got := matchesDesktop(tc.parent, exe); got != tc.match {
			t.Errorf("%s: %t", tc.parent, got)
		}
	}
	h := windows.CurrentProcess()
	if _, _, err := winProcessInfo(h); err != nil {
		t.Fatal(err)
	}
	if desktopCommand(h) {
		t.Fatal("测试进程不能识别为桌面后台")
	}
}

func TestWindowsReloadTaskGuard(t *testing.T) {
	home := t.TempDir()
	now := time.Now().UTC()
	started := now.Add(-time.Hour)
	if !errors.Is(windowsRolloutsIdle(home, started), errWindowsReopen) {
		t.Fatal("无法确认状态时仍继续")
	}
	dir := filepath.Join(home, "sessions", "2026", "12", "12")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rollout-01.jsonl")
	for _, tc := range []struct {
		event string
		age   time.Duration
		want  error
	}{
		{"task_started", time.Minute, errReloadBusy},
		{"task_complete", 0, errReloadBusy},
		{"task_complete", time.Minute, nil},
	} {
		at := now.Add(-tc.age)
		raw := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":%q}}`, at.Format(time.RFC3339), tc.event)
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
		if got := windowsRolloutsIdle(home, started); !errors.Is(got, tc.want) {
			t.Fatalf("%s: %v", tc.event, got)
		}
	}
}
