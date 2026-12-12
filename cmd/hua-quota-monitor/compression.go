//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/lmwacn/codex-tide/internal/magpie/codexsummary"
)

// Codex v2 只持久化一个 compaction 项。此标记是文本封装，不是加密。
const codexSummaryPrefix = codexsummary.Prefix
const tideSummaryMark = "tide1:"
const maxHandoff = 256 << 10

func streamCompact(r *http.Request) bool { return !strings.HasSuffix(r.URL.Path, "/responses/compact") }

func handoffMessage(text string) json.RawMessage {
	msg, _ := json.Marshal(codexsummary.UserMessage(codexSummaryPrefix + "\n" + text))
	return msg
}

func decodeHandoff(seal string) (json.RawMessage, error) {
	text, ok := strings.CutPrefix(seal, tideSummaryMark)
	if !ok || len(text) > base64.StdEncoding.EncodedLen(maxHandoff*6+1024) {
		return nil, errors.New("Tide 摘要格式无效")
	}
	summary, _, valid := codexsummary.Summary(codexsummary.Mark + text)
	b := strings.TrimRight(summary, " ")
	if !valid || !utf8.ValidString(b) || len(b) > maxHandoff || strings.TrimSpace(b) == "" {
		return nil, errors.New("Tide 摘要损坏，未转发")
	}
	return handoffMessage(b), nil
}

// 先展开再做脱敏和归属检查，切回原生模式也要能读此前生成的摘要。
func expandHandoff(raw []byte) ([]byte, error) {
	if !bytes.Contains(raw, []byte(tideSummaryMark)) {
		return raw, nil
	}
	var doc map[string]json.RawMessage
	var input []json.RawMessage
	if json.Unmarshal(raw, &doc) != nil || json.Unmarshal(doc["input"], &input) != nil {
		return raw, nil
	}
	changed := false
	for i, v := range input {
		var cp checkpointItem
		if json.Unmarshal(v, &cp) != nil || cp.Type != "compaction" || !strings.HasPrefix(cp.Sealed, tideSummaryMark) {
			continue
		}
		msg, err := decodeHandoff(cp.Sealed)
		if err != nil {
			return nil, err
		}
		input[i] = msg
		changed = true
	}
	if !changed {
		return raw, nil
	}
	doc["input"], _ = json.Marshal(input)
	return json.Marshal(doc)
}

func withoutCompactTrigger(body []byte) ([]byte, bool, error) {
	if !bytes.Contains(body, []byte("compaction_trigger")) {
		return body, false, nil
	}
	var doc map[string]json.RawMessage
	var items []json.RawMessage
	if json.Unmarshal(body, &doc) != nil || json.Unmarshal(doc["input"], &items) != nil {
		return body, false, nil
	}
	for i, item := range items {
		var v struct{ Type string }
		if json.Unmarshal(item, &v) != nil || v.Type != "compaction_trigger" {
			continue
		}
		if i == 0 || i != len(items)-1 {
			return nil, false, errors.New("压缩标记必须位于对话末尾")
		}
		doc["input"], _ = json.Marshal(items[:i])
		out, err := json.Marshal(doc)
		return out, true, err
	}
	return body, false, nil
}

func compactEvents(data []byte) ([]byte, error) {
	var res struct {
		ID     string
		Usage  json.RawMessage
		Output []summaryInput
	}
	bad := errors.New("摘要输出格式错误")
	if json.Unmarshal(data, &res) != nil || len(res.Output) == 0 || res.ID == "" {
		return nil, bad
	}
	last := res.Output[len(res.Output)-1]
	var parts []struct{ Text string }
	if !last.summary() || json.Unmarshal(last.Content, &parts) != nil || len(parts) != 1 {
		return nil, bad
	}
	text := strings.TrimPrefix(parts[0].Text, codexSummaryPrefix+"\n")
	if len(text) > maxHandoff || strings.TrimSpace(text) == "" {
		return nil, bad
	}
	// 预留转换后的 JSON 长度，保证已关闭分卷的后续记录偏移不变。
	if n := (len(handoffMessage(text))+3)/4*3 - len(text); n > 0 {
		text += strings.Repeat(" ", n)
	}
	item := object{"type": "compaction", "id": "cmp_" + strings.TrimPrefix(res.ID, "resp_"), "encrypted_content": tideSummaryMark + strings.TrimPrefix(codexsummary.Encrypted(text), codexsummary.Mark)}
	done := object{"id": res.ID, "object": "response", "status": "completed", "output": []object{item}}
	if len(res.Usage) > 0 {
		done["usage"] = res.Usage
	}
	var buf bytes.Buffer
	for _, ev := range []object{
		{"type": "response.created", "response": object{"id": res.ID, "object": "response", "status": "in_progress", "output": []object{}}},
		{"type": "response.output_item.added", "output_index": 0, "item": item},
		{"type": "response.output_item.done", "output_index": 0, "item": item},
		{"type": "response.completed", "response": done},
	} {
		b, err := json.Marshal(ev)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&buf, "data: %s\n\n", b)
	}
	return buf.Bytes(), nil
}

func (g *modelGateway) serveLocalCompact(w http.ResponseWriter, r *http.Request, body []byte, trace *routeEntry) bool {
	if r.Context().Err() != nil {
		return false
	}
	data, err := localCompactResponse(body)
	if err != nil {
		return false
	}
	if streamCompact(r) {
		data, err = compactEvents(data)
		if err != nil {
			return false
		}
		if err := g.portQueue.mark(r); err != nil {
			trace.Strategy += " · 未登记直连转换"
		}
		w.Header().Set("Content-Type", "text/event-stream")
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	if trace.Strategy != "" {
		trace.Strategy += " → "
	}
	trace.Strategy += "本地摘录压缩"
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	if _, err = w.Write(data); err != nil {
		trace.interrupted = true
	}
	return true
}
