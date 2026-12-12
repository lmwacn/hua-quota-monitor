//go:build (darwin && cgo) || windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"time"
)

var errReloadBusy = errors.New("等待 Codex 任务结束")
var errReloadSuperseded = errors.New("接管目标已变更")

type desktopReload struct {
	home     string
	changed  time.Time
	managed  bool
	stop     string
	signaled bool
}

// 恢复直连时，旧后台在任务结束前仍会沿用原地址。
func (c *menuController) acceptsNativeLocked() bool {
	return c.takeover.Managed || (c.reload != nil && !c.reload.managed && !c.reload.signaled)
}

func (c *menuController) clearReloadLocked() {
	c.reload = nil
	c.takeover.ReloadState = ""
	c.takeover.ReloadHint = ""
	c.takeover.RetryReload = false
}

func (c *menuController) scheduleReloadLocked(home, op string) {
	c.clearReloadLocked()
	job := &desktopReload{home: home, managed: c.takeover.Managed, changed: time.Now()}
	if op == "quit" || op == "gateway-toggle" {
		job.stop = op
	}
	if op == "resume" {
		info, err := os.Stat(filepath.Join(home, "config.toml"))
		if err != nil {
			c.takeover.Problem = "无法核对接管配置时间"
			return
		}
		job.changed = info.ModTime()
	}
	c.reload = job
	c.startReloadLocked(job)
}

func (c *menuController) startReloadLocked(job *desktopReload) {
	c.takeover.RetryReload = false
	c.takeover.ReloadState = "正在恢复"
	if job.managed {
		c.takeover.ReloadState = "正在接管"
	}
	c.takeover.ReloadHint = "正在检查桌面任务，空闲后自动重连"
	go c.runReload(job, platformReload)
}

func (c *menuController) reloadReadyLocked(job *desktopReload) error {
	if c.reload != job || c.takeover.Managed != job.managed || c.takeover.Problem != "" {
		return errReloadSuperseded
	}
	if c.takeover.Busy || c.mutating || c.loginCancel != nil {
		return errReloadBusy
	}
	if c.gateway.server != nil && len(c.gateway.server.Handler.(*modelGateway).slots) > 0 {
		return errReloadBusy
	}
	return nil
}

type reloader func(string, time.Time, func(func() error) error) error

func (c *menuController) runReload(job *desktopReload, run reloader) {
	started := time.Now()
	longWait := false
	for {
		c.mu.Lock()
		err := c.reloadReadyLocked(job)
		c.mu.Unlock()
		committed := false
		if err == nil {
			err = run(job.home, job.changed, func(signal func() error) error {
				c.mu.Lock()
				defer c.mu.Unlock()
				if err := c.reloadReadyLocked(job); err != nil {
					return err
				}
				info, err := os.Stat(filepath.Join(job.home, "config.toml"))
				if err != nil && !(!job.managed && os.IsNotExist(err)) {
					return errors.New("无法读取 Codex 配置，请检查后重试")
				}
				if info != nil && info.ModTime().After(job.changed) {
					return errors.New("配置已变化，请核对后重试")
				}
				committed = true
				c.takeover.Busy = true
				c.takeover.ReloadState = "正在重连"
				c.takeover.ReloadHint = "保留登录与窗口，等待桌面后台重新连接"
				c.renderLocked()
				err = signal()
				job.signaled = err == nil
				return err
			})
		}
		c.mu.Lock()
		if committed {
			c.takeover.Busy = false
		}
		if c.reload != job {
			c.mu.Unlock()
			return
		}
		if errors.Is(err, errReloadBusy) {
			if c.takeover.ReloadState != "等待空闲" || (!longWait && time.Since(started) >= 2*time.Minute) {
				longWait = time.Since(started) >= 2*time.Minute
				c.takeover.ReloadState = "等待空闲"
				c.takeover.ReloadHint = "任务结束后自动重连，不中断当前任务"
				if !job.managed {
					c.takeover.ReloadHint = "任务结束后恢复直连，等待期间仍走网关"
				}
				if longWait {
					c.takeover.ReloadHint += "。若任务已结束，请重开 Codex"
				}
				c.renderLocked()
			}
			c.mu.Unlock()
			time.Sleep(3 * time.Second)
			continue
		}
		if err != nil && !errors.Is(err, errReloadSuperseded) {
			c.takeover.ReloadState = "重连失败"
			c.takeover.ReloadHint = err.Error()
			if !job.managed && !job.signaled {
				c.takeover.ReloadHint += "，旧后台仍可使用网关"
			}
			c.takeover.RetryReload = true
		} else {
			c.clearReloadLocked()
		}
		if err == nil && job.stop != "" {
			if stopErr := c.finishStopLocked(job.stop); stopErr != nil {
				c.takeover.ReloadHint = stopErr.Error()
				c.takeover.ReloadState = "关闭失败"
			}
		}
		c.renderLocked()
		c.mu.Unlock()
		return
	}
}
