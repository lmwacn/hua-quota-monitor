//go:build darwin && cgo

package main

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
)

type connectionState struct {
	Managed  bool   `json:"managed"`
	Verified bool   `json:"verified"`
	Busy     bool   `json:"busy"`
	Problem  string `json:"problem,omitempty"`
}

func (c *menuController) hasTakeoverFile() bool {
	_, err := os.Lstat(c.gatewayFile(takeoverFile))
	return !errors.Is(err, os.ErrNotExist)
}

func (c *menuController) markVerified(server *http.Server) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := &c.takeover
	if c.gateway.server == server && s.Managed && !s.Verified && s.Problem == "" {
		s.Verified = true
		c.renderLocked()
	}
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

func (c *menuController) changeConnection(op string) (result error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.takeover.Busy {
		if op == "inspect" {
			return nil
		}
		return errors.New("正在更新 Codex 配置，请稍后再试")
	}
	if op == "gateway-toggle" && c.gateway.server == nil {
		return c.gatewayActionLocked(op, profile{}, "")
	}
	stopping := op == "gateway-toggle" || op == "quit"
	if stopping && c.gateway.server != nil {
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
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		home = filepath.Dir(c.store.canonical)
	}
	restore := c.takeover.Managed || c.hasTakeoverFile()
	if !restore && (op == "inspect" || stopping) {
		// 进程重启后，不能把恢复记录丢失误判成从未接管。
		raw, err := os.ReadFile(filepath.Join(home, "config.toml"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		restore = bytes.Contains(raw, []byte("X-Tide-Source"))
	}
	if op == "enable" {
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
		if stopping {
			action = "restore"
		}
		binary, err := desktopCLI()
		if err != nil {
			return err
		}
		c.takeover.Busy = true
		c.renderLocked()
		c.mu.Unlock()
		managed, err := takeoverConfig(binary, home, c.gatewayFile("gateway.key"), action)
		c.mu.Lock()
		c.takeover.Busy = false
		c.takeover.Problem = ""
		if err != nil {
			c.takeover.Verified = false
			c.takeover.Problem = err.Error()
			c.renderLocked()
			return err
		}
		c.takeover.Managed = managed
		if !managed || action != "inspect" {
			c.takeover.Verified = false
		}
		c.renderLocked()
		if stopping && managed {
			return errors.New("请先恢复 Codex 原配置")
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
