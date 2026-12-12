//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const compactTurn = `{"model":"normal","stream":true,"input":[{"role":"user","content":"当前任务"},{"type":"compaction_trigger"}]}`

func TestCompressionAcrossAccounts(t *testing.T) {
	for _, mode := range []string{"smart", "local", "native", "unavailable"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				raw, _ := io.ReadAll(r.Body)
				b := string(raw)
				if strings.Contains(b, tideSummaryMark) {
					t.Error("专用标记泄露至上游")
				}
				if mode == "native" {
					if !strings.Contains(b, "compaction_trigger") || strings.Contains(b, "custom") {
						t.Error("原生压缩被改写")
					}
					fmt.Fprint(w, `data: {"type":"response.completed","response":{"id":"resp_1","status":"completed","output":[{"type":"compaction","encrypted_content":"original"}]}}`+"\n\n")
					return
				}
				if n == 1 && mode != "local" {
					if !strings.Contains(b, summaryInstruction) || !strings.Contains(b, `"model":"custom"`) || strings.Contains(b, "compaction_trigger") || !strings.Contains(b, "当前任务") {
						t.Error("压缩请求重写错误")
					}
					if mode == "unavailable" {
						w.WriteHeader(503)
						return
					}
				} else {
					expected := "当前任务"
					if mode == "smart" {
						expected = "[REDACTED]已经验收"
					}
					if r.Header.Get("ChatGPT-Account-Id") != "beta" || !strings.Contains(b, expected) || !strings.Contains(b, "继续") || !strings.Contains(b, codexSummaryPrefix) || strings.Contains(b, "custom") {
						t.Error("续接丢失历史或模型错误")
					}
				}
				fmt.Fprint(w, summaryStream)
			})
			g.compression = func() (string, string) {
				if mode == "unavailable" {
					return "smart", "custom"
				}
				return mode, "custom"
			}
			w := nativeCall(g, "POST", "/responses", strings.NewReader(compactTurn), nil)
			if w.Code != 200 {
				t.Fatal(w.Code)
			}
			if mode == "native" {
				if calls.Load() != 1 || !strings.Contains(w.Body.String(), "original") {
					t.Fatal("原生密文未保留")
				}
				return
			}
			var events responseEvents
			events.feed(w.Body.Bytes())
			seals := sealedOutputs(events.response)
			if len(seals) != 1 || !strings.HasPrefix(seals[0], tideSummaryMark) {
				t.Fatal("未返回压缩项")
			}
			g.backoff("alpha", time.Hour)
			next := strings.Replace(sealedTurn, "native-secret", seals[0], 1)
			w = nativeCall(g, "POST", "/responses", strings.NewReader(next), nil)
			want := int32(2)
			if mode == "local" {
				want = 1
			}
			if w.Code != 200 || calls.Load() != want {
				t.Fatal(w.Code, calls.Load())
			}
		})
	}
}

