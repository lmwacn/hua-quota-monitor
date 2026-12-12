//go:build darwin && cgo

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestContextSettingsPanel(t *testing.T) {
	if os.Getenv("TIDE_TEST_APPKIT") != "1" {
		t.Skip("设置 TIDE_TEST_APPKIT=1 在 macOS 图形会话中运行")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "_cgo_export.h"), []byte("void quotaMenuAction(char *action);\n"), 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "context_settings")
	cmd := exec.Command("clang", "-I.", "-I"+dir, "-framework", "Cocoa", "-framework", "QuartzCore",
		"testdata/context_settings.m", "-o", binary)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("编译设置面板失败 %v\n%s", err, out)
	}
	if out, err := exec.Command(binary).CombinedOutput(); err != nil {
		t.Fatalf("验证设置面板失败 %v\n%s", err, out)
	}
}
