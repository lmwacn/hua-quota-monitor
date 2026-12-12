//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -framework AppKit -framework QuartzCore
#include <stdlib.h>
#include "native.h"
*/
import "C"

import (
	"encoding/json"
	"errors"
	"github.com/lmwacn/codex-tide/assets"
	"os/exec"
	"strings"
	"unsafe"
)

func runNative() {
	icon := C.CBytes(assets.MenubarIcon)
	defer C.free(icon)
	appIcon := C.CBytes(assets.AppIcon)
	defer C.free(appIcon)
	C.run_menu(icon, C.size_t(len(assets.MenubarIcon)), appIcon, C.size_t(len(assets.AppIcon)))
}

func updateNative(encoded string) {
	withCString(encoded, func(value *C.char) { C.update_menu(value) })
}
func showBalance() bool { return C.show_balance() != 0 }
func saveBalance(show bool) {
	if show {
		C.save_balance(1)
	} else {
		C.save_balance(0)
	}
}
func chooseAuthFile() string { return takeCString(C.choose_auth_file()) }
func showAuthorizationURL(address string) {
	withCString(address, func(text *C.char) { C.show_authorization_url(text) })
}
func showFile(path string)     { withCString(path, func(text *C.char) { C.show_file(text) }) }
func quitNative()              { C.quit_menu() }
func openURL(url string) error { return exec.Command("/usr/bin/open", url).Run() }

//export quotaMenuAction
func quotaMenuAction(value *C.char) { handleMenuAction(C.GoString(value)) }

func withCString(value string, call func(*C.char)) {
	text := C.CString(value)
	defer C.free(unsafe.Pointer(text))
	call(text)
}

func takeCString(text *C.char) string {
	if text == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(text))
	return C.GoString(text)
}

func displayMessage(title, detail string) {
	withCString(title, func(t *C.char) {
		withCString(detail, func(d *C.char) { C.show_message(t, d) })
	})
}

func confirm(title, detail string) bool {
	var ok bool
	withCString(title, func(t *C.char) {
		withCString(detail, func(d *C.char) { ok = C.confirm_action(t, d) != 0 })
	})
	return ok
}

func ask(title, initial string) string {
	var answer string
	withCString(title, func(t *C.char) {
		withCString(initial, func(d *C.char) { answer = takeCString(C.read_text(t, d)) })
	})
	return strings.TrimSpace(answer)
}

func runningDesktops() ([]desktopApp, error) {
	var apps []desktopApp
	if err := json.Unmarshal([]byte(takeCString(C.desktop_apps())), &apps); err != nil {
		return nil, errors.New("无法确认 ChatGPT 是否正在运行")
	}
	return apps, nil
}
func (c *menuController) activate(name string) error {
	apps, err := runningDesktops()
	if err != nil {
		return err
	}
	if c.services.watch {
		if len(apps) > 1 {
			return errors.New("请关闭多余的桌面实例后重试")
		}
		if _, err := c.services.request("ready"); err != nil {
			return err
		}
		if len(apps) == 1 {
			if C.quit_desktop_wait(C.int(apps[0].PID)) == 0 {
				return errors.New("桌面客户端尚未退出，已取消切换")
			}
			defer C.open_desktop()
		}
		if _, err := c.services.request("sync"); err != nil {
			return err
		}
		if len(apps) == 1 {
			return c.store.change(name, "activate", "", nil)
		}
	}
	switch len(apps) {
	case 0:
		if err := c.store.change(name, "activate", "", nil); err != nil {
			return err
		}
		C.open_desktop()
		return nil
	case 1:
		return activateInDesktop(c.store, name, apps[0], func() bool {
			return C.confirm_restart_desktop_server() != 0
		})
	default:
		return errors.New("检测到多个 ChatGPT 桌面进程，请关闭多余实例后重试")
	}
}

func (c *menuController) switchMessage() string {
	if c.services.watch {
		return "退出客户端，同步项目后重启。"
	}
	return "Codex 重连，保留当前窗口。"
}

func acquireInstance() (bool, error) { return true, nil }
func nativeAction(value string) bool { return false }
