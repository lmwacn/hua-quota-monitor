//go:build (darwin && cgo) || windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// 与 Codex try_acquire_for_publication 相同，先独占协调锁，再探测线程。
// 锁内只做最终校验与替换，避免阻塞同一目录的其他会话启动。
func withRolloutLock(home, id string, fn func() error) (bool, error) {
	if !historyUUID.MatchString(id) || !filepath.IsAbs(home) || filepath.Clean(home) != home {
		return false, os.ErrInvalid
	}
	// 系统临时目录常通过这两个 macOS 根目录别名提供。
	if runtime.GOOS == "darwin" && (strings.HasPrefix(home, "/var/") || strings.HasPrefix(home, "/tmp/")) {
		home = "/private" + home
	}
	dir := filepath.Join(home, "thread-writer-locks")
	for p := dir; ; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if !plainDirectory(info) {
			return false, os.ErrInvalid
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	coordination, err := tryRolloutLock(filepath.Join(dir, ".coordination.lock"), true)
	if err != nil || coordination == nil {
		return false, err
	}
	defer coordination.Close()
	thread, err := tryRolloutLock(filepath.Join(dir, strings.ToLower(id)+".lock"), false)
	// Codex 会在协调锁保护下清理空闲线程锁。缺失时不可自行创建。
	if !errors.Is(err, os.ErrNotExist) {
		if err != nil || thread == nil {
			return false, err
		}
		defer thread.Close()
	}
	return true, fn()
}

func tryRolloutLock(path string, create bool) (*os.File, error) {
	f, err := openWriterLock(path, create)
	if err != nil {
		return nil, err
	}
	ok, err := lockWriterFile(f)
	if !ok || err != nil {
		f.Close()
		return nil, err
	}
	info, err := f.Stat()
	if err == nil {
		current, e := os.Lstat(path)
		if e != nil || !info.Mode().IsRegular() || !os.SameFile(info, current) {
			err = os.ErrInvalid
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
