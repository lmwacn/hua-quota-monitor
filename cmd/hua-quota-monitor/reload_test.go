//go:build (darwin && cgo) || windows

package main

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReloadLifecycle(t *testing.T) {
	home := t.TempDir()
	config := filepath.Join(home, "config.toml")
	if err := os.WriteFile(config, []byte("model = 'test'"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, managed := range []bool{false, true} {
		job := &desktopReload{home: home, managed: managed, changed: time.Now()}
		c := menuController{store: accountStore{root: home}, reload: job, takeover: connectionState{Managed: managed}}
		calls := 0
		c.runReload(job, func(_ string, _ time.Time, commit func(func() error) error) error {
			calls++
			if calls == 1 {
				return errReloadBusy
			}
			if !c.acceptsNativeLocked() || c.takeover.ReloadState != "等待空闲" {
				t.Fatal(c.takeover)
			}
			return commit(func() error {
				if !c.takeover.Busy || c.takeover.ReloadState != "正在重连" {
					t.Fatal(c.takeover)
				}
				return errors.New("模拟后台未恢复")
			})
		})
		if !c.acceptsNativeLocked() || !c.takeover.RetryReload || c.takeover.Busy || c.takeover.Managed != managed || c.takeover.Verified {
			t.Fatal(c.takeover)
		}
		c.runReload(job, func(_ string, _ time.Time, commit func(func() error) error) error {
			return commit(func() error { return nil })
		})
		if c.acceptsNativeLocked() != managed || c.reload != nil || c.takeover.RetryReload || c.takeover.ReloadState != "" || c.takeover.Verified || c.takeover.Managed != managed {
			t.Fatal(c.takeover)
		}
	}
}

func TestReloadCancelledBeforeSignal(t *testing.T) {
	job := &desktopReload{home: t.TempDir()}
	c := menuController{reload: job}
	c.runReload(job, func(_ string, _ time.Time, commit func(func() error) error) error {
		c.clearReloadLocked()
		return commit(func() error { t.Fatal("旧任务发出了信号"); return nil })
	})
	if c.takeover.Busy || c.takeover.RetryReload {
		t.Fatal(c.takeover)
	}
}

func TestReloadRolloutBoundary(t *testing.T) {
	file := filepath.Join(t.TempDir(), "rollout-example.jsonl")
	data := `{"type":"event_msg","payload":{"type":"task_started","turn_id":"a"}}` + "\n" + strings.Repeat("x", (64<<10)-16)
	if err := os.WriteFile(file, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if busy, err := rolloutBusy(file, time.Now()); !busy || err != nil {
		t.Fatal(busy, err)
	}
}

func TestReloadStopWhileForwarding(t *testing.T) {
	g := &modelGateway{slots: make(chan struct{}, 1)}
	c := menuController{}
	c.gateway.server = &http.Server{Handler: g}
	g.slots <- struct{}{}
	for _, op := range []string{"quit", "gateway-toggle"} {
		if err := c.finishStopLocked(op); err == nil || g.stopping.Load() {
			t.Fatal("关闭时中断了正在转发的请求", op, err)
		}
	}
}

func TestReloadFailedRestoreKeepsGateway(t *testing.T) {
	c := menuController{reload: &desktopReload{}, takeover: connectionState{RetryReload: true}}
	for _, op := range []string{"quit", "gateway-toggle"} {
		g := &modelGateway{slots: make(chan struct{}, 1)}
		c.gateway.server = &http.Server{Handler: g}
		for i := 0; i <= 1; i++ {
			if err := c.changeConnection(op); err == nil || !c.acceptsNativeLocked() || g.stopping.Load() {
				t.Fatal("重连失败后仍需保护旧后台", op, err)
			}
			if i == 0 {
				g.slots <- struct{}{}
			}
		}
	}
}
