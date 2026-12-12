//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type gatewaySettings struct {
	CompressionMode  string         `json:"compression_mode"`
	CompressionModel string         `json:"compression_model,omitempty"`
	RoundRobin       bool           `json:"round_robin,omitempty"`
	DisplayOrder     []string       `json:"display_order,omitempty"`
	Weighted         bool           `json:"weighted,omitempty"`
	Weights          map[string]int `json:"weights,omitempty"`
	Model            string         `json:"privacy_model,omitempty"`
	Automatic        bool           `json:"automatic_mask"`
	Enabled          bool           `json:"enabled"`
	Accounts         []string       `json:"accounts"`
}

type gatewayService struct {
	daily      dailyRoutes
	routes     []routeEntry
	installing bool
	settings   gatewaySettings
	server     *http.Server
	problem    error
	loadErr    error
}

func (c *menuController) gatewayFile(name string) string {
	return filepath.Join(c.store.root, name)
}

func createGatewayFile(path string, content []byte) error {
	// 通过同目录硬链接一次发布完整文件，避免覆盖用户文件或并发读取半份密钥。
	f, err := createPrivateTemp(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(content)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Link(f.Name(), path)
}

func (c *menuController) ensureGatewayFiles() (string, error) {
	path := c.gatewayFile("gateway.key")
	key, err := readRegular(path)
	if errors.Is(err, os.ErrNotExist) && !c.gateway.settings.Enabled {
		buf := make([]byte, 32)
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		// 首次安装先建立词表，已有配置缺失词表时拒绝转发。
		if err := createGatewayFile(c.gatewayFile("gateway-words.txt"), nil); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
		if err := createGatewayFile(path, []byte(hex.EncodeToString(buf)+"\n")); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
		key, err = readRegular(path)
	}
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(key))
	if data, e := hex.DecodeString(token); e != nil || len(data) != 32 {
		return "", errors.New("网关密钥文件无效")
	}
	return token, nil
}

func (s gatewaySettings) compressionMode() string {
	if s.CompressionMode == "" {
		return "smart"
	}
	return s.CompressionMode
}

func (s gatewaySettings) checkCompression() error {
	switch s.CompressionMode {
	case "smart", "native", "local":
	default:
		return errors.New("未知的上下文压缩模式")
	}
	if name := s.CompressionModel; name != "" && (name == "follow" || routeModel(name) == "" || strings.ContainsAny(name[:1], "-_./:")) {
		return errors.New("压缩模型标识须以字母或数字开头，限 96 个字符，仅支持英文字母、数字和 - _ . / :")
	}
	return nil
}

func (c *menuController) loadGateway() {
	raw, err := readRegular(c.gatewayFile("gateway.json"))
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var settings *struct {
		gatewaySettings
		LocalRecovery   bool `json:"local_recovery"`
		PortableSummary bool `json:"portable_summary"`
	}
	if err == nil {
		err = json.Unmarshal(raw, &settings)
	}
	if err == nil && settings == nil {
		err = errors.New("配置为空")
	}
	if err == nil {
		// 旧版本只开启本地恢复时，保留不调用模型生成摘要的选择。
		if settings.CompressionMode == "" && settings.LocalRecovery && !settings.PortableSummary {
			settings.CompressionMode = "local"
		} else {
			settings.CompressionMode = settings.compressionMode()
		}
		err = settings.checkCompression()
	}
	if err != nil {
		c.gateway.loadErr = fmt.Errorf("无法读取 gateway.json，请修复后重启 Tide：%w", err)
		c.gateway.problem = c.gateway.loadErr
		return
	}
	c.gateway.settings = settings.gatewaySettings
	if c.gateway.settings.Enabled {
		err = c.listenGateway()
	}
	c.gateway.problem = err
}

