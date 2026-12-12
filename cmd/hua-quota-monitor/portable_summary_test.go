//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestPortableSummaryRoundTrip(t *testing.T) {
	const message = `{"type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"已完成第一步，待核验"}]}`
	const finish = `data: {"type":"response.completed","response":{"id":"resp_a","status":"completed","usage":{"input_tokens":42,"output_tokens":8},"created_at":59,"output":[%s]}}`
	old, _ := json.Marshal(codexSummaryPrefix + "\n之前的摘要")
	input := `{"model":"test","tools":[{"type":"function","name":"run"}],"tool_choice":"required","parallel_tool_calls":true,"text":{"format":{"type":"json_object"}},"instructions":"continue work","input":[{"role":"user","content":` + string(old) + `},{"type":"message","role":"user","id":"msg_1","encrypted_content":"seal","content":[{"type":"input_text","text":"[REDACTED]"}]},{"type":"function_call_output","output":"tool response"},{"role":"user","content":"继续"}]}`
	body, err := portableSummaryRequest([]byte(input), "")
	if err != nil {
		t.Fatal(err)
	}
	if !hasPortableSummary(body) || !bytes.Contains(body, []byte("tool response")) || !bytes.Contains(body, []byte(`"tool_choice":"none"`)) || !bytes.Contains(body, []byte(`"tools":[]`)) || bytes.Contains(body, []byte("parallel_tool_calls")) || bytes.Contains(body, []byte("json_object")) || bytes.Contains(body, []byte("continue work")) || bytes.Contains(body, []byte("compaction_trigger")) {
		t.Fatal("摘要请求遗漏历史或仍允许执行任务")
	}
	for _, stream := range []string{fmt.Sprintf(finish, message), "data: {\"type\":\"response.output_item.done\",\"item\":" + message + "}\r\n\r\n" + fmt.Sprintf(finish, "")} {
		var trace routeEntry
		out, err := portableSummaryResponse(strings.NewReader(stream), body, &trace)
		if err != nil {
			t.Fatal(err)
		}
		var result struct {
			ID, Object string
			Output     []json.RawMessage
		}
		if err := json.Unmarshal(out, &result); err != nil || result.ID != "resp_a" || result.Object != "response.compaction" || len(result.Output) != 3 || trace.Tokens == nil || trace.Tokens.Input != 42 || trace.Tokens.Output != 8 {
			t.Fatalf("摘要响应异常 %s %v", out, err)
		}
		for _, excluded := range []string{"之前的摘要", "msg_1", "encrypted_content", "tool response", "Summarize the preceding"} {
			if bytes.Contains(out, []byte(excluded)) {
				t.Fatalf("不应重复携带 %s", excluded)
			}
		}
		next := bytes.Replace(out, []byte(`"output":`), []byte(`"input":`), 1)
		if !hasPortableSummary(next) || !bytes.Contains(out, []byte("已完成第一步")) || !bytes.Contains(out, []byte("[REDACTED]")) || !bytes.Contains(out, []byte("继续")) {
			t.Fatal("用户信息或摘要丢失")
		}
		if _, _, bound, err := prepareModelRequest(next, nil, "session"); err != nil || bound {
			t.Fatal("普通摘要不应依赖原账号", err)
		}
	}
}

func TestPortableSummaryRejectIncomplete(t *testing.T) {
	const body = `{"input":[{"role":"user","content":"hello"}]}`
	const complete = `data: {"type":"response.completed","response":{"id":"resp_b","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}]}}`
	for _, stream := range []string{"", complete[:30], strings.Replace(complete, "output_text", "refusal", 1), strings.Replace(complete, "message", "function_call", 1), strings.Replace(complete, `"ok"`, `" "`, 1), complete + "\ndata: {\"type\":\"response.failed\"}"} {
		if _, err := portableSummaryResponse(strings.NewReader(stream), []byte(body), &routeEntry{}); err == nil {
			t.Fatalf("不应接受无效摘要 %s", stream)
		}
	}
}
