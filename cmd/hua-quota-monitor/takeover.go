//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

type connectionState struct {
	ReloadState string `json:"reload_state,omitempty"`
	ReloadHint  string `json:"reload_hint,omitempty"`
	RetryReload bool   `json:"retry_reload,omitempty"`
	Failure     string `json:"failure,omitempty"`
	Managed     bool   `json:"managed"`
	Verified    bool   `json:"verified"`
	Busy        bool   `json:"busy"`
	Problem     string `json:"problem,omitempty"`
}

func (c *menuController) hasTakeoverFile() bool {
	_, err := os.Lstat(c.gatewayFile(takeoverFile))
	return !errors.Is(err, os.ErrNotExist)
}

func (c *menuController) verificationLocked(verified bool) error {
	takeoverLock.Lock()
	defer takeoverLock.Unlock()
	path := c.gatewayFile(takeoverFile)
	data, err := readRegular(path)
	if err != nil {
		return err
	}
	var prior takeoverSnapshot
	if json.Unmarshal(data, &prior) != nil || !prior.Native || !sameConfigPath(prior.Key, c.gatewayFile("gateway.key")) {
		return errors.New("接管记录不匹配")
	}
	if prior.Verified == verified {
		return nil
	}
	prior.Verified = verified
	data, err = json.Marshal(prior)
	if err != nil {
		return err
	}
	return writePrivate(path, data)
}

func (c *menuController) recordNativeFailure(server *http.Server, code int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := &c.takeover
	if c.gateway.server != server || !s.Managed {
		return
	}
	s.Failure = fmt.Sprintf("最近请求失败（HTTP %d），请查看路由记录", code)
	if code == 200 || code == 0 {
		s.Failure = "最近一次响应未完整结束，请重试"
	}
	if code == 403 {
		s.Failure = "登录状态不匹配，请检查 Codex 当前账号"
	}
	if s.Verified {
		if err := c.verificationLocked(false); err != nil {
			s.Failure += " · 状态未保存"
		}
		s.Verified = false
	}
	c.renderLocked()
}

func (c *menuController) markVerified(server *http.Server) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := &c.takeover
	if c.gateway.server == server && s.Managed && !s.Verified && s.Problem == "" {
		s.Verified = true
		s.Failure = ""
		if err := c.verificationLocked(true); err != nil {
			s.Failure = "转发成功，但验证记录保存失败"
		}
		c.renderLocked()
	}
}

func (c *menuController) checkNativeLogin() error {
	raw, err := readRegular(c.store.canonical)
	if err != nil {
		return errors.New("请先在 Codex 登录 ChatGPT，再启用接管")
	}
	auth, err := decodeCredentials(raw)
	if err != nil || auth.ID == "" {
		return errors.New("接管需要已登录的 ChatGPT 账号")
	}
	return nil
}

func (c *menuController) takeoverReadyLocked() error {
	if c.gateway.server == nil {
		return errors.New("请先开启本地网关")
	}
	g := c.gateway.server.Handler.(*modelGateway)
	if g.availableCount(c.gatewayAccountsLocked()) == 0 {
		return errors.New("请在「账号」中勾选有可用额度的账号")
	}
	if m := c.gateway.settings.Model; m != "" && (c.gateway.installing || modelFiles(c.store.root, m) != "文件齐全") {
		return errors.New("请先在设置中完成隐私模型准备")
	}
	key, err := c.ensureGatewayFiles()
	if err != nil || key != g.key {
		return errors.New("网关密钥已变化，请重新启动网关")
	}
	_, err = readGatewayWords(g.wordFile)
	return err
}

