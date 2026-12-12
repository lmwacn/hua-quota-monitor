package main

import (
	"os"

	"golang.org/x/sys/windows"
)

func openWriterLock(path string, create bool) (*os.File, error) {
	if create {
		return openStoreFile(path, true)
	}
	return openRollout(path)
}

func lockWriterFile(f *os.File) (bool, error) {
	h := windows.Handle(f.Fd())
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return false, err
	}
	if info.NumberOfLinks != 1 {
		return false, os.ErrInvalid
	}
	err := windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped))
	if err == windows.ERROR_LOCK_VIOLATION {
		return false, nil
	}
	return err == nil, err
}
