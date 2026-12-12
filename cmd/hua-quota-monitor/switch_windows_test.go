package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsSwitchGate(t *testing.T) {
	const first = `{"tokens":{"access_token":"one","account_id":"a"}}`
	const second = `{"tokens":{"access_token":"two","account_id":"b"}}`
	for _, tc := range []struct {
		name                              string
		running                           []bool
		cancel, fail, switched, wantError bool
	}{
		{"closed", []bool{false}, false, false, true, false},
		{"normal-exit", []bool{true, false}, false, false, true, false},
		{"cancelled", []bool{true}, true, false, false, false},
		{"still-running", []bool{true, true}, false, false, false, true},
		{"unknown", []bool{false}, false, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			c := menuController{store: accountStore{root: filepath.Join(dir, "store"), canonical: filepath.Join(dir, "auth.json")}}
			if err := os.WriteFile(c.store.canonical, []byte(first), 0600); err != nil {
				t.Fatal(err)
			}
			if err := c.store.add("second", "测试账号", []byte(second)); err != nil {
				t.Fatal(err)
			}
			n := 0
			err := c.switchWindowsAccount("second", func() (bool, error) {
				if tc.fail {
					return false, errors.New("snapshot")
				}
				n++
				return tc.running[n-1], nil
			}, func(string, string) bool { return !tc.cancel })
			if (err != nil) != tc.wantError {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(c.store.canonical)
			if err != nil {
				t.Fatal(err)
			}
			want := first
			if tc.switched {
				want = second
			}
			if string(raw) != want {
				t.Fatal("登录状态与预期不符")
			}
		})
	}
}

func TestWindowsProcessNames(t *testing.T) {
	for name, want := range map[string]bool{"Codex.exe": true, "CHATGPT.EXE": true, "codex-x86_64-pc-windows-msvc.exe": true, "codex-aarch64-pc-windows-msvc.exe": true, "codex-app-server.exe": true, "mycodex.exe": false, "codex-updater.exe": false, "Tide.exe": false} {
		if windowsCodexProcess(name) != want {
			t.Error(name)
		}
	}
	if _, err := windowsSessionID(uint32(os.Getpid())); err != nil {
		t.Fatal(err)
	}
}