func (c *menuController) listenGateway() error {
	key, err := c.ensureGatewayFiles()
	if err != nil {
		return err
	}
	if _, err := readGatewayWords(c.gatewayFile("gateway-words.txt")); err != nil {
		return err
	}
	l, err := net.Listen("tcp4", gatewayAddress)
	if err != nil {
		return err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 2 * time.Minute
	g := &modelGateway{publish: c.publishRoute, key: key, host: gatewayAddress, upstream: "https://chatgpt.com/backend-api/codex/responses",
		modelSlot: make(chan struct{}, 1), modelConfig: func() (string, string) {
			c.mu.Lock()
			defer c.mu.Unlock()
			return c.gateway.settings.Model, c.store.root
		}, automatic: func() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.gateway.settings.Automatic }, wordFile: c.gatewayFile("gateway-words.txt"), accounts: c.gatewayAccounts, slots: make(chan struct{}, 8),
		client:   &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		sessions: make(map[string]gatewayRoute), cooldown: make(map[string]time.Time), load: make(map[string]int)}
	g.compression = func() (string, string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.gateway.settings.compressionMode(), c.gateway.settings.CompressionModel
	}
	if err := g.loadCheckpoints(c.gatewayFile("gateway-checkpoints.json")); err != nil {
		l.Close()
		return err
	}
	if err := g.loadSessions(c.gatewayFile("gateway-sessions.json")); err != nil {
		l.Close()
		return err
	}
	server := &http.Server{Handler: g, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: time.Minute, IdleTimeout: time.Minute, MaxHeaderBytes: 32 << 10}
	g.portQueue = c.portQueue
	g.nativeAuthFile = c.store.canonical
	g.nativeEnabled = func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.acceptsNativeLocked() && c.takeover.Problem == "" && c.gateway.server == server
	}
	g.nativeFailed = func(code int) { c.recordNativeFailure(server, code) }
	g.verified = func() { c.markVerified(server) }
	c.gateway.server = server
	ctx, cancel := context.WithCancel(context.Background())
	go g.maintainHistory(ctx)
	go func() {
		defer cancel()
		err := server.Serve(l)
		transport.CloseIdleConnections()
		if !errors.Is(err, http.ErrServerClosed) {
			c.mu.Lock()
			if c.gateway.server == server {
				c.gateway.problem = err
				c.gateway.server = nil
				c.renderLocked()
			}
			c.mu.Unlock()
		}
	}()
	return nil
}

func (c *menuController) gatewayAccounts() []routeAccount {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gatewayAccountsLocked()
}

func (c *menuController) gatewayAccountsLocked() []routeAccount {
	var out []routeAccount
	for _, p := range c.profiles {
		if p.ID == "" || p.Err != nil || !slices.Contains(c.gateway.settings.Accounts, p.ID) {
			continue
		}
		q := c.results[p.Name]
		if errors.Is(q.Err, errLoginExpired) || q.Usage == nil || q.Cached {
			continue
		}
		limit := mapAt(q.Usage, "rate_limit")
		if limit["allowed"] == false || limit["limit_reached"] == true {
			continue
		}
		left := float64(-1)
		for _, win := range q.Windows {
			if strings.HasPrefix(win.Key, "main:") && win.Used != nil {
				pct := max(0, 100-*win.Used)
				if left == -1 || pct < left {
					left = pct
				}
			}
		}
		if left > 0 {
			a := routeAccount{profile: p, remaining: left, roundRobin: c.gateway.settings.RoundRobin}
			if c.gateway.settings.Weighted {
				a.weight = c.gateway.settings.weight(p.ID)
			}
			out = append(out, a)
		}
	}
	return out
}

func (c *menuController) gatewayMenu() menuEntry {
	var accounts []menuEntry
	for _, p := range c.profiles {
		if p.ID != "" {
			accounts = append(accounts, menuEntry{Title: p.Label, Action: "gateway-account:" + p.Name, Checked: slices.Contains(c.gateway.settings.Accounts, p.ID)})
		}
	}
	if len(accounts) == 0 {
		accounts = append(accounts, line("请先添加账号"))
	}
	items := []menuEntry{{Title: "启用本地网关", Action: "gateway-toggle", Checked: c.gateway.server != nil}, {Title: "参与分配的账号", Children: accounts},
		{Title: "自动识别密钥和邮箱", Action: "gateway-mask", Checked: c.gateway.settings.Automatic}, {Title: "AstrLink Guard", Action: "privacy-astrlink", Checked: c.gateway.settings.Model == "astrlink"}, {Title: "OpenAI Privacy Filter", Action: "privacy-privacy-filter", Checked: c.gateway.settings.Model == "privacy-filter"}, divider(), action("安装 CLI 配置方案…", "gateway-profile")}
	if c.gateway.installing {
		items = append(items, line("正在准备隐私模型…"))
	}
	state := "未开启"
	if c.gateway.server != nil {
		state = "运行中"
	}
	if c.gateway.problem != nil {
		state = "异常"
		items = append(items, line("网关异常："+c.gateway.problem.Error()))
	}
	return menuEntry{Title: "本地网关 · " + state, Symbol: "point.3.connected.trianglepath.dotted", Children: items}
}

func (s gatewaySettings) weight(id string) int {
	return min(10, max(1, s.Weights[id]))
}

func (c *menuController) gatewayAction(op string, p profile, argument string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gatewayActionLocked(op, p, argument)
}

