package main

import (
	"encoding/json"
	"testing"
	"unsafe"

	"github.com/lmwacn/codex-tide/assets"
)

func TestWindowsTrayIcon(t *testing.T) {
	// Shell_NotifyIconW 要求 CBSize 与当前架构的 NOTIFYICONDATAW 布局一致。
	expected := uintptr(976)
	if unsafe.Sizeof(uintptr(0)) == 4 {
		expected = 956
	}
	if n := unsafe.Sizeof(trayIconData{}); n != expected {
		t.Fatalf("NOTIFYICONDATAW 长度 %d，应为 %d", n, expected)
	}
	for _, data := range [][]byte{assets.AppIcon, assets.MenubarIcon} {
		icon := trayLoadIcon(data, 32)
		if icon == 0 {
			t.Fatal("无法从内嵌 PNG 加载图标")
		}
		trayUser.NewProc("DestroyIcon").Call(icon)
	}
}

func TestWindowsWidgetLegacyPreferences(t *testing.T) {
	var prefs widgetPreferences
	if err := json.Unmarshal([]byte(`{"x":-580,"y":221,"locked":false,"appearance":"translucent"}`), &prefs); err != nil {
		t.Fatal(err)
	}
	if prefs.X != -580 || prefs.Y != 221 || prefs.Hidden || prefs.Locked || prefs.Appearance != "translucent" {
		t.Fatal(prefs)
	}
}

func TestWindowsTrayRefreshClearsActions(t *testing.T) {
	old := trayLast.Load()
	defer trayLast.Store(old)
	widget := widgetWindow{}
	for _, data := range []string{`{"title":"","items":[{"title":"删除","action":"delete:first","checked":true}]}`, `{"title":"","items":[{"title":"正在刷新"}]}`} {
		trayLast.Store(&data)
		widget.refresh()
	}
	if len(widget.model.Items) != 1 || widget.model.Items[0].Action != "" || widget.model.Items[0].Checked {
		t.Fatalf("上一帧的操作未清除：%+v", widget.model.Items)
	}
}
