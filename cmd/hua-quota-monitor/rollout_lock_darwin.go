//go:build darwin && cgo

package main

import (
	"os"

	"golang.org/x/sys/unix"
)

func openWriterLock(path string, create bool) (*os.File, error) {
	flags := os.O_RDWR | unix.O_NOFOLLOW_ANY | unix.O_NONBLOCK
	if create {
		flags |= os.O_CREATE
	}
	return os.OpenFile(path, flags, 0600)
}

func lockWriterFile(f *os.File) (bool, error) {
	var stat unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &stat); err != nil {
		return false, err
	}
	if stat.Nlink != 1 || stat.Mode&unix.S_IFMT != unix.S_IFREG {
		return false, os.ErrInvalid
	}
	err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if err == unix.EWOULDBLOCK {
		return false, nil
	}
	return err == nil, err
}
