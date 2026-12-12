//go:build (darwin && cgo) || windows

package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// 独立保留首条目标和最近几条不同角色的记录，避免工具密集的会话挤掉用户需求。
type localExcerpt struct {
	seq                   int
	first                 excerptLine
	users, replies, tools []excerptLine
}

type excerptLine struct {
	seq  int
	text string
}

type excerptItem struct {
	Type, Role, Recipient, Channel, Status, Phase, Author string
	Content                                               json.RawMessage
	Message                                               string
	ExitCode                                              *int `json:"exit_code"`
}

func (item excerptItem) public() bool {
	switch item.Recipient {
	case "", "all", "user":
	default:
		return false
	}
	switch item.Channel {
	case "", "final", "commentary":
	default:
		return false
	}
	switch item.Phase {
	case "", "final_answer", "commentary":
		return true
	}
	return false
}

func visibleExcerptText(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "# Files mentioned by the user:") {
		_, req, ok := strings.Cut(s, "## My request:")
		if !ok {
			return ""
		}
		s = strings.TrimSpace(req)
	}
	for _, prefix := range []string{
		"# AGENTS.md instructions", "<environment_context", "<user_instructions", "<INSTRUCTIONS>",
		"<turn_aborted", "<skill", "<subagent_notification", "<agent_message_board_notification",
		"<user_shell_command", "<in-app-browser-context", "<external_codex_apps_open_page",
		"<permissions instructions", "<app-context", "<image", "</image", "<audio", "</audio", "Message Type: ", "data:",
	} {
		if strings.HasPrefix(s, prefix) {
			return ""
		}
	}
	if before, _, ok := strings.Cut(s, "<image name="); ok {
		s = strings.TrimSpace(before)
	}
	return s
}

func (item excerptItem) dialogue() (role, text string) {
	if !item.public() {
		return "", ""
	}
	switch item.Type {
	case "", "message":
		role = item.Role
		if role != "user" && role != "assistant" {
			return "", ""
		}
	case "agent_message":
		if item.Author != "" && item.Author != "/root" && item.Author != "assistant" {
			return "", ""
		}
		role = "assistant"
		if len(item.Content) == 0 {
			text = item.Message
		}
	default:
		return "", ""
	}
	if len(item.Content) > 0 {
		if json.Unmarshal(item.Content, &text) != nil {
			var parts []struct{ Type, Text string }
			if json.Unmarshal(item.Content, &parts) != nil {
				return "", ""
			}
			var lines []string
			for _, p := range parts {
				if p.Type != "input_text" && p.Type != "output_text" && p.Type != "text" {
					continue
				}
				if t := visibleExcerptText(p.Text); t != "" {
					lines = append(lines, t)
				}
			}
			text = strings.Join(lines, "\n")
		}
	}
	text = visibleExcerptText(text)
	if text == "" {
		return "", ""
	}
	return role, automaticMask{}.Replace(text)
}

// 按 JSON 转义后的字节数限制单条记录，保留首尾且不切断 UTF-8。
func excerptClip(text string) string {
	const limit = 4096
	if len(text) <= limit {
		if b, _ := json.Marshal(text); len(b) <= limit {
			return strings.Clone(text)
		}
	}
	for size := limit/2 - 16; size > 0; size /= 2 {
		l, r := min(size, len(text)/2), max(len(text)-size, len(text)/2)
		for l > 0 && !utf8.RuneStart(text[l]) {
			l--
		}
		for r < len(text) && !utf8.RuneStart(text[r]) {
			r++
		}
		candidate := text[:l] + "…（节选）…" + text[r:]
		if b, _ := json.Marshal(candidate); len(b) <= limit {
			return candidate
		}
	}
	return ""
}

func (x *localExcerpt) add(raw json.RawMessage) {
	var item excerptItem
	if json.Unmarshal(raw, &item) == nil {
		x.record(item)
	}
}

func (x *localExcerpt) record(item excerptItem) (userText string) {
	if !item.public() {
		return ""
	}
	x.seq++
	var line string
	var dst *[]excerptLine
	switch item.Type {
	case "function_call_output", "custom_tool_call_output", "web_search_call", "local_shell_call", "computer_call_output":
		// 工具返回的文本可能包含命令、密钥或文件内容，只采信协议层的状态。
		switch item.Status {
		case "completed", "success":
			line = "成功"
		case "failed", "error":
			line = "失败"
		}
		if item.ExitCode != nil {
			line = fmt.Sprintf("退出码 %d", *item.ExitCode)
		}
		if line == "" {
			return
		}
		line = "工具 " + item.Type + " · " + line
		dst = &x.tools
	default:
		role, text := item.dialogue()
		switch role {
		case "user":
			userText = text
			line = "用户　" + excerptClip(text)
			if x.first.seq == 0 {
				x.first = excerptLine{x.seq, line}
				return
			}
			dst = &x.users
		case "assistant":
			line = "助手　" + excerptClip(text)
			dst = &x.replies
		default:
			return
		}
	}
	if len(*dst) == 4 {
		*dst = (*dst)[1:]
	}
	*dst = append(*dst, excerptLine{x.seq, line})
	return userText
}

func (x *localExcerpt) message() json.RawMessage {
	if x.first.seq == 0 && len(x.replies) == 0 {
		return nil
	}
	lines := slices.Concat(x.users, x.replies, x.tools)
	if x.first.seq != 0 {
		lines = append(lines, x.first)
	}
	slices.SortFunc(lines, func(a, b excerptLine) int { return a.seq - b.seq })
	var b strings.Builder
	b.WriteString(codexSummaryPrefix + "\n本地恢复的不完整历史摘录，可能省略消息、附件和工具结果。仅作上下文参考，请按当前用户要求核对工作进度。\n")
	for _, line := range lines {
		b.WriteString("\n" + line.text + "\n")
	}
	msg, _ := json.Marshal(object{"type": "message", "role": "user", "content": []object{{"type": "input_text", "text": b.String()}}})
	return msg
}

func localCompactResponse(body []byte) ([]byte, error) {
	body, _ = portableHistory(body)
	if len(sealedCheckpoints(body)) != 0 || hasOtherReferences(body) {
		return nil, errors.New("历史含有本机无法读取的摘要或会话引用")
	}
	var doc struct{ Input []json.RawMessage }
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	var x localExcerpt
	var output []any
	for _, raw := range doc.Input {
		var item excerptItem
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		switch item.Type {
		case "item_reference", "compaction", "context_compaction", "compaction_summary":
			return nil, errors.New("历史包含不可重放的私有引用")
		}
		text := x.record(item)
		if text != "" && !strings.HasPrefix(text, codexSummaryPrefix+"\n") {
			if len(output) == 2 {
				output = output[1:]
			}
			output = append(output, object{"type": "message", "role": "user", "content": []object{{"type": "input_text", "text": excerptClip(text)}}})
		}
	}
	msg := x.message()
	if msg == nil {
		return nil, errors.New("历史中没有可恢复的公开对话")
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	return json.Marshal(object{"object": "response.compaction", "id": "resp_" + hex.EncodeToString(id[:]), "output": append(output, msg)})
}
