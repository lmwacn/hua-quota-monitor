//go:build darwin && cgo

package main

import (
	"os"
	"path/filepath"
	"syscall"
)

func plainDirectory(info os.FileInfo) bool           { return info.IsDir() }
func secureDirectory(path string) error              { return os.Chmod(path, 0700) }
func createPrivateTemp(dir string) (*os.File, error) { return os.CreateTemp(dir, ".hua-quota-*") }

func openRollout(path string) (*os.File, error) { return openNoFollow(path) }

func openNoFollow(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

func lockStore(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func replacePrivate(temp, path string) error {
	if err := os.Rename(temp, path); err != nil {
		return err
	}
	parent, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}
