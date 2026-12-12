//go:build (darwin && cgo) || windows

package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const sessionHistory = `{"input":[{"role":"user","content":"内部项目"},{"type":"reasoning","encrypted_content":"private-seal"},{"type":"message","role":"assistant","content":"kept","encrypted_content":"private-copy"},{"type":"function_call","arguments":"{}","encrypted_content":"call-seal"},{"type":"function_call_output","output":"result"},{"role":"user","content":"next"}]}`

func TestSessionReplayAndRestart(t *testing.T) {
	type captured struct{ id, body string }
	calls := make(chan captured, 8)
	path := filepath.Join(t.TempDir(), "gateway-sessions.json")
	start := func() *modelGateway {
		g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
			}
			calls <- captured{r.Header.Get("ChatGPT-Account-Id"), string(data)}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
		})
		if err := g.loadSessions(path); err != nil {
			t.Fatal(err)
		}
		return g
	}
	g := start()
	check := func(body, account string) string {
		t.Helper()
		w := nativeCall(g, "POST", "/responses", strings.NewReader(body), nil)
		if w.Code != 200 || len(calls) != 1 {
			t.Fatalf("续接失败 %d %s", w.Code, w.Body.String())
		}
		got := <-calls
		if got.id != account {
			t.Fatalf("应使用 %s，实际 %s", account, got.id)
		}
		return got.body
	}
	replay := func(account string) {
		t.Helper()
		got := check(sessionHistory, account)
		if strings.Contains(got, "encrypted_content") || strings.Contains(got, "内部项目") || !strings.Contains(got, "[REDACTED]") || !strings.Contains(got, "kept") || !strings.Contains(got, "result") || !strings.Contains(got, "next") {
			t.Fatalf("重放历史错误 %s", got)
		}
	}
	g.backoff("alpha", time.Hour)
	replay("beta")
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "beta") || strings.Contains(string(data), "private-session") || strings.Contains(string(data), "kept") {
		t.Fatalf("绑定落盘失败或含敏感信息 %v", err)
	}
	g = start()
	const reference = `{"previous_response_id":"resp_1","input":"next"}`
	check(reference, "beta")
	replay("beta")
	g.backoff("beta", time.Hour)
	if w := nativeCall(g, "POST", "/responses", strings.NewReader(reference), nil); w.Code != 409 || len(calls) != 0 {
		t.Fatalf("私有引用发生跨账号转发 %d", w.Code)
	}
	replay("alpha")
	g.mu.Lock()
	for key, entry := range g.sessions {
		entry.Seen = time.Now().Add(-25 * time.Hour)
		g.sessions[key] = entry
	}
	g.mu.Unlock()
	if w := nativeCall(g, "POST", "/responses", strings.NewReader(reference), nil); w.Code != 409 || len(calls) != 0 {
		t.Fatal("过期绑定不应被复用")
	}
	check(`{"input":"start"}`, "alpha")
	if !strings.Contains(check(sessionHistory, "alpha"), "private-seal") {
		t.Error("已有原账号时应保留推理密文")
	}
}

func TestSessionPrivateReferencesRequireOwner(t *testing.T) {
	g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) { t.Error("私有引用被转发") })
	for _, body := range []string{
		`{"previous_response_id":"resp_1",` + sessionHistory[1:],
		`{"conversation":{"id":"conv_1"},` + sessionHistory[1:],
		`{"input":[{"type":"reasoning","encrypted_content":"sealed"}]}`,
		strings.Replace(sessionHistory, "reasoning", "compaction", 1),
		strings.Replace(sessionHistory, `"next"`, `[{"type":"item_reference","id":"msg_1"}]`, 1),
		strings.Replace(sessionHistory, `"next"`, `[{"file_id":"file_1"}]`, 1),
		strings.Replace(sessionHistory, `"kept"`, `null`, 1),
	} {
		if w := nativeCall(g, "POST", "/responses", strings.NewReader(body), nil); w.Code != 409 || !strings.Contains(w.Body.String(), "缺少原账号绑定") {
			t.Errorf("缺绑定的私有历史应拒绝，实际 %d %s", w.Code, w.Body.String())
		}
	}
}

func TestSessionRetryOnQuotaLimit(t *testing.T) {
	calls := make(chan string, 4)
	g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("ChatGPT-Account-Id")
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		calls <- id
		if id == "alpha" && strings.Contains(string(data), "private-seal") {
			w.WriteHeader(429)
			fmt.Fprint(w, `{"error":{"type":"usage_limit_reached"}}`)
			return
		}
		if id == "beta" && (strings.Contains(string(data), "encrypted_content") || !strings.Contains(string(data), "result")) {
			t.Error("换号时误传密文或遗漏工具结果")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
	})
	for _, body := range []string{`{"input":"start"}`, strings.Replace(sessionHistory, `"next"`, `[{"type":"input_text","text":"next"}]`, 1)} {
		if w := nativeCall(g, "POST", "/responses", strings.NewReader(body), nil); w.Code != 200 {
			t.Fatalf("切换后应能续接 %d %s", w.Code, w.Body.String())
		}
	}
	if len(calls) != 3 || <-calls != "alpha" || <-calls != "alpha" || <-calls != "beta" {
		t.Fatal("应先沿用原账号，确认额度不足后再切换")
	}
}
