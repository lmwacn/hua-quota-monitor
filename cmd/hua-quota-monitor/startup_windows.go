package main

import (
	"errors"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

var dlgRegistry = syscall.NewLazyDLL("advapi32.dll")

const dlgRunKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const dlgPrefKey = `Software\Tide`
const dlgRunName = "CodexTide"

func dlgRegRead(path, name string, flags uint32, buf unsafe.Pointer, size *uint32) error {
	code, _, _ := dlgRegistry.NewProc("RegGetValueW").Call(syscall.HKEY_CURRENT_USER, uintptr(unsafe.Pointer(dlgText(path))), uintptr(unsafe.Pointer(dlgText(name))), uintptr(flags), 0, uintptr(buf), uintptr(unsafe.Pointer(size)))
	if code != 0 {
		return syscall.Errno(code)
	}
	return nil
}

func dlgRegWrite(path, name string, kind uint32, buf unsafe.Pointer, size uintptr) error {
	code, _, _ := dlgRegistry.NewProc("RegSetKeyValueW").Call(syscall.HKEY_CURRENT_USER, uintptr(unsafe.Pointer(dlgText(path))), uintptr(unsafe.Pointer(dlgText(name))), uintptr(kind), uintptr(buf), size)
	if code != 0 {
		return syscall.Errno(code)
	}
	return nil
}

func showBalance() bool {
	var value uint32
	size := uint32(4)
	err := dlgRegRead(dlgPrefKey, "ShowBalance", 0x10, unsafe.Pointer(&value), &size)
	if errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
		return true
	}
	if err != nil {
		displayMessage("无法读取菜单栏设置", err.Error())
		return false
	}
	return value != 0
}

func saveBalance(show bool) {
	var value uint32
	if show {
		value = 1
	}
	if err := dlgRegWrite(dlgPrefKey, "ShowBalance", syscall.REG_DWORD, unsafe.Pointer(&value), 4); err != nil {
		displayMessage("无法保存菜单栏设置", err.Error())
	}
}

func startupState() (string, error) {
	var buf [1024]uint16
	size := uint32(unsafe.Sizeof(buf))
	err := dlgRegRead(dlgRunKey, dlgRunName, 2, unsafe.Pointer(&buf[0]), &size)
	if errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
		return "已关闭", nil
	}
	if err != nil {
		return "无法检测", err
	}
	exe, err := os.Executable()
	if err != nil {
		return "无法检测", err
	}
	if !strings.EqualFold(syscall.UTF16ToString(buf[:]), `"`+exe+`"`) {
		return "配置冲突", errors.New("登录启动项与当前 Tide 应用不匹配")
	}
	return "已开启", nil
}

func detachStartup() {}

func setStartup(enabled bool) error {
	state, err := startupState()
	if err != nil {
		return err
	}
	if (state == "已开启") == enabled {
		return nil
	}
	if enabled {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		cmd, err := syscall.UTF16FromString(`"` + exe + `"`)
		if err != nil {
			return err
		}
		if len(cmd) > 260 {
			return errors.New("应用路径过长，请将 Tide 移到较短的路径")
		}
		if err := dlgRegWrite(dlgRunKey, dlgRunName, syscall.REG_SZ, unsafe.Pointer(&cmd[0]), uintptr(len(cmd)*2)); err != nil {
			return err
		}
	} else {
		code, _, _ := dlgRegistry.NewProc("RegDeleteKeyValueW").Call(syscall.HKEY_CURRENT_USER, uintptr(unsafe.Pointer(dlgText(dlgRunKey))), uintptr(unsafe.Pointer(dlgText(dlgRunName))))
		if code != 0 {
			return syscall.Errno(code)
		}
	}
	state, err = startupState()
	if err != nil {
		return err
	}
	if (state == "已开启") != enabled {
		return errors.New("登录启动设置未生效")
	}
	return nil
}
