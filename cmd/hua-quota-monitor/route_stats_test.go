//go:build (darwin && cgo) || windows

package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRoundRobinIgnoresQuotaChangesAndKeepsSession(t *testing.T) {
	g := testGateway(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, r.Header.Get("ChatGPT-Account-Id")) })
	available := g.accounts()
	for i := range available {
		available[i].roundRobin = true
	}
	g.accounts = func() []routeAccount { return append([]routeAccount(nil), available...) }
	var record routeEntry
	g.publish = func(entry routeEntry) { record = entry }
	for i, session := range []string{"first", "first", "second", "third", "fourth"} {
		available[0].remaining = 100 - available[0].remaining
		got := callGateway(g, `{"input":"项目"}`, func(r *http.Request) { r.Header.Set("Session_id", session) })
		want := []string{"alpha", "alpha", "beta", "alpha", "beta"}[i]
		strategy := "轮询"
		if i == 1 {
			strategy = "沿用原会话"
		}
		if got.Body.String() != want || record.Strategy != strategy || record.Privacy != "已替换" || record.Code != 200 || record.Duration == "" {
			t.Fatalf("第 %d 次: %s %+v", i, got.Body.String(), record)
		}
	}
	g.backoff("alpha", time.Minute)
	if g.availableCount(available) != 1 {
		t.Fatal("冷却账号计入可用数量")
	}
	got := callGateway(g, `{"input":"未命中"}`, nil)
	if got.Body.String() != "beta" || record.Privacy != "未命中" {
		t.Fatal(got.Body.String(), record)
	}
}

func TestDailyRoutesRetentionAndRollover(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	var daily dailyRoutes
	daily.record(root, now, routeEntry{Code: 200, elapsed: time.Second, Model: "private-model", Accounts: []string{"private-label"}})
	daily.record(root, now, routeEntry{Code: 200, elapsed: 2 * time.Second, interrupted: true})
	daily.record(root, now, routeEntry{Code: 429, elapsed: 3 * time.Second})
	raw, err := os.ReadFile(filepath.Join(root, "route-daily.json"))
	if err != nil || strings.Contains(string(raw), "private") {
		t.Fatalf("统计包含请求详情或保存失败：%v", err)
	}
	restored := menuController{store: accountStore{root: root}}
	stats := restored.routeStatsLocked()
	if stats.Count != 3 || stats.Success != "33.3%" || stats.Average != "2s" || stats.Warning != "" {
		t.Fatal(stats)
	}
	daily.load(root, now.AddDate(0, 0, 1))
	if daily.Count != 0 || daily.Total != 0 || daily.Success != 0 {
		t.Fatal(daily)
	}
}

func TestPanelRoutingModeAndAccountSelection(t *testing.T) {
	root := t.TempDir()
	item := profile{Name: "one", ID: "id", Label: "A"}
	used := 20.0
	c := menuController{store: accountStore{root: root}, profiles: []profile{item},
		results: map[string]quotaResult{"one": {Usage: object{}, Windows: []quotaWindow{{Key: "main:604800", Used: &used}}}}}
	if len(c.gatewayAccounts()) != 0 {
		t.Fatal("未勾选的账号参与了分配")
	}
	for _, op := range []string{"gateway-account", "weighted", "weight-up", "round-robin", "automatic", "weighted"} {
		if err := c.gatewayAction(op, item, ""); err != nil {
			t.Fatal(err)
		}
		if op == "gateway-account" || op == "weight-up" {
			continue
		}
		restored := menuController{store: c.store, profiles: c.profiles, results: c.results}
		restored.loadGateway()
		accounts := restored.gatewayAccounts()
		panel := restored.panelModelLocked("one", nil, nil)
		if len(accounts) != 1 || panel.Participating != 1 || panel.Weighted != (op == "weighted") || panel.RoundRobin != (op == "round-robin") || accounts[0].roundRobin != panel.RoundRobin || (accounts[0].weight > 0) != panel.Weighted {
			t.Fatalf("恢复策略 %s 后面板与网关不一致: %+v %+v", op, panel, accounts)
		}
	}
	if c.gatewayAccounts()[0].weight != 2 {
		t.Fatal("切换策略丢失已设置的权重")
	}
}

func TestInvalidGatewayConfigIsPreserved(t *testing.T) {
	for _, raw := range []string{"null", `{"enabled":true,"accounts":123}`} {
		c := menuController{store: accountStore{root: t.TempDir()}}
		path := c.gatewayFile("gateway.json")
		if err := writePrivate(path, []byte(raw)); err != nil {
			t.Fatal(err)
		}
		c.loadGateway()
		if c.gateway.settings.Enabled || c.gateway.problem == nil || c.gatewayAction("gateway-toggle", profile{}, "") == nil {
			t.Fatal("配置损坏后仍可开启网关")
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != raw {
			t.Fatal("损坏的配置被覆盖", err)
		}
	}
}
