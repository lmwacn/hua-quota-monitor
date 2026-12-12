//go:build (darwin && cgo) || windows

package main

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const summaryStream = `data: {"type":"response.completed","response":{"id":"resp_transfer","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"工作进度：内部项目已经验收"}]}]}}

`
const sealedTurn = `{"model":"gpt-6","input":[{"type":"compaction","encrypted_content":"native-secret"},{"role":"user","content":"继续"}]}`

func TestGatewaySummaryRestartAndTransfer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway-checkpoints.json")
	var calls atomic.Int32
	done := make(chan int, 1)
	start := func() *modelGateway {
		g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			b := string(raw)
			id := r.Header.Get("ChatGPT-Account-Id")
			w.Header().Set("Content-Type", "text/event-stream")
			switch calls.Add(1) {
			case 1:
				if !strings.Contains(b, "compaction_trigger") || id != "alpha" {
					t.Error("未发起原生压缩")
				}
				fmt.Fprint(w, `data: {"type":"response.output_item.done","item":{"type":"compaction","encrypted_content":"native-secret"}}

data: {"type":"response.completed","response":{"id":"resp_original","status":"completed","output":[]}}

`)
			case 2:
				if id != "alpha" || !strings.Contains(b, "native-secret") || strings.Contains(b, "原始请求") || !strings.Contains(b, `"tools":[]`) {
					t.Error("摘要请求范围错误")
				}
				fmt.Fprint(w, summaryStream)
			case 3, 4:
				if id != "beta" || strings.Contains(b, "native-secret") || strings.Contains(b, "内部项目") || !strings.Contains(b, "[REDACTED]已经验收") || !strings.Contains(b, "继续") {
					t.Error("未安全转移摘要")
				}
				fmt.Fprint(w, summaryStream)
			default:
				t.Error("发生多余转发")
			}
		})
		g.summaryEnabled = func() bool { return true }
		if err := g.loadCheckpoints(path); err != nil {
			t.Fatal(err)
		}
		g.publish = func(e routeEntry) {
			if e.Strategy == "生成跨账号摘要" && e.Duration != "" {
				done <- e.Code
			}
		}
		return g
	}
	g := start()
	w := nativeCall(g, "POST", "/responses", strings.NewReader(`{"model":"gpt-6","input":[{"role":"user","content":"原始请求"},{"type":"compaction_trigger"}]}`), nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "native-secret") {
		t.Fatal("未保留原生压缩结果", w.Code)
	}
	select {
	case code := <-done:
		if code != 200 {
			t.Fatal(code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("摘要未完成")
	}
	g = start()
	g.backoff("alpha", time.Hour)
	send := func(s string) int { return nativeCall(g, "POST", "/responses", strings.NewReader(s), nil).Code }
	if code := send(strings.Replace(sealedTurn, `"model"`, `"previous_response_id":"r","model"`, 1)); code != 409 {
		t.Fatal("其他引用被误迁移", code)
	}
	g.summaryEnabled = func() bool { return false }
	if code := send(sealedTurn); code != 409 {
		t.Fatal("关闭后仍使用跨账号摘要", code)
	}
	g.summaryEnabled = func() bool { return true }
	if code := send(sealedTurn); code != 200 || calls.Load() != 3 {
		t.Fatal("跨账号续接失败", code, calls.Load())
	}
	g.mu.Lock()
	delete(g.cooldown, "alpha")
	g.mu.Unlock()
	private := strings.Replace(sealedTurn, `"model"`, `"previous_response_id":"beta-only","model"`, 1)
	if code := send(private); code != 200 || calls.Load() != 4 {
		t.Fatal("摘要原账号恢复后应继续使用迁移后的账号", code)
	}
	g.backoff("beta", time.Hour)
	if code := send(private); code != 409 || calls.Load() != 4 {
		t.Fatal("迁移后的私有引用误发给原账号", code)
	}
	g.mu.Lock()
	clear(g.sessions)
	g.mu.Unlock()
	if code := send(private); code != 409 || calls.Load() != 4 {
		t.Fatal("会话过期后误用摘要原账号", code)
	}
}

func TestGatewayRetrySealOnlyBeforeOutput(t *testing.T) {
	var calls atomic.Int32
	g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		switch calls.Add(1) {
		case 2:
			if !strings.Contains(string(raw), "private-seal") {
				t.Error("首次未保留密文")
			}
			w.WriteHeader(400)
			fmt.Fprint(w, `{"error":{"code":"invalid_encrypted_content"}}`)
			return
		case 3:
			if strings.Contains(string(raw), "private-seal") || !strings.Contains(string(raw), "result") {
				t.Error("重试内容不正确")
			}
		}
		fmt.Fprint(w, summaryStream)
	})
	for _, s := range []string{`{"input":"start"}`, sessionHistory} {
		if w := nativeCall(g, "POST", "/responses", strings.NewReader(s), nil); w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	if calls.Load() != 3 {
		t.Fatal(calls.Load())
	}
}

func TestGatewayPortableCompactEndpoint(t *testing.T) {
	g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), "compaction_trigger") || !strings.Contains(string(raw), "handoff") {
			t.Error("未请求文本摘要")
		}
		fmt.Fprint(w, summaryStream)
	})
	g.summaryEnabled = func() bool { return true }
	w := nativeCall(g, "POST", "/responses/compact", strings.NewReader(`{"model":"gpt-6","input":[{"role":"user","content":"继续"}]}`), nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), codexSummaryPrefix) || strings.Contains(w.Body.String(), "encrypted_content") {
		t.Fatal(w.Code)
	}
}
