package main

import (
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var (
	dlgUser     = syscall.NewLazyDLL("user32.dll")
	dlgKernel   = syscall.NewLazyDLL("kernel32.dll")
	dlgCommon   = syscall.NewLazyDLL("comdlg32.dll")
	dlgCallback = syscall.NewCallback(dlgProc)
	dlgAnswers  sync.Map
)

func dlgText(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", "�"))
	return p
}

func dlgMessage(title, detail string, flags uintptr) uintptr {
	n, _, _ := dlgUser.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(dlgText(detail))), uintptr(unsafe.Pointer(dlgText(title))), flags|0x10000|0x40000)
	return n
}

func displayMessage(title, detail string) { dlgMessage(title, detail, 0x40) }

func confirm(title, detail string) bool { return dlgMessage(title, detail, 0x121) == 1 }

func openURL(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("链接无效")
	}
	r, _, _ := syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteW").Call(0, uintptr(unsafe.Pointer(dlgText("open"))), uintptr(unsafe.Pointer(dlgText(address))), 0, 0, 1)
	if r <= 32 {
		return fmt.Errorf("无法启动默认浏览器（%d）", r)
	}
	return nil
}

func showFile(path string) {
	var buf [32768]uint16
	n, _, err := dlgKernel.NewProc("GetWindowsDirectoryW").Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 || n >= uintptr(len(buf)) {
		displayMessage("无法定位资源管理器", err.Error())
		return
	}
	cmd := exec.Command(filepath.Join(syscall.UTF16ToString(buf[:]), "explorer.exe"), "/select,", filepath.Clean(path))
	if err := cmd.Start(); err != nil {
		displayMessage("无法打开文件所在位置", err.Error())
		return
	}
	go cmd.Wait()
}

func copyText(value string) error {
	text, err := syscall.UTF16FromString(value)
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// EmptyClipboard 需要真实所有者，不能用空句柄打开剪贴板。
	hwnd, _, err := dlgUser.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(dlgText("STATIC"))), 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	if hwnd == 0 {
		return err
	}
	defer dlgUser.NewProc("DestroyWindow").Call(hwnd)
	if ok, _, e := dlgUser.NewProc("OpenClipboard").Call(hwnd); ok == 0 {
		return e
	}
	defer dlgUser.NewProc("CloseClipboard").Call()
	mem, _, err := dlgKernel.NewProc("GlobalAlloc").Call(2, uintptr(len(text)*2))
	if mem == 0 {
		return err
	}
	defer func() {
		if mem != 0 {
			dlgKernel.NewProc("GlobalFree").Call(mem)
		}
	}()
	dest, _, err := dlgKernel.NewProc("GlobalLock").Call(mem)
	if dest == 0 {
		return err
	}
	dlgKernel.NewProc("RtlMoveMemory").Call(dest, uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)*2))
	dlgKernel.NewProc("GlobalUnlock").Call(mem)
	if ok, _, e := dlgUser.NewProc("EmptyClipboard").Call(); ok == 0 {
		return e
	}
	if ok, _, e := dlgUser.NewProc("SetClipboardData").Call(13, mem); ok == 0 {
		return e
	}
	mem = 0
	return nil
}

func chooseAuthFile() string {
	var file [32768]uint16
	filter := append(syscall.StringToUTF16("Codex 登录文件 (*.json)"), syscall.StringToUTF16("*.json")...)
	filter = append(filter, 0)
	var ofn struct {
		size                           uint32
		owner, instance                uintptr
		filter, custom                 *uint16
		maxCustom, index               uint32
		file                           *uint16
		maxFile                        uint32
		fileTitle                      *uint16
		maxTitle                       uint32
		dir, title                     *uint16
		flags                          uint32
		offset, ext                    uint16
		defExt                         *uint16
		data, hook, template, reserved uintptr
		unused, ex                     uint32
	}
	ofn.size = uint32(unsafe.Sizeof(ofn))
	ofn.filter = &filter[0]
	ofn.file = &file[0]
	ofn.maxFile = uint32(len(file))
	ofn.title = dlgText("选择 Codex 的 auth.json")
	ofn.flags = 0x1808 | 0x80000 | 4
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if ok, _, _ := dlgCommon.NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&ofn))); ok == 0 {
		if reason, _, _ := dlgCommon.NewProc("CommDlgExtendedError").Call(); reason != 0 {
			displayMessage("文件选择失败", fmt.Sprintf("系统错误 %d", reason))
		}
		return ""
	}
	return syscall.UTF16ToString(file[:])
}

