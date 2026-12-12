package main

import (
	"os/exec"
	"strings"
)

func syncDesktopRunning() (bool, error) {
	raw, err := exec.Command("/bin/ps", "-axo", "comm=").Output()
	if err != nil {
		return false, err
	}
	for _, path := range strings.Split(string(raw), "\n") {
		if strings.HasSuffix(path, "/Contents/MacOS/ChatGPT") || strings.HasSuffix(path, "/Contents/MacOS/Codex") {
			return true, nil
		}
	}
	return false, nil
}
