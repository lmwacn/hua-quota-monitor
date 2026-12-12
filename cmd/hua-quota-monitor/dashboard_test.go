//go:build (darwin && cgo) || windows

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSharedDashboard(t *testing.T) {
	root := filepath.Join(t.TempDir(), "额度记录")
	auth := filepath.Join(root, "auth.json")
	if err := writePrivate(filepath.Join(root, "accounts", "one", "auth.json"), []byte(`{"tokens":{"access_token":"test-secret","account_id":"first"}}`)); err != nil {
		t.Fatal(err)
	}
	db := quotaDatabase(filepath.Join(root, "usage-history.sqlite3"))
	if err := db.initialize(); err != nil {
		t.Fatal(err)
	}
	used := 42.25
	window := quotaWindow{Key: "main:18000", Label: "5 小时", Seconds: 18000, Used: &used}
	for _, sample := range []struct {
		key    string
		ago    time.Duration
		window quotaWindow
	}{
		{"first", 25 * time.Hour, window}, {"other", time.Minute, window},
		{"first", time.Minute, quotaWindow{Key: "main:604800", Label: "周额度", Used: &used}},
		{"first", time.Minute, window}, {"first", time.Second, window},
	} {
		result := quotaResult{Observed: time.Now().Add(-sample.ago), Windows: []quotaWindow{sample.window}, Usage: object{"rate_limit": object{"primary_window": object{"limit_window_seconds": 18000, "used_percent": used}}}}
		if err := db.record(sample.key, result); err != nil {
			t.Fatal(err)
		}
	}
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer test-secret" {
			t.Error("未使用目标账号")
		}
		if strings.HasSuffix(r.URL.Path, "/usage") {
			fmt.Fprint(w, `{"access_token":"test-secret","rate_limit":{"primary_window":{"limit_window_seconds":18000,"used_percent":50}}}`)
		} else {
			fmt.Fprint(w, `{"credits":[{"title":"重置卡","secret":"test-secret"}]}`)
		}
	}))
	defer upstream.Close()
	services := menuServices{auth: auth, store: root, base: upstream.URL}
	url, err := services.dashboard()
	if err != nil {
		t.Fatal(err)
	}
	defer services.dash.server.Close()
	if next, e := services.dashboard(); e != nil || next != url {
		t.Fatal("趋势服务未复用")
	}
	get := func(path, host string, status int) string {
		t.Helper()
		r, err := http.NewRequest("GET", url+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if host != "" {
			r.Host = host
		}
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status || strings.Contains(string(data), "test-secret") {
			t.Fatalf("请求 %s 状态 %d 或包含凭据", path, resp.StatusCode)
		}
		return string(data)
	}
	if !strings.Contains(get("", "", 200), "<script nonce=") {
		t.Fatal("趋势页未载入")
	}
	get("api/accounts", "external.example", 404)
	get("../api/accounts", "", 404)
	get("api/codex?account=other", "", 404)
	if !strings.Contains(get("api/accounts", "", 200), `"default_account":"one"`) {
		t.Fatal("缺少主账号")
	}
	var payload struct{ History []object }
	if err := json.Unmarshal([]byte(get("api/codex?account=one&cached=1", "", 200)), &payload); err != nil || len(payload.History) != 2 || payload.History[0]["used_percent"] != used || payload.History[0]["label"] != "5 小时" || calls.Load() != 0 {
		t.Fatal("缓存趋势未正确隔离或发生联网", err, payload)
	}
	if !strings.Contains(get("api/codex?account=one", "", 200), "重置卡") || calls.Load() != 2 {
		t.Fatal("缺少实时重置卡")
	}
	if err := db.readOnly(func(q quotaConnection) error { return q.exec("DELETE FROM usage_history") }); err == nil {
		t.Fatal("只读连接允许写入")
	}
}
