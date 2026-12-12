//go:build darwin && cgo

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
)

func findCLI() (string, error) {
	if path, err := exec.LookPath("codex"); err == nil {
		return path, nil
	}
	home, _ := os.UserHomeDir()
	candidates := []string{
		filepath.Join(home, ".npm-global/bin/codex"), filepath.Join(home, ".local/bin/codex"),
		"/opt/homebrew/bin/codex", "/usr/local/bin/codex",
	}
	if prefix := os.Getenv("NPM_CONFIG_PREFIX"); prefix != "" {
		candidates = append([]string{filepath.Join(prefix, "bin", "codex")}, candidates...)
	}
	for _, bundle := range []string{"/Applications/ChatGPT.app", "/Applications/Codex.app"} {
		candidates = append(candidates, filepath.Join(bundle, "Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex"))
	}
	for _, candidate := range candidates {
		if path, err := exec.LookPath(candidate); err == nil {
			return path, nil
		}
	}
	return "", errors.New("未找到 Codex CLI")
}

func desktopCLI() (string, error) {
	for _, bundle := range []string{"/Applications/ChatGPT.app", "/Applications/Codex.app"} {
		path := filepath.Join(bundle, "Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex")
		if binary, err := exec.LookPath(path); err == nil {
			return binary, nil
		}
	}
	return findCLI()
}

func codexPath(binary string) string {
	return filepath.Dir(binary) + ":/opt/homebrew/bin:/usr/local/bin:" + os.Getenv("PATH")
}

func configureCodexProcess(cmd *exec.Cmd)    {}
func stopLogin(cmd *exec.Cmd)                { cmd.Process.Signal(os.Interrupt) }
func gatewayAuth(key string) (string, []any) { return "/bin/cat", []any{key} }
func handleGatewayCredential() bool          { return false }
func sameConfigPath(a, b string) bool        { return filepath.Clean(a) == filepath.Clean(b) }
