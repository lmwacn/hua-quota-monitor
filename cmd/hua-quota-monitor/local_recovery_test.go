//go:build (darwin && cgo) || windows

package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/klauspost/compress/zstd"
)

const sampleRollout = `{"type":"session_meta","payload":{"id":"` + historyTestA + `"}}
{"type":"response_item","payload":{"type":"message","role":"user","content":"完成内部项目验收"}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":"已完成开发"}}
{"type":"compacted","payload":{"replacement_history":[{"type":"compaction","encrypted_content":"native-secret"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":"不应追加"}}
`

func TestLocalRecoveryThroughNativeGateway(t *testing.T) {
	var calls atomic.Int32
	g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		b := string(raw)
		if calls.Add(1) <= 2 && (!strings.Contains(b, "完成[REDACTED]验收") || !strings.Contains(b, "已完成开发") || !strings.Contains(b, "继续") || strings.Contains(b, "不应追加") || strings.Contains(b, "native-secret")) {
			t.Error("恢复内容或脱敏错误")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, summaryStream)
	})
	enabled := true
	g.compression = func() (string, string) {
		if enabled {
			return "smart", ""
		}
		return "native", ""
	}
	home := filepath.Dir(g.nativeAuthFile)
	save := func(name, data string) {
		path := makeHistoryPath(t, home, "12", historyTestPrefix+name+".jsonl.zst")
		z, err := zstd.NewWriter(nil)
		if err != nil {
			t.Fatal(err)
		}
		defer z.Close()
		if err = os.WriteFile(path, z.EncodeAll([]byte(data), nil), 0600); err != nil {
			t.Fatal(err)
		}
	}
	save(historyTestA, strings.ReplaceAll(sampleRollout, "native-secret", "other"))
	save(historyTestA+"_"+historyTestB, sampleRollout)
	amend := func(r *http.Request) { r.Header.Set("Session-Id", historyTestA) }
	call := func(body string, want int) {
		w := nativeCall(g, "POST", "/responses", strings.NewReader(body), amend)
		if w.Code != want {
			t.Fatalf("期望 %d 得到 %d %s", want, w.Code, w.Body.String())
		}
	}
	call(sealedTurn, 200)
	call(sealedTurn, 200)
	enabled = false
	call(sealedTurn, 409)
	call(`{"model":"gpt-6","input":[{"type":"reasoning","encrypted_content":"hidden"},{"role":"user","content":"compaction"}]}`, 200)
	if calls.Load() != 3 {
		t.Fatal(calls.Load())
	}
}

func TestLocalRollback(t *testing.T) {
	rollback := `{"type":"event_msg","payload":{"type":"thread_rolled_back","num_turns":1}}` + "\n"
	for _, s := range []string{sampleRollout + rollback, strings.Replace(sampleRollout, `{"type":"compacted"`, rollback+`{"type":"compacted"`, 1)} {
		if msg, err := excerptAtCheckpoint(context.Background(), strings.NewReader(s), historyTestA, "native-secret"); err == nil || msg != nil {
			t.Fatal("撤回记录进入摘录")
		}
	}
}

func TestLocalCompactBudget(t *testing.T) {
	g := newNativeGateway(t, func(http.ResponseWriter, *http.Request) { t.Error("额外调用上游") })
	g.compression = func() (string, string) { return "local", "" }
	body := `{"model":"gpt-6","input":[` + strings.Repeat(`{"role":"user","content":"`+strings.Repeat("x", 60000)+`"},`, 12) + `{"role":"user","content":"当前目标"}]}`
	w := nativeCall(g, "POST", "/responses/compact", strings.NewReader(body), nil)
	if w.Code != 200 || w.Body.Len() > 50<<10 || !strings.Contains(w.Body.String(), "当前目标") {
		t.Fatal(w.Code, w.Body.Len())
	}
}

func TestLocalRecoveryRechecksAppend(t *testing.T) {
	g := newNativeGateway(t, func(http.ResponseWriter, *http.Request) { t.Error("不应转发") })
	g.compression = func() (string, string) { return "local", "" }
	path := makeHistoryPath(t, filepath.Dir(g.nativeAuthFile), "12", historyTestPrefix+historyTestA+".jsonl")
	if err := os.WriteFile(path, []byte(sampleRollout), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := http.NewRequestWithContext(context.WithValue(context.Background(), nativeLoginKey{}, "test"), "POST", "http://localhost", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Thread-Id", historyTestA)
	for range 2 {
		if msg, err := g.recoverMessage(r, "native-secret"); err != nil || msg == nil {
			t.Fatal("未命中记录", err)
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = fmt.Fprintln(f, `{"type":"event_msg","payload":{"type":"thread_rolled_back","num_turns":1}}`)
	if closeErr := f.Close(); closeErr != nil || err != nil {
		t.Fatal(err, closeErr)
	}
	if msg, err := g.recoverMessage(r, "native-secret"); err == nil || msg != nil {
		t.Fatal("回滚后仍沿用缓存")
	}
	w := nativeCall(g, "POST", "/responses", strings.NewReader(sealedTurn), func(req *http.Request) { req.Header.Set("Thread-Id", historyTestA) })
	if w.Code != 409 || !strings.Contains(w.Body.String(), "撤回") {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestLocalRecoveryConflictingVolumes(t *testing.T) {
	g := newNativeGateway(t, func(http.ResponseWriter, *http.Request) { t.Error("重复压缩点不应转发") })
	g.compression = func() (string, string) { return "local", "" }
	for _, id := range []string{historyTestA, historyTestA + "_" + historyTestB} {
		path := makeHistoryPath(t, filepath.Dir(g.nativeAuthFile), "12", historyTestPrefix+id+".jsonl")
		if err := os.WriteFile(path, []byte(sampleRollout), 0600); err != nil {
			t.Fatal(err)
		}
	}
	w := nativeCall(g, "POST", "/responses", strings.NewReader(sealedTurn), func(req *http.Request) { req.Header.Set("Thread-Id", historyTestA) })
	if w.Code != 409 || !strings.Contains(w.Body.String(), "多个历史文件") {
		t.Fatal(w.Code, w.Body.String())
	}
}
