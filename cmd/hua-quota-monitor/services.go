//go:build darwin && cgo

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
)

type serviceReply struct {
	URL     string
	Changed bool
	Error   string
}

type menuServices struct {
	project, auth, store, base string
	watch                      bool
	mu                         sync.Mutex
	cmd                        *exec.Cmd
	input                      io.WriteCloser
	output                     *json.Decoder
}

func sourceProject() string {
	_, file, _, _ := runtime.Caller(0)
	if !filepath.IsAbs(file) {
		return ""
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

func (s *menuServices) start() error {
	script := filepath.Join(s.project, "menu_services.py")
	if !filepath.IsAbs(script) {
		return errors.New("请通过 --project-dir 指定项目目录")
	}
	if _, err := os.Stat(script); err != nil {
		return fmt.Errorf("找不到菜单服务，请通过 --project-dir 指定项目目录：%w", err)
	}
	python := filepath.Join(s.project, ".venv", "bin", "python")
	if _, err := os.Stat(python); os.IsNotExist(err) {
		python = "python3"
	}
	cmd := exec.Command(python, "-E", "-s", script, s.auth, s.store, s.base, strconv.FormatBool(s.watch))
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return err
	}
	s.cmd, s.input, s.output = cmd, in, json.NewDecoder(out)
	return nil
}

func (s *menuServices) request(operation string) (reply serviceReply, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cmd == nil {
		if err = s.start(); err != nil {
			return
		}
	}
	if _, err = fmt.Fprintln(s.input, operation); err == nil {
		err = s.output.Decode(&reply)
	}
	if err != nil {
		s.input.Close()
		s.cmd.Wait()
		s.cmd = nil
		return reply, fmt.Errorf("菜单服务通信失败，请检查项目目录和 Python 3.10+ 环境：%w", err)
	}
	if reply.Error != "" {
		err = errors.New(reply.Error)
	}
	return
}
