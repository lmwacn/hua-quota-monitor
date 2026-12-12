//go:build (darwin && cgo) || windows

package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLocalExcerptOnlyVisible(t *testing.T) {
	var x localExcerpt
	for _, s := range []string{
		`{"role":"system","content":"hidden-system"}`,
		`{"role":"developer","content":"hidden-developer"}`,
		`{"role":"user","content":"# AGENTS.md instructions for /hidden"}`,
		`{"role":"user","content":[{"type":"input_text","text":"<environment_context>hidden"}]}`,
		`{"type":"reasoning","content":[{"type":"output_text","text":"hidden-thinking"}]}`,
		`{"type":"agent_message","author":"/root/sub","recipient":"/root","content":"hidden-sub"}`,
		`{"type":"message","role":"assistant","recipient":"functions.exec","content":"hidden-exec"}`,
		`{"type":"message","role":"assistant","channel":"analysis","content":"hidden-analysis"}`,
		`{"type":"function_call_output","status":"failed","output":"hidden-log"}`,
	} {
		x.add(json.RawMessage(s))
	}
	if x.message() != nil {
		t.Fatal("没有公开对话时禁止生成摘要")
	}
	for _, s := range []string{
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"# Files mentioned by the user:\n/hidden.png\n## My request:\n修复邮箱 test@example.org"},{"type":"input_image","text":"hidden-img"}]}`,
		`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"正在检查 sk-0123456789abcdef012345"},{"type":"reasoning_text","text":"hidden-reasoning"}]}`,
		`{"type":"agent_message","recipient":"user","author":"/root","message":"已修复"}`,
		`{"type":"custom_tool_call_output","exit_code":42,"output":"hidden-tool"}`,
	} {
		x.add(json.RawMessage(s))
	}
	msg := x.message()
	var m summaryInput
	if err := json.Unmarshal(msg, &m); err != nil || !m.summary() {
		t.Fatalf("不是 Codex 可读的摘要 %s", msg)
	}
	for _, bad := range []string{"hidden", "test@example.org", "sk-012345"} {
		if strings.Contains(string(msg), bad) {
			t.Fatal("摘录泄漏内部信息", bad)
		}
	}
	for _, want := range []string{"修复邮箱 [REDACTED]", "正在检查 [REDACTED]", "已修复", "退出码 42", "失败", "不完整"} {
		if !strings.Contains(string(msg), want) {
			t.Fatal("摘要缺少", want)
		}
	}
}

func TestLocalExcerptBounded(t *testing.T) {
	var x localExcerpt
	for i := 0; i < 70; i++ {
		for _, role := range []string{"user", "assistant"} {
			data, _ := json.Marshal(object{"role": role, "content": fmt.Sprintf("%s_%d_start%s结束", role, i, strings.Repeat("🌊<&✿>", 1000))})
			x.add(data)
		}
		x.add(json.RawMessage(`{"type":"function_call_output","status":"completed"}`))
	}
	m := x.message()
	s := string(m)
	if len(m) > checkpointSummaryLimit || !utf8.Valid(m) || strings.Contains(s, "�") || strings.Contains(s, "\\ufffd") || !strings.Contains(s, "user_0_start") || !strings.Contains(s, "user_69_start") || !strings.Contains(s, "assistant_69_start") || strings.Contains(s, "user_16_start") || !strings.Contains(s, "结束") {
		t.Fatalf("摘要超长、目标丢失或 UTF-8 破损，长度 %d", len(m))
	}
}

func TestLocalCompactResponse(t *testing.T) {
	b, err := portableSummaryRequest([]byte(`{"input":[{"role":"user","content":"第一条"},{"type":"reasoning","encrypted_content":"opaque"},{"role":"assistant","content":"已执行"},{"role":"user","content":"最后要求"}]}`), "")
	if err != nil {
		t.Fatal(err)
	}
	data, err := localCompactResponse(b)
	if err != nil {
		t.Fatal(err)
	}
	var comp struct {
		ID, Object string
		Output     []summaryInput
	}
	if json.Unmarshal(data, &comp) != nil || comp.ID == "" || comp.Object != "response.compaction" || len(comp.Output) != 3 || !comp.Output[2].summary() || !strings.Contains(string(comp.Output[0].Content), "第一条") || !strings.Contains(string(comp.Output[1].Content), "最后要求") || strings.Contains(string(data), "opaque") || strings.Contains(string(data), "Summarize the preceding") {
		t.Fatal("压缩结果异常", string(data))
	}
	for _, s := range []string{
		`{"input":[{"role":"user","content":"继续"},{"type":"compaction","encrypted_content":"sealed"}]}`,
		`{"input":[{"role":"user","content":"继续"},{"type":"item_reference","id":"item"}]}`,
		`{"input":[{"role":"user","content":"继续"}],"previous_response_id":"resp_private"}`,
		`{"input":[{"role":"user","content":[{"type":"input_file","file_id":"private"}]}]}`,
		`{"input":[{"type":"reasoning","encrypted_content":"opaque"}]}`,
	} {
		if _, err := localCompactResponse([]byte(s)); err == nil {
			t.Fatal("不应无提示丢弃私有引用或仅有密文的请求")
		}
	}
}
