//go:build (darwin && cgo) || windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRolloutLock(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "thread-writer-locks")
	thread := filepath.Join(dir, historyTestA+".lock")
	called := 0
	publish := func() error { called++; return nil }
	if ok, err := withRolloutLock(home, historyTestA, publish); ok || err != nil || called != 0 {
		t.Fatal("无锁目录不应发布", ok, err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if ok, err := withRolloutLock(home, "../"+historyTestA, publish); ok || err == nil || called != 0 {
		t.Fatal("应拒绝无效 ID", ok, err)
	}
	if ok, err := withRolloutLock(home, historyTestA, publish); !ok || err != nil || called != 1 {
		t.Fatal("无活动线程应可发布", ok, err)
	}
	if _, err := os.Lstat(thread); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("不应创建线程锁", err)
	}
	if err := os.WriteFile(thread, []byte("codex"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{thread, filepath.Join(dir, ".coordination.lock")} {
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			t.Fatal(err)
		}
		f, err := tryRolloutLock(real, false)
		if err != nil || f == nil {
			t.Fatal("测试锁不可用", err)
		}
		ok, err := withRolloutLock(home, strings.ToUpper(historyTestA), publish)
		f.Close()
		if ok || err != nil || called != 1 {
			t.Fatal("活动线程不应发布", ok, err)
		}
	}
	sentinel := errors.New("替换失败")
	ok, err := withRolloutLock(home, historyTestA, func() error {
		if got, e := withRolloutLock(home, historyTestB, publish); e != nil || got || called != 1 {
			t.Error("发布时应持有协调锁", got, e)
		}
		return sentinel
	})
	if !ok || !errors.Is(err, sentinel) {
		t.Fatal("发布错误未透传", ok, err)
	}
	if ok, err := withRolloutLock(home, historyTestA, publish); !ok || err != nil || called != 2 {
		t.Fatal("发布后未释放", ok, err)
	}
	if data, err := os.ReadFile(thread); err != nil || string(data) != "codex" {
		t.Fatal("线程锁被改写", err)
	}
}

func TestRolloutLockRejectLinks(t *testing.T) {
	for _, name := range []string{"home", "dir", ".coordination.lock", historyTestA + ".lock", "hardlink"} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			dir := filepath.Join(home, "thread-writer-locks")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(home, "target")
			if err := os.WriteFile(target, nil, 0600); err != nil {
				t.Fatal(err)
			}
			var err error
			switch name {
			case "home":
				real := home
				home = filepath.Join(t.TempDir(), "linked")
				err = os.Symlink(real, home)
			case "dir":
				home = t.TempDir()
				err = os.Symlink(dir, filepath.Join(home, "thread-writer-locks"))
			case "hardlink":
				err = os.Link(target, filepath.Join(dir, historyTestA+".lock"))
			default:
				err = os.Symlink(target, filepath.Join(dir, name))
			}
			if err != nil {
				t.Skip(err)
			}
			ok, err := withRolloutLock(home, historyTestA, func() error { t.Fatal("不应发布"); return nil })
			if ok || err == nil {
				t.Fatal("未拒绝链接", name, ok, err)
			}
		})
	}
}
