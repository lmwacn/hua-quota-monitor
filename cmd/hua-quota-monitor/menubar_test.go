//go:build (darwin && cgo) || windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func testAuth(id, token string) []byte {
	data, _ := json.Marshal(object{"auth_mode": "chatgpt", "tokens": object{
		"account_id": id, "access_token": token,
	}})
	return data
}

func newTestStore(t *testing.T) accountStore {
	t.Helper()
	root := t.TempDir()
	return accountStore{root: filepath.Join(root, "monitor"), canonical: filepath.Join(root, ".codex", "auth.json")}
}

func TestExistingAccountStorePreservesCurrentAndCanonical(t *testing.T) {
	store := newTestStore(t)
	first, second := testAuth("one", "first"), testAuth("two", "second")
	for alias, auth := range map[string][]byte{"first": first, "second": second} {
		path := filepath.Join(store.root, "accounts", alias, "auth.json")
		if err := writePrivate(path, auth); err != nil {
			t.Fatal(err)
		}
	}
	statePath := filepath.Join(store.root, "state.json")
	if err := writePrivate(statePath, []byte(`{"version":1,"current":"second"}`)); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(store.canonical, testAuth("one", "refresh-token")); err != nil {
		t.Fatal(err)
	}
	profiles, err := store.profiles(true)
	if err != nil || len(profiles) != 2 || !profiles[0].Active || !profiles[1].Selected {
		t.Fatalf("旧版账号状态未保留：%+v，%v", profiles, err)
	}
	if err := store.change("first", "rename", "个人账号", nil); err != nil {
		t.Fatal(err)
	}
	if err := store.change("second", "reauthorize", "", first); err == nil {
		t.Fatal("错误身份覆盖了已保存账号")
	}
	if err := store.change("second", "activate", "", nil); err != nil {
		t.Fatal(err)
	}
	data, err := readRegular(store.canonical)
	if err != nil || string(data) != string(second) {
		t.Fatal("没有切换到目标登录凭据")
	}
	previous, err := readRegular(profiles[0].Path)
	if err != nil || string(previous) != string(testAuth("one", "refresh-token")) {
		t.Fatal("未保存原账号最新凭据")
	}
	state, err := readRegular(statePath)
	if err != nil || !strings.Contains(string(state), `"version": 2`) ||
		!strings.Contains(string(state), "个人账号") || strings.Contains(string(state), "refresh-token") {
		t.Fatal("新状态未沿用旧版格式或包含凭据")
	}
	if err := store.change("second", "delete", "", nil); err != nil {
		t.Fatal(err)
	}
	data, err = readRegular(store.canonical)
	if err != nil || string(data) != string(second) {
		t.Fatal("删除监控账号改变了当前登录")
	}
}

func TestStoreRejectsSymlinkedProfiles(t *testing.T) {
	store := newTestStore(t)
	directory := filepath.Join(store.root, "accounts")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	if err := os.Symlink(external, filepath.Join(directory, "redirect")); err != nil {
		if runtime.GOOS == "windows" && (errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.Errno(1314))) {
			t.Skip("当前 Windows 环境无符号链接权限")
		}
		t.Fatal(err)
	}
	if err := store.add("redirect", "测试", testAuth("one", "token")); err == nil {
		t.Fatal("向符号链接指向的目录写入了凭据")
	}
	if _, err := os.Stat(filepath.Join(external, "auth.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("存储目录以外被写入")
	}
}

func TestQuotaRequestsAndHistoryCache(t *testing.T) {
	store := newTestStore(t)
	if err := store.add("one", "测试", testAuth("first-id", "token")); err != nil {
		t.Fatal(err)
	}
	profiles, err := store.profiles(false)
	if err != nil || len(profiles) != 1 {
		t.Fatalf("测试账号加载失败：%v", err)
	}
	cache := quotaDatabase(filepath.Join(store.root, "usage-history.sqlite3"))
	if err := cache.initialize(); err != nil {
		t.Fatal(err)
	}
	var failing atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer token" ||
			request.Header.Get("ChatGPT-Account-Id") != "first-id" {
			t.Error("请求没有使用指定账号")
		}
		switch request.URL.Path {
		case "/backend-api/wham/usage":
			if failing.Load() {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, `{"rate_limit":{"primary_window":{"limit_window_seconds":604800,"used_percent":100},
"secondary_window":{"limit_window_seconds":"18000","used_percent":0}},"credits":{"balance":"25.00"}}`)
		case "/backend-api/wham/rate-limit-reset-credits":
			fmt.Fprint(w, `{"credits":[{"expires_at":"2026-12-12T15:00:00Z"}]}`)
		default:
			t.Errorf("发送了未预期的请求：%s", request.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := quotaClient{base: server.URL, http: server.Client(), cache: cache}
	item := profiles[0]
	live := client.fetch(context.Background(), item, item.Path)
	if live.Err != nil || live.Cached || len(live.Windows) != 2 || live.Windows[0].Key != "main:18000" ||
		live.Windows[1].Key != "main:604800" || live.Reset == nil || statusText(live, true) != "100% · 25.00 点（$1.00）" {
		t.Fatalf("实时结果错误：%+v", live)
	}
	row := panelAccountFor(item, live, item.Name)
	if row.Summary == nil || row.Summary != row.Weekly || row.Summary.Remaining != "0%" || row.FiveHour == nil || row.FiveHour.Remaining != statusText(live, false) {
		t.Fatalf("双周期账号的周额度或顶栏五小时额度不符：%+v", row.Summary)
	}
	failing.Store(true)
	cached := client.fetch(context.Background(), item, item.Path)
	if cached.Err == nil || !cached.Cached || statusText(cached, false) != "100%*" {
		t.Fatalf("失败时未恢复缓存：%+v", cached)
	}
	stale, _, err := cache.recent(item.ID, live.Observed.Add(11*time.Minute))
	if stale != nil || err != nil {
		t.Fatalf("过期缓存仍然可见：%v %v", stale, err)
	}
	var found bool
	err = cache.connect(func(q quotaConnection) error {
		return q.statement("SELECT window_key FROM usage_history WHERE account_key=? AND window_key=?",
			[]any{"first-id", "main:18000"}, func(_ sqliteStatement) { found = true })
	})
	if err != nil || !found {
		t.Fatalf("数据未按项目既有键写入历史：%v", err)
	}
}

func TestBootstrapRespectsDeletedLastAccount(t *testing.T) {
	store := newTestStore(t)
	if err := os.MkdirAll(filepath.Dir(store.canonical), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.canonical, testAuth("test-id", "test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := store.bootstrap(); err != nil {
		t.Fatal(err)
	}
	if err := store.change("current", "delete", "", nil); err != nil {
		t.Fatal(err)
	}
	if err := store.bootstrap(); err != nil {
		t.Fatal(err)
	}
	profiles, err := store.profiles(false)
	if err != nil || len(profiles) != 0 {
		t.Fatalf("profiles = %v, err = %v", profiles, err)
	}
}