func TestPortQueueResume(t *testing.T) {
	home := t.TempDir()
	root := t.TempDir()
	g := newNativeGateway(t, func(http.ResponseWriter, *http.Request) { t.Error("本地压缩不应调用模型") })
	g.compression = func() (string, string) { return "local", "" }
	g.portQueue = &rolloutQueue{home: home, root: root}
	w := nativeCall(g, "POST", "/responses", strings.NewReader(compactTurn), func(r *http.Request) { r.Header.Set("Thread-Id", historyTestA) })
	var ev responseEvents
	ev.feed(w.Body.Bytes())
	var res struct{ Output []json.RawMessage }
	if json.Unmarshal(ev.response, &res) != nil || len(res.Output) != 1 {
		t.Fatal("未生成摘要")
	}
	path := makeHistoryPath(t, home, "12", historyTestPrefix+historyTestA+".jsonl")
	line := fmt.Sprintf("{\"type\":\"compacted\",\"payload\":{\"replacement_history\":[%s]}}\n", res.Output[0])
	if err := os.WriteFile(path, []byte(line), 0600); err != nil {
		t.Fatal(err)
	}
	q := &rolloutQueue{home: home, root: root}
	if err := q.drain(context.Background()); !errors.Is(err, errRolloutBusy) {
		t.Fatal("没有写锁目录时必须跳过", err)
	}
	if err := os.Mkdir(filepath.Join(home, "thread-writer-locks"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := q.drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || len(got) != len(line) || !bytes.Contains(got, []byte("当前任务")) || bytes.Contains(got, []byte(tideSummaryMark)) || !json.Valid(got) {
		t.Fatal("转换未保持文本或记录长度", err)
	}
	if entries, err := os.ReadDir(q.dir()); err != nil || len(entries) != 0 {
		t.Fatal("待办未清理", err)
	}
}

func TestSmartCompressionUsesLocalOnRefusal(t *testing.T) {
	for _, code := range []int{403, 413, 429, 503, 200} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			var calls atomic.Int32
			g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.WriteHeader(code)
				if code == 200 {
					fmt.Fprint(w, strings.Replace(summaryStream, "内部项目", strings.Repeat("z", maxHandoff+1), 1))
				}
			})
			w := nativeCall(g, "POST", "/responses", strings.NewReader(compactTurn), nil)
			var ev responseEvents
			ev.feed(w.Body.Bytes())
			seals := sealedOutputs(ev.response)
			if calls.Load() != 1 || w.Code != 200 || len(seals) != 1 {
				t.Fatal(calls.Load(), w.Code)
			}
			msg, err := decodeHandoff(seals[0])
			if err != nil || !bytes.Contains(msg, []byte("当前任务")) {
				t.Fatal("未保留本地上下文", err)
			}
		})
	}
}

func TestLocalCompressLegacySeal(t *testing.T) {
	g := newNativeGateway(t, func(http.ResponseWriter, *http.Request) { t.Error("不应调用模型") })
	g.compression = func() (string, string) { return "local", "" }
	if err := g.saveSummary("native-secret", "alpha", handoffMessage("旧任务进度")); err != nil {
		t.Fatal(err)
	}
	body := strings.Replace(sealedTurn, "]}", `,{"type":"compaction_trigger"}]}`, 1)
	w := nativeCall(g, "POST", "/responses", strings.NewReader(body), nil)
	var ev responseEvents
	ev.feed(w.Body.Bytes())
	seals := sealedOutputs(ev.response)
	if w.Code != 200 || len(seals) != 1 {
		t.Fatal(w.Code)
	}
	msg, err := decodeHandoff(seals[0])
	if err != nil || !bytes.Contains(msg, []byte("旧任务进度")) {
		t.Fatal("旧版摘要丢失", err)
	}
}

func TestSummaryCooldown(t *testing.T) {
	var calls atomic.Int32
	g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(503)
	})
	g.compression = func() (string, string) { return "smart", "" }
	call := func(session, model string, want int32) {
		t.Helper()
		w := nativeCall(g, "POST", "/responses", strings.NewReader(strings.Replace(compactTurn, "normal", model, 1)), func(r *http.Request) { r.Header.Set("Session-Id", session) })
		if w.Code != 200 || !strings.Contains(w.Body.String(), tideSummaryMark) || calls.Load() != want {
			t.Fatalf("本地摘录 HTTP %d，模型请求 %d，预期 %d", w.Code, calls.Load(), want)
		}
	}
	for i := int32(1); i <= 3; i++ {
		call("a", "x", i)
	}
	call("a", "x", 3)
	call("b", "x", 4)
	call("a", "y", 5)
	call("a", "x", 5)
}

func TestSummaryGuardReset(t *testing.T) {
	var f compactFails
	for _, code := range []int{401, 403, 500, 500} {
		f.failed("a", code)
	}
	if f.held("a") {
		t.Fatal("授权失败不应计数")
	}
	f.done("a")
	f.failed("a", 502)
	if f.held("a") {
		t.Fatal("成功摘要应清零")
	}
	f.failed("a", 502)
	f.failed("a", 502)
	if !f.held("a") {
		t.Fatal("未暂停重复请求")
	}
	f.m["a"] = compactFail{n: 3, last: time.Now().Add(-5 * time.Minute)}
	f.failed("a", 502)
	if f.held("a") {
		t.Fatal("暂停过期后应重新计数")
	}
}
