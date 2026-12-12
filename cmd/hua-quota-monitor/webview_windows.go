package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

//go:embed winui/index.html
var panelHTML string

//go:embed winui/style.css
var panelCSS string

//go:embed winui/app.js
var panelJS string

const panelUpdate = 0x8000 + 189

// WebView2、窗口和脚本调用只在托盘消息线程执行。
var panelHWND atomic.Uintptr
var panelLatest atomic.Pointer[string]
var panelRoutes atomic.Bool
var panelQueued atomic.Bool
var winPanel struct {
	browser        *edge.Chromium
	nonce          string
	ready, loading bool
}

func updateWindowsPanel(encoded string) {
	panelLatest.Store(&encoded)
	if h := panelHWND.Load(); h != 0 && !panelQueued.Swap(true) {
		trayPost.Call(h, panelUpdate, 0, 0)
	}
}

func requestWindowsRoutes() {
	panelRoutes.Store(true)
	showWindowsPanelFromTray()
}

func nativeAction(action string) bool {
	switch action {
	case "show-routes":
		requestWindowsRoutes()
	case "copy-address":
		if err := copyText("http://" + gatewayAddress + "/v1"); err != nil {
			displayMessage("复制失败", err.Error())
		}
	case "github":
		if err := openURL("https://github.com/lmwacn/codex-tide"); err != nil {
			displayMessage("无法打开 GitHub", err.Error())
		}
	default:
		return windowsWidgetAction(action)
	}
	return true
}

func panelRender() {
	if !winPanel.ready {
		return
	}
	raw := panelLatest.Load()
	if raw == nil {
		return
	}
	widget, _ := json.Marshal(windowsWidgetState())
	// 只有由本进程载入的本地页面才能接收模型和发送操作。
	script := "if(window.tidePage==='" + winPanel.nonce + "'){window.tideReceive(Object.assign(" + *raw + ",{widget:" + string(widget) + "}));"
	if panelRoutes.Swap(false) {
		script += "window.tideReceive({page:'routes'});"
	}
	winPanel.browser.Eval(script + "}")
}

func panelMessage(message string) {
	action, ok := strings.CutPrefix(message, winPanel.nonce+":")
	if !ok || len(action) > 65536 {
		return
	}
	switch action {
	case "ready":
		winPanel.ready = true
		panelRender()
	case "close":
		trayUser.NewProc("ShowWindow").Call(panelHWND.Load(), 0)
	default:
		go handleMenuAction(action)
	}
}

func panelDocument(nonce string) string {
	policy := "<meta http-equiv=\"Content-Security-Policy\" content=\"default-src 'none'; img-src data:; style-src 'unsafe-inline'; script-src 'nonce-" + nonce + "'; base-uri 'none'; form-action 'none'\">"
	head := strings.Replace(panelHTML, "<head>", "<head>"+policy, 1)
	head = strings.Replace(head, `<link rel="stylesheet" href="style.css">`, "<style>"+panelCSS+"</style>", 1)
	bridge := "window.tidePage='" + nonce + "';window.tideSend=a=>window.chrome.webview.postMessage(window.tidePage+':'+a);window.addEventListener('drop',e=>e.preventDefault());"
	return strings.Replace(head, `<script src="app.js"></script>`, "<script nonce=\""+nonce+"\">"+bridge+"\n"+panelJS+"\n</script>", 1)
}