func (c *menuController) gatewayActionLocked(op string, p profile, argument string) error {
	if c.takeover.Busy && (op == "gateway-account" || op == "gateway-toggle") {
		return errors.New("正在更新 Codex 配置")
	}
	if c.gateway.loadErr != nil {
		return c.gateway.loadErr
	}
	switch op {
	case "gateway-profile":
		if _, err := c.ensureGatewayFiles(); err != nil {
			return err
		}
		dir := os.Getenv("CODEX_HOME")
		if dir == "" {
			dir = filepath.Dir(c.store.canonical)
		}
		content := gatewayProfile(c.gatewayFile("gateway.key"))
		path := filepath.Join(dir, "tide.config.toml")
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		if err := createGatewayFile(path, content); err != nil {
			if !errors.Is(err, os.ErrExist) {
				return err
			}
			raw, e := readRegular(path)
			if e != nil || !bytes.Equal(raw, content) {
				return errors.New("tide.config.toml 已存在且内容不同，请先检查该文件")
			}
		}
		displayMessage("Tide 配置方案已就绪", "启用网关后，运行 codex --profile tide 开始新会话。")
		go c.inspectSettings()
		return nil
	}
	next := c.gateway.settings
	next.CompressionMode = next.compressionMode()
	next.Accounts = slices.Clone(next.Accounts)
	switch op {
	case "reorder":
		var order []string
		if err := json.Unmarshal([]byte(argument), &order); err != nil || len(order) != len(c.profiles) {
			return errors.New("账号列表已变化，请重新排序")
		}
		seen := map[string]bool{}
		for _, name := range order {
			if seen[name] || !containsProfile(c.profiles, name) {
				return errors.New("账号列表已变化，请重新排序")
			}
			seen[name] = true
		}
		next.DisplayOrder = order
	case "automatic", "weighted", "round-robin":
		next.Weighted = op == "weighted"
		next.RoundRobin = op == "round-robin"
	case "weight-up", "weight-down":
		if p.ID == "" || !slices.Contains(next.Accounts, p.ID) {
			return errors.New("请先将账号加入路由")
		}
		next.Weights = maps.Clone(next.Weights)
		if next.Weights == nil {
			next.Weights = map[string]int{}
		}
		delta := 1
		if op == "weight-down" {
			delta = -1
		}
		next.Weights[p.ID] = min(10, max(1, next.weight(p.ID)+delta))
	case "gateway-toggle":
		next.Enabled = c.gateway.server == nil
		if !next.Enabled && len(c.gateway.server.Handler.(*modelGateway).slots) > 0 {
			return errors.New("仍有请求正在转发，网关保持开启")
		}
		if next.Enabled {
			if err := c.listenGateway(); err != nil {
				return err
			}
		}
	case "privacy-astrlink", "privacy-privacy-filter":
		if c.gateway.installing {
			return errors.New("模型正在准备中")
		}
		name := strings.TrimPrefix(op, "privacy-")
		if next.Model == name {
			return nil
		}
		next.Model = name
	case "privacy-off":
		next.Model = ""
	case "gateway-compression":
		next.CompressionMode = argument
		if err := next.checkCompression(); err != nil {
			return err
		}
	case "gateway-compression-model":
		if argument == "" {
			return errors.New("请填写压缩模型标识或选择跟随当前模型")
		}
		if argument == "follow" {
			argument = ""
		}
		next.CompressionModel = argument
		if err := next.checkCompression(); err != nil {
			return err
		}
	case "gateway-mask":
		next.Automatic = !next.Automatic
	case "gateway-account":
		if p.ID == "" {
			return errors.New("账号身份不可用")
		}
		if i := slices.Index(next.Accounts, p.ID); i >= 0 {
			if (c.takeover.Managed || c.hasTakeoverFile()) && len(next.Accounts) == 1 {
				return errors.New("请先关闭接管，或加入另一个账号")
			}
			next.Accounts = slices.Delete(next.Accounts, i, i+1)
		} else {
			next.Accounts = append(next.Accounts, p.ID)
		}
	default:
		return errors.New("未知网关操作")
	}
	data, err := json.Marshal(next)
	if err == nil {
		err = writePrivate(c.gatewayFile("gateway.json"), data)
	}
	if err != nil {
		if op == "gateway-toggle" && next.Enabled {
			c.gateway.server.Close()
			c.gateway.server = nil
		}
		return err
	}
	c.gateway.settings = next
	if strings.HasPrefix(op, "privacy-") && next.Model != "" {
		name := next.Model
		c.gateway.installing = true
		go func() {
			err := installPrivacyModel(name, c.gatewayFile(filepath.Join("privacy", name)))
			c.mu.Lock()
			c.gateway.installing = false
			go c.inspectSettings()
			c.renderLocked()
			c.mu.Unlock()
			if err != nil {
				displayMessage("隐私模型准备失败", err.Error())
			}
		}()
	}
	if !next.Enabled && c.gateway.server != nil {
		c.gateway.server.Close()
		c.gateway.server = nil
	}
	if op == "gateway-toggle" {
		c.gateway.problem = nil
	}
	c.renderLocked()
	return nil
}