func (c *menuController) changeConnection(op string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.takeover.Busy {
		if op == "inspect" {
			return nil
		}
		return errors.New("正在更新 Codex 配置，请稍后再试")
	}
	if op == "takeover-retry" {
		if c.reload != nil && c.takeover.RetryReload {
			c.reload.changed = time.Now()
			c.startReloadLocked(c.reload)
			c.renderLocked()
		}
		return nil
	}
	if op == "inspect" && c.reload != nil && !c.takeover.RetryReload {
		return nil
	}
	if op == "gateway-toggle" && c.gateway.server == nil {
		return c.gatewayActionLocked(op, profile{}, "")
	}
	stopping := op == "gateway-toggle" || op == "quit"
	if stopping && c.reload != nil && !c.takeover.Managed {
		if c.takeover.RetryReload {
			if !c.reload.signaled {
				return errors.New("请先在路由页重试恢复直连，确认桌面任务已结束")
			}
			c.clearReloadLocked()
		} else {
			c.reload.stop = op
			return nil
		}
	}
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		home = filepath.Dir(c.store.canonical)
	}
	if op == "resume" && c.gateway.server == nil {
		op = "inspect"
	}
	restore := c.takeover.Managed || c.hasTakeoverFile()
	if !restore && (op == "inspect" || op == "resume" || stopping) {
		// 进程重启后，不能把恢复记录丢失误判成从未接管。
		raw, err := os.ReadFile(filepath.Join(home, "config.toml"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		restore = bytes.Contains(raw, []byte("X-Tide-Source")) || bytes.Contains(raw, []byte(nativeEndpoint))
	}
	if op == "enable" {
		if err := c.checkNativeLogin(); err != nil {
			return err
		}
		if err := c.takeoverReadyLocked(); err != nil {
			return err
		}
	}
	if !restore && op == "inspect" && c.takeover.Problem != "" {
		c.takeover.Problem = ""
		c.renderLocked()
	}
	if restore || op == "enable" {
		action := op
		if op == "resume" && c.checkNativeLogin() != nil {
			action = "inspect"
		}
		if stopping {
			action = "restore"
		}
		if op != "inspect" {
			c.clearReloadLocked()
		}
		c.takeover.Busy = true
		c.renderLocked()
		c.mu.Unlock()
		if action == "restore" {
			c.portQueue.run(3*time.Second, true)
		}
		binary, err := desktopCLI()
		var managed bool
		if err == nil {
			managed, err = takeoverConfig(binary, home, c.gatewayFile("gateway.key"), action)
		}
		c.mu.Lock()
		c.takeover.Busy = false
		c.takeover.Problem = ""
		if err != nil {
			if managed {
				c.takeover.Managed = true
			}
			c.takeover.Verified = false
			c.takeover.Problem = err.Error()
			c.renderLocked()
			return err
		}
		c.takeover.Managed = managed
		if !managed {
			c.takeover.Verified = false
			c.takeover.Failure = ""
		} else {
			var prior takeoverSnapshot
			raw, e := readRegular(c.gatewayFile(takeoverFile))
			if e != nil || json.Unmarshal(raw, &prior) != nil {
				c.takeover.Problem = "接管记录读取失败"
			} else {
				c.takeover.Verified = prior.Verified
			}
		}
		if c.takeover.Problem == "" && (action == "enable" || action == "restore" && !managed || action == "resume" && managed && !c.takeover.Verified) {
			c.scheduleReloadLocked(home, op)
		}
		c.renderLocked()
		if stopping && c.reload != nil {
			return nil
		}
		if stopping && managed {
			return errors.New("请先恢复 Codex 原配置")
		}
	}
	if stopping {
		return c.finishStopLocked(op)
	}
	return nil
}

// 只在最终关闭时阻止新请求，等待旧后台空闲期间仍需转发同一任务的后续请求。
func (c *menuController) finishStopLocked(op string) (result error) {
	if c.gateway.server != nil {
		g := c.gateway.server.Handler.(*modelGateway)
		g.stopping.Store(true)
		defer func() {
			if result != nil {
				g.stopping.Store(false)
			}
		}()
		if len(g.slots) > 0 {
			return errors.New("仍有请求正在转发，请在请求结束后再关闭")
		}
	}
	if op == "gateway-toggle" {
		return c.gatewayActionLocked(op, profile{}, "")
	}
	if op == "quit" {
		c.quitLocked()
	}
	return nil
}