func createPanel(x, y int) error {
	if err := windows.SetDefaultDllDirectories(windows.LOAD_LIBRARY_SEARCH_SYSTEM32); err != nil {
		return err
	}
	version, err := webviewloader.GetInstalledVersion()
	if err != nil {
		return fmt.Errorf("无法加载 WebView2：%w", err)
	}
	if version == "" {
		return errors.New("请先安装 Microsoft Edge WebView2 运行时，右键托盘仍可查看额度")
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	var random [24]byte
	if _, err = rand.Read(random[:]); err != nil {
		return err
	}
	winPanel.nonce = hex.EncodeToString(random[:])
	instance, _, _ := trayKernel.NewProc("GetModuleHandleW").Call(0)
	class := struct {
		Style                              uint32
		Proc                               uintptr
		ClassExtra, WindowExtra            int32
		Instance, Icon, Cursor, Background uintptr
		Menu, Name                         *uint16
	}{Style: 0x20000, Proc: syscall.NewCallback(panelProc), Instance: instance, Background: 6, Name: trayText("Tide.AccountPanel")}
	if id, _, e := trayUser.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&class))); id == 0 && !errors.Is(e, syscall.Errno(1410)) {
		return e
	}
	hwnd, _, e := trayUser.NewProc("CreateWindowExW").Call(0x88, uintptr(unsafe.Pointer(class.Name)), uintptr(unsafe.Pointer(trayText("Tide"))), 0x82000000, uintptr(x), uintptr(y), 360, 580, 0, 0, instance, 0)
	if hwnd == 0 {
		return e
	}
	browser := edge.NewChromium()
	browser.DataPath = filepath.Join(dir, "Tide", "WebView2")
	browser.SetGlobalPermission(edge.CoreWebView2PermissionStateDeny)
	browser.MessageCallback = panelMessage
	if !browser.Embed(hwnd) {
		trayUser.NewProc("DestroyWindow").Call(hwnd)
		return errors.New("无法创建 WebView2 面板，请检查运行时与缓存目录")
	}
	if settings, e := browser.GetSettings(); e == nil {
		settings.PutAreDevToolsEnabled(false)
		settings.PutAreDefaultContextMenusEnabled(false)
		settings.PutIsStatusBarEnabled(false)
		settings.PutIsZoomControlEnabled(false)
	}
	winPanel.browser = browser
	panelHWND.Store(hwnd)
	browser.NavigateToString(panelDocument(winPanel.nonce))
	return nil
}

func showWindowsPanel(x, y int) {
	if winPanel.loading {
		return
	}
	if panelHWND.Load() == 0 {
		winPanel.loading = true
		err := createPanel(x, y)
		winPanel.loading = false
		if err != nil {
			displayMessage("Tide 面板", err.Error())
			return
		}
	}
	hwnd := panelHWND.Load()
	r := trayRect{int32(x), int32(y), int32(x + 1), int32(y + 1)}
	monitor, _, _ := trayUser.NewProc("MonitorFromRect").Call(uintptr(unsafe.Pointer(&r)), 2)
	info := struct {
		Size         uint32
		Bounds, Work trayRect
		Flags        uint32
	}{}
	info.Size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := trayUser.NewProc("GetMonitorInfoW").Call(monitor, uintptr(unsafe.Pointer(&info))); ok == 0 {
		return
	}
	// 先移动到目标显示器，再按该屏幕的 DPI 计算可见区域。
	trayUser.NewProc("SetWindowPos").Call(hwnd, ^uintptr(0), uintptr(x), uintptr(y), 0, 0, 0x11)
	dpi := uintptr(96)
	if get := trayUser.NewProc("GetDpiForWindow"); get.Find() == nil {
		if n, _, _ := get.Call(hwnd); n != 0 {
			dpi = n
		}
	}
	scale := func(v int) int { return (v*int(dpi) + 48) / 96 }
	work := info.Work
	w := min(scale(360), int(work.Right-work.Left)-12)
	h := min(scale(580), int(work.Bottom-work.Top)-12)
	left := max(int(work.Left)+6, min(x-w/2, int(work.Right)-w-6))
	top := y - h - scale(10)
	if top < int(work.Top)+6 {
		top = min(y+scale(10), int(work.Bottom)-h-6)
	}
	region, _, _ := trayGDI.NewProc("CreateRoundRectRgn").Call(0, 0, uintptr(w+1), uintptr(h+1), uintptr(scale(22)), uintptr(scale(22)))
	if region != 0 {
		if ok, _, _ := trayUser.NewProc("SetWindowRgn").Call(hwnd, region, 1); ok == 0 {
			trayGDI.NewProc("DeleteObject").Call(region)
		}
	}
	trayUser.NewProc("SetWindowPos").Call(hwnd, ^uintptr(0), uintptr(left), uintptr(top), uintptr(w), uintptr(h), 0x40)
	trayUser.NewProc("SetForegroundWindow").Call(hwnd)
	winPanel.browser.Resize()
	winPanel.browser.Focus()
	panelRender()
	go handleMenuAction("inspect-takeover")
}

func panelProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	switch msg {
	case panelUpdate:
		panelQueued.Store(false)
		panelRender()
		return 0
	case 0x10:
		trayUser.NewProc("ShowWindow").Call(hwnd, 0)
		return 0
	case 0x06:
		if wp&0xffff == 0 {
			trayUser.NewProc("ShowWindow").Call(hwnd, 0)
		}
	case 5:
		if winPanel.browser != nil {
			winPanel.browser.Resize()
		}
	}
	return trayDef(hwnd, msg, wp, lp)
}
