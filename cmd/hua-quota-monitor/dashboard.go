//go:build (darwin && cgo) || windows

package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lmwacn/codex-tide/web"
)

type dashboardHost struct {
	mu     sync.Mutex
	url    string
	server *http.Server
}

type dashboardHandler struct {
	host, prefix, nonce string
	store               accountStore
	quota               quotaClient
}

func (s *menuServices) dashboard() (string, error) {
	d := &s.dash
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.server != nil {
		return d.url, nil
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return "", err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	h := &dashboardHandler{
		host: listener.Addr().String(), prefix: "/" + hex.EncodeToString(key[:16]) + "/", nonce: hex.EncodeToString(key[16:]),
		store: accountStore{root: s.store, canonical: s.auth},
		quota: quotaClient{base: strings.TrimRight(s.base, "/"), cache: quotaDatabase(filepath.Join(s.store, "usage-history.sqlite3")), http: &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}},
	}
	server := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 16 << 10}
	d.server = server
	d.url = "http://" + h.host + h.prefix
	go func() {
		err := server.Serve(listener)
		d.mu.Lock()
		d.server = nil
		d.url = ""
		d.mu.Unlock()
		if !errors.Is(err, http.ErrServerClosed) {
			displayMessage("额度趋势已停止", err.Error())
		}
	}()
	return d.url, nil
}

func (h *dashboardHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+h.nonce+"'; style-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'")
	path, ok := strings.CutPrefix(r.URL.Path, h.prefix)
	if !ok || r.Host != h.host || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+h.host) {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	switch path {
	case "":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, strings.Replace(web.Dashboard, "<script>", `<script nonce="`+h.nonce+`">`, 1))
		return
	case "api/accounts", "api/codex":
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	send := func(code int, data object) { w.WriteHeader(code); json.NewEncoder(w).Encode(data) }
	profiles, err := h.store.profiles(false)
	if err != nil {
		send(500, object{"error": "无法读取账号列表"})
		return
	}
	selected := selectedProfile(profiles)
	if path == "api/accounts" {
		accounts := make([]object, 0, len(profiles))
		for _, p := range profiles {
			accounts = append(accounts, object{"name": p.Name, "display_name": p.Label, "is_current": p.Name == selected, "is_active": p.Active, "available": p.Err == nil})
		}
		send(200, object{"accounts": accounts, "default_account": selected})
		return
	}
	name := r.URL.Query().Get("account")
	if name == "" {
		name = selected
	}
	for _, p := range profiles {
		if p.Name != name || p.Err != nil {
			continue
		}
		key := p.ID
		if key == "" {
			key = p.Name
		}
		initial := r.URL.Query().Get("cached") == "1"
		var result quotaResult
		if initial {
			result.Usage, result.Observed, err = h.quota.cache.recent(key, time.Now())
			if err != nil {
				send(500, object{"error": "读取额度快照失败"})
				return
			}
			if result.Usage == nil {
				send(404, object{"error": "暂无近期快照"})
				return
			}
			result.Cached = true
			result.Windows = quotaWindows(result.Usage)
		} else {
			result = h.quota.fetch(r.Context(), p, p.Path)
			if result.Usage == nil {
				send(502, object{"error": "读取额度失败，请在 Tide 中检查账号状态"})
				return
			}
		}
		rows, err := h.quota.cache.trend(key, result.Windows, time.Now())
		if err != nil {
			send(500, object{"error": "读取额度历史失败"})
			return
		}
		send(200, dashboardPayload(result, rows, initial))
		return
	}
	send(404, object{"error": "未找到可用账号"})
}

func (path quotaDatabase) trend(key string, windows []quotaWindow, now time.Time) ([]object, error) {
	active := make(map[string]bool, len(windows))
	for _, window := range windows {
		active[window.Key] = true
	}
	rows := []object{}
	err := path.readOnly(func(q quotaConnection) error {
		return q.statement(`SELECT observed_at,window_key,label,used_percent FROM usage_history
WHERE account_key=? AND observed_at>=? ORDER BY observed_at,window_key`, []any{key, epoch(now.Add(-24 * time.Hour))}, func(row sqliteStatement) {
			k := columnText(row, 1)
			if active[k] {
				rows = append(rows, object{"observed_at": columnNumber(row, 0), "window_key": k, "label": columnText(row, 2), "used_percent": columnNumber(row, 3)})
			}
		})
	})
	return rows, err
}

// 仅读取页面展示字段，不将接口原文、凭据或本地路径发送给浏览器。
func dashboardPayload(result quotaResult, rows []object, initial bool) object {
	usage := result.Usage
	public := object{"email": textAt(usage, "email"), "account_id": textAt(usage, "account_id"), "plan_type": textAt(usage, "plan_type")}
	if count := numeric(mapAt(usage, "rate_limit_reset_credits")["available_count"]); count != nil {
		public["rate_limit_reset_credits"] = object{"available_count": *count}
	}
	sections := []object{}
	add := func(key, title string, limits object) {
		windows := []object{}
		for _, w := range limitWindows(key, "", limits) {
			data := object{"used_percent": w.Used, "reset_at": w.Reset, "limit_window_seconds": w.Seconds}
			if w.Reset != nil {
				data["reset_after_seconds"] = *w.Reset - epoch(time.Now())
			}
			windows = append(windows, object{"label": w.Label, "window": data})
		}
		reached, _ := limits["limit_reached"].(bool)
		sections = append(sections, object{"key": key, "title": title, "windows": windows, "limit_reached": reached})
	}
	add("main", "主额度", mapAt(usage, "rate_limit"))
	for i, item := range listAt(usage, "additional_rate_limits") {
		v, ok := item.(object)
		if !ok {
			continue
		}
		title := textAt(v, "limit_name")
		if title == "" {
			title = textAt(v, "metered_feature")
		}
		if title == "" {
			title = "附加额度"
		}
		add(fmt.Sprintf("additional:%d:%s", i, title), title, mapAt(v, "rate_limit"))
	}
	credits := []object{}
	for _, item := range listAt(result.Reset, "credits") {
		if credit, ok := item.(object); ok {
			credits = append(credits, object{"status": textAt(credit, "status"), "title": textAt(credit, "title"), "granted_at": textAt(credit, "granted_at"), "expires_at": textAt(credit, "expires_at")})
		}
	}
	return object{"usage": public, "quota_sections": sections, "reset_credits": object{"credits": credits}, "history": rows, "meta": object{"initial_cache": initial, "cached": result.Cached, "observed_at": epoch(result.Observed), "reset_error": !initial && result.Reset == nil && result.Err != nil}}
}
