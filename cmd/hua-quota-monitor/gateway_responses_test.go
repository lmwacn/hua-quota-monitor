//go:build (darwin && cgo) || windows

package main

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestManagedEventsAndCompaction(t *testing.T) {
	const body = `{"model":"gpt-5.4","input":[{"role":"user","content":"内部项目"}]}`
	const complete = `data: {"type":"response.completed","response":{"id":"resp_ok","status":"completed","output":[{"type":"compaction","encrypted_content":"sealed"}]}}`
	g := testGateway(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if r.Header.Get("X-Tide-Source") != "" || strings.Contains(string(raw), "内部项目") {
			t.Error("泄露内部信息")
		}
		if strings.Contains(string(raw), "compaction_trigger") && !strings.Contains(string(raw), `"stream":true`) {
			t.Error("压缩未启用流")
		}
		fmt.Fprintln(w, complete)
	})
	count := 0
	g.verified = func() { count++ }
	managed := func(r *http.Request) { r.Header.Set("X-Tide-Source", "managed") }
	w := callGateway(g, body, func(r *http.Request) { managed(r); r.URL.Path += "/compact" })
	if count != 0 || w.Code != 200 || !strings.Contains(w.Body.String(), "response.compaction") || !strings.Contains(w.Body.String(), "sealed") || strings.Contains(w.Body.String(), "内部项目") {
		t.Fatal(w.Code, w.Body.String())
	}
	callGateway(g, body, nil)
	callGateway(g, body, managed)
	if count != 0 {
		t.Fatal(count)
	}
	for _, data := range []string{"", complete[:30], complete + "\ndata: {\"type\":\"response.failed\"}"} {
		var events responseEvents
		events.feed([]byte(data))
		if events.completed() {
			t.Fatal("错误标记已接管")
		}
	}
	g.stopping.Store(true)
	if w := callGateway(g, body, managed); w.Code != 503 || count != 0 {
		t.Fatal("关闭中仍在转发")
	}
}
