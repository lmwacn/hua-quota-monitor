package main

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	storeLockFile   = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")
	storeMoveFile   = syscall.NewLazyDLL("kernel32.dll").NewProc("MoveFileExW")
	storeDescriptor = syscall.NewLazyDLL("advapi32.dll").NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
)

func plainDirectory(info os.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && info.IsDir() && data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

// 沿用已有用户目录 ACL，避免修改调用方目录。授权文件另设独立 DACL。
func secureDirectory(string) error { return nil }

func openStoreFile(path string, lock bool) (*os.File, error) {
	return openSharedFile(path, lock, false)
}
func openRollout(path string) (*os.File, error) { return openSharedFile(path, false, true) }

func openSharedFile(path string, lock, allowWriter bool) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	access, creation, share := uint32(syscall.GENERIC_READ), uint32(syscall.OPEN_EXISTING), uint32(syscall.FILE_SHARE_READ|syscall.FILE_SHARE_DELETE)
	if allowWriter {
		share |= syscall.FILE_SHARE_WRITE
	}
	if lock {
		access |= syscall.GENERIC_WRITE
		creation = syscall.OPEN_ALWAYS
		share = syscall.FILE_SHARE_READ | syscall.FILE_SHARE_WRITE
	}
	h, err := syscall.CreateFile(name, access, share, nil, creation, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &info); err != nil {
		syscall.CloseHandle(h)
		return nil, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	if info.FileAttributes&(syscall.FILE_ATTRIBUTE_REPARSE_POINT|syscall.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		syscall.CloseHandle(h)
		return nil, fmt.Errorf("路径必须是普通文件：%s", path)
	}
	return os.NewFile(uintptr(h), path), nil
}

func openNoFollow(path string) (*os.File, error) { return openStoreFile(path, false) }

func lockStore(path string) (*os.File, error) {
	file, err := openStoreFile(path, true)
	if err != nil {
		return nil, err
	}
	// 与 Python msvcrt.locking 互斥，锁定从偏移 0 开始的一个字节，句柄关闭即解锁。
	const exclusive = 2
	var offset syscall.Overlapped
	ok, _, err := storeLockFile.Call(file.Fd(), exclusive, 0, 1, 0, uintptr(unsafe.Pointer(&offset)))
	if ok == 0 {
		file.Close()
		return nil, &os.PathError{Op: "LockFileEx", Path: path, Err: err}
	}
	if info, err := file.Stat(); err != nil {
		file.Close()
		return nil, err
	} else if info.Size() == 0 {
		if _, err := file.Write([]byte{0}); err != nil {
			file.Close()
			return nil, err
		}
	}
	return file, nil
}

func createPrivateTemp(dir string) (*os.File, error) {
	token, err := syscall.OpenCurrentProcessToken()
	if err != nil {
		return nil, err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return nil, err
	}
	sid, err := user.User.Sid.String()
	if err != nil {
		return nil, err
	}
	acl, err := syscall.UTF16PtrFromString("D:P(A;;FA;;;SY)(A;;FA;;;" + sid + ")")
	if err != nil {
		return nil, err
	}
	var attrs syscall.SecurityAttributes
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	ok, _, err := storeDescriptor.Call(uintptr(unsafe.Pointer(acl)), 1, uintptr(unsafe.Pointer(&attrs.SecurityDescriptor)), 0)
	if ok == 0 {
		return nil, err
	}
	defer syscall.LocalFree(syscall.Handle(attrs.SecurityDescriptor))
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, fmt.Sprintf(".hua-quota-%x", nonce))
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_WRITE, 0, &attrs, syscall.CREATE_NEW, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "create", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

func replacePrivate(temp, path string) error {
	src, err := syscall.UTF16PtrFromString(temp)
	if err != nil {
		return err
	}
	dst, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	// 同目录替换。Windows 不能像 Unix 一样对只读目录句柄执行 fsync。
	const replaceExisting, writeThrough = 1, 8
	ok, _, err := storeMoveFile.Call(uintptr(unsafe.Pointer(src)), uintptr(unsafe.Pointer(dst)), replaceExisting|writeThrough)
	if ok == 0 {
		return &os.LinkError{Op: "MoveFileEx", Old: temp, New: path, Err: err}
	}
	return nil
}
