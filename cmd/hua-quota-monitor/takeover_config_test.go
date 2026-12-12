//go:build darwin && cgo

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTakeoverConfig(t *testing.T) {
	binary := os.Getenv("TIDE_TEST_CODEX")
	if binary == "" {
		t.Skip("set TIDE_TEST_CODEX to test provider takeover")
	}
	for _, tc := range []struct {
		name       string
		initial    string
		registered bool
	}{
		{"unset", "# keep\nmodel = \"gpt-5.4\"\n", false},
		{"registered", "model_provider = \"openai\"\n# keep\nmodel = \"gpt-5.4\"\n", true},
		{"conflict", "model_provider = \"other\"\n[model_providers.other]\nname = \"other\"\nbase_url = \"http://localhost\"\nwire_api = \"responses\"\n", false},
		{"missing", "# keep\n", false},
		{"changed", "# keep\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("HOME", home)
			t.Setenv("CODEX_HOME", home)
			file := filepath.Join(home, "config.toml")
			auth := filepath.Join(home, "auth.json")
			key := filepath.Join(home, "gateway.key")
			write := func(path, data string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			read := func(path string) string {
				t.Helper()
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				return string(data)
			}
			write(file, tc.initial)
			write(auth, `{"fixture":true}`)
			if tc.registered {
				if err := registerGatewayProvider(binary, home, key); err != nil {
					t.Fatal(err)
				}
			}
			original := read(file)
			on, err := takeoverConfig(binary, home, key, "enable")
			if tc.name == "conflict" {
				if err == nil || on || read(file) != original {
					t.Fatal("覆盖了其他提供商")
				}
				return
			}
			if err != nil || !on {
				t.Fatal(err, on)
			}
			active := read(file)
			if !strings.Contains(active, "X-Tide-Source") || !strings.Contains(active, `model_provider = "tide"`) {
				t.Fatal(active)
			}
			for _, op := range []string{"inspect", "enable"} {
				if ok, err := takeoverConfig(binary, home, key, op); !ok || err != nil {
					t.Fatal(op, ok, err)
				}
			}
			if tc.name == "missing" {
				if err := os.Remove(filepath.Join(home, takeoverFile)); err != nil {
					t.Fatal(err)
				}
				for _, op := range []string{"inspect", "restore"} {
					if _, err := takeoverConfig(binary, home, key, op); err == nil || read(file) != active {
						t.Fatal("恢复记录丢失后仍报告成功")
					}
				}
				return
			}
			if tc.name == "changed" {
				changed := strings.Replace(active, "managed", "external", 1)
				write(file, changed)
				if _, err := takeoverConfig(binary, home, key, "restore"); err == nil || read(file) != changed {
					t.Fatal("覆盖了用户的更改")
				}
				return
			}
			write(file, "# later\n"+active)
			if ok, err := takeoverConfig(binary, home, key, "restore"); ok || err != nil {
				t.Fatal(ok, err)
			}
			after := read(file)
			if strings.Contains(after, "X-Tide-Source") || strings.Contains(after, "[model_providers.tide]") != tc.registered || strings.Contains(after, "model_provider =") != tc.registered || !strings.Contains(after, "# later") || !strings.Contains(after, "# keep") || read(auth) != `{"fixture":true}` {
				t.Fatal(after)
			}
			if tc.registered {
				if err := gatewayProvider(binary, home, key, false); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := os.Stat(filepath.Join(home, takeoverFile)); !os.IsNotExist(err) {
				t.Fatal(err)
			}
		})
	}
}
