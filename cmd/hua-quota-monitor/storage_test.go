//go:build (darwin && cgo) || windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
)

func TestPrivateStoreFiles(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "账号", "auth.json")
	for _, content := range []string{"first", "second"} {
		if err := writePrivate(file, []byte(content)); err != nil {
			t.Fatal(err)
		}
		data, err := readRegular(file)
		if err != nil || string(data) != content {
			t.Fatalf("读取内容不符：%q，%v", data, err)
		}
	}
	if runtime.GOOS == "darwin" {
		info, err := os.Stat(file)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("私有文件权限异常：%v，%v", info, err)
		}
	}
	if _, err := readRegular(root); err == nil {
		t.Fatal("允许将目录当作普通文件读取")
	}
	if err := writePrivate(root, []byte("unexpected")); err == nil {
		t.Fatal("允许以文件替换目录")
	}
}

func TestStoreLinksRefused(t *testing.T) {
	root := t.TempDir()
	actual, link := filepath.Join(root, "original"), filepath.Join(root, "auth.json")
	if err := writePrivate(actual, []byte("unchanged")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(actual, link); err != nil {
		if runtime.GOOS == "windows" && (errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.Errno(1314))) {
			t.Skip("当前 Windows 环境无符号链接权限")
		}
		t.Fatal(err)
	}
	if _, err := readRegular(link); err == nil {
		t.Fatal("不应读取指向其他文件的授权路径")
	}
	if err := writePrivate(link, []byte("wrong")); err == nil {
		t.Fatal("不应写入重定向路径")
	}
	if lock, err := lockStore(link); err == nil {
		lock.Close()
		t.Fatal("不应通过重定向路径加锁")
	}
	if data, err := os.ReadFile(actual); err != nil || string(data) != "unchanged" {
		t.Fatalf("原始文件被改动：%v", err)
	}
}

func TestStoreSerializesWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".lock")
	first, err := lockStore(path)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		second, err := lockStore(path)
		if err == nil {
			err = second.Close()
		}
		done <- err
	}()
	select {
	case err := <-done:
		first.Close()
		t.Fatalf("首次持锁期间二次加锁已返回：%v", err)
	case <-time.After(40 * time.Millisecond):
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("关闭后未能释放锁")
	}
}

func TestStoreCaseCollision(t *testing.T) {
	store := accountStore{root: t.TempDir(), canonical: filepath.Join(t.TempDir(), "auth.json")}
	first := []byte(`{"tokens":{"account_id":"one","access_token":"first"}}`)
	second := []byte(`{"tokens":{"account_id":"two","access_token":"second"}}`)
	if err := store.add("First", "用户一", first); err != nil {
		t.Fatal(err)
	}
	if err := store.add("first", "用户二", second); err == nil {
		t.Fatal("允许大小写冲突的账号目录")
	}
	if data, err := readRegular(filepath.Join(store.root, "accounts", "First", "auth.json")); err != nil || string(data) != string(first) {
		t.Fatal("同名账号被覆盖", err)
	}
}