// 标准 DLGTEMPLATE 使用 WORD，控件起始位置按 DWORD 对齐。
func dlgTemplate(title, initial string, auth bool) []uint16 {
	buf := []uint16{0x08c0, 0x80c8, 0, 0, 3, 0, 0, 240, 70, 0, 0}
	buf = append(buf, syscall.StringToUTF16(strings.ReplaceAll(title, "\x00", "�"))...)
	buf = append(buf, 10)
	buf = append(buf, syscall.StringToUTF16("Microsoft YaHei UI")...)
	add := func(style uint32, x, y, w, h, id, class uint16, text string) {
		if len(buf)%2 != 0 {
			buf = append(buf, 0)
		}
		buf = append(buf, uint16(style), uint16(style>>16), 0, 0, x, y, w, h, id, 0xffff, class)
		buf = append(buf, syscall.StringToUTF16(strings.ReplaceAll(text, "\x00", "�"))...)
		buf = append(buf, 0)
	}
	if auth {
		buf[4] = 4
		add(0x50000000, 10, 9, 220, 25, 101, 0x82, "请在浏览器中完成登录，Tide 会自动更新账号。")
		add(0x50010001, 10, 42, 90, 18, 1, 0x80, "打开默认浏览器")
		add(0x50010000, 105, 42, 60, 18, 3, 0x80, "复制链接")
		add(0x50010000, 170, 42, 60, 18, 2, 0x80, "取消授权")
	} else {
		add(0x50810080, 10, 11, 220, 19, 100, 0x81, initial)
		add(0x50010001, 106, 42, 60, 18, 1, 0x80, "确认")
		add(0x50010000, 170, 42, 60, 18, 2, 0x80, "取消")
	}
	return buf
}

func dlgProc(hwnd, msg, w, l uintptr) uintptr {
	switch msg {
	case 0x110:
		if field, _, _ := dlgUser.NewProc("GetDlgItem").Call(hwnd, 100); field != 0 {
			dlgUser.NewProc("SendMessageW").Call(field, 0xc5, 1024, 0)
		}
		return 1
	case 0x111:
		id := w & 0xffff
		if id != 1 && id != 2 && id != 3 {
			return 0
		}
		if id == 1 {
			var buf [1025]uint16
			if n, _, _ := dlgUser.NewProc("GetDlgItemTextW").Call(hwnd, 100, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); n > 0 {
				tid, _, _ := dlgKernel.NewProc("GetCurrentThreadId").Call()
				dlgAnswers.Store(tid, strings.TrimSpace(syscall.UTF16ToString(buf[:])))
			}
		}
		dlgUser.NewProc("EndDialog").Call(hwnd, id)
		return 1
	case 0x10:
		dlgUser.NewProc("EndDialog").Call(hwnd, 2)
		return 1
	}
	return 0
}

func dlgRun(title, initial string, auth bool) (uintptr, string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	tpl := dlgTemplate(title, initial, auth)
	instance, _, _ := dlgKernel.NewProc("GetModuleHandleW").Call(0)
	id, _, err := dlgUser.NewProc("DialogBoxIndirectParamW").Call(instance, uintptr(unsafe.Pointer(&tpl[0])), 0, dlgCallback, 0)
	if id == ^uintptr(0) {
		displayMessage("无法显示对话框", err.Error())
	}
	if !auth && id == 1 {
		tid, _, _ := dlgKernel.NewProc("GetCurrentThreadId").Call()
		if text, ok := dlgAnswers.LoadAndDelete(tid); ok {
			return id, text.(string)
		}
	}
	return id, ""
}

func ask(title, initial string) string {
	_, answer := dlgRun(title, initial, false)
	return answer
}

func showAuthorizationURL(address string) {
	go func() {
		id, _ := dlgRun("ChatGPT 网页授权", "", true)
		var err error
		switch id {
		case 1:
			err = openURL(address)
		case 3:
			err = copyText(address)
		case 2:
			controller.mu.Lock()
			if controller.loginURL == address && controller.loginCancel != nil {
				controller.loginCancel()
			}
			controller.mu.Unlock()
		}
		if err != nil {
			displayMessage("网页授权未完成", err.Error())
		}
	}()
}
