//go:build (darwin && cgo) || windows

package main

import (
	"os"
	"strings"
	"testing"
)

func TestCompressionModeMigration(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"", "smart"},
		{`{}`, "smart"},
		{`{"portable_summary":true}`, "smart"},
		{`{"local_recovery":true}`, "local"},
		{`{"portable_summary":true,"local_recovery":true}`, "smart"},
		{`{"compression_mode":"native","local_recovery":true}`, "native"},
	} {
		raw := tc.raw
		c := menuController{store: accountStore{root: t.TempDir()}}
		path := c.gatewayFile("gateway.json")
		if raw != "" {
			if err := writePrivate(path, []byte(raw)); err != nil {
				t.Fatal(err)
			}
		}
		c.loadGateway()
		p := c.panelModelLocked("", nil, nil)
		if c.gateway.problem != nil || p.CompressionMode != tc.want || p.CompressionModel != "" {
			t.Fatalf("错误的初始压缩模式 %q %q，%v", p.CompressionMode, p.CompressionModel, c.gateway.problem)
		}
		if err := c.gatewayAction("weighted", profile{}, ""); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), `"compression_mode":"`+tc.want+`"`) || strings.Contains(string(data), "portable_summary") || strings.Contains(string(data), "local_recovery") {
			t.Fatalf("配置迁移失败 %s %v", data, err)
		}
	}
}

func TestCompressionMenuActions(t *testing.T) {
	c := menuController{store: accountStore{root: t.TempDir()}}
	old := controller
	controller = &c
	defer func() { controller = old }()
	check := func(mode, model string) {
		t.Helper()
		restored := menuController{store: c.store}
		restored.loadGateway()
		p := restored.panelModelLocked("", nil, nil)
		if restored.gateway.problem != nil || p.CompressionMode != mode || p.CompressionModel != model {
			t.Fatalf("恢复设置有误 %q %q，%v", p.CompressionMode, p.CompressionModel, restored.gateway.problem)
		}
	}
	const model = "gpt-6-luna"
	handleMenuAction("gateway-compression-model:" + model)
	for _, mode := range []string{"local", "native", "smart"} {
		handleMenuAction("gateway-compression:" + mode)
		check(mode, model)
	}
	for _, invalid := range []string{"", "../bad", "gpt 6", "gpt\n6", strings.Repeat("a", 97)} {
		if err := c.gatewayAction("gateway-compression-model", profile{}, invalid); err == nil {
			t.Errorf("接受非法模型名 %q", invalid)
		}
	}
	if err := c.gatewayAction("gateway-compression", profile{}, "unknown"); err == nil {
		t.Error("接受非法压缩模式")
	}
	check("smart", model)
	handleMenuAction("gateway-compression-model:follow")
	check("smart", "")
}

func TestCompressionRejectsMalformedConfig(t *testing.T) {
	for _, raw := range []string{`{"compression_mode":"unknown"}`, `{"compression_model":"bad model"}`} {
		c := menuController{store: accountStore{root: t.TempDir()}}
		if err := writePrivate(c.gatewayFile("gateway.json"), []byte(raw)); err != nil {
			t.Fatal(err)
		}
		c.loadGateway()
		if c.gateway.loadErr == nil || c.gatewayAction("gateway-compression", profile{}, "smart") == nil {
			t.Fatal("未阻止覆盖异常配置")
		}
	}
}
