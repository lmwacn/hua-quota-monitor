//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"time"
)

// ChatGPT 账号通过固定的 Responses 接口压缩，触发项只追加在脱敏后的输入中。
func compactRequest(body []byte) ([]byte, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	var items []json.RawMessage
	if json.Unmarshal(doc["input"], &items) != nil || len(items) == 0 {
		return nil, errors.New("压缩请求需要非空 input 数组")
	}
	items = append(items, json.RawMessage(`{"type":"compaction_trigger"}`))
	input, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	doc["input"] = input
	doc["stream"] = json.RawMessage("true")
	return json.Marshal(doc)
}

// 仅保留当前 SSE 行和完成事件，超长事件不影响普通请求的流式转发。
type responseEvents struct {
	first, last, received time.Time
	line                  []byte
	response              json.RawMessage
	invalid               bool
	seals                 []string
}

func (s *responseEvents) feed(chunk []byte) {
	s.received = time.Now()
	for len(chunk) > 0 && !s.invalid {
		part, rest, end := bytes.Cut(chunk, []byte{'\n'})
		if len(s.line)+len(part) > gatewayBodyLimit {
			s.invalid = true
			return
		}
		s.line = append(s.line, part...)
		if end {
			s.readLine()
		}
		chunk = rest
	}
}

func (s *responseEvents) readLine() {
	line, ok := bytes.CutPrefix(s.line, []byte("data:"))
	s.line = s.line[:0]
	if !ok {
		return
	}
	line = bytes.TrimSpace(line)
	if bytes.Equal(line, []byte("[DONE]")) {
		return
	}
	var event struct {
		Type     string
		Delta    json.RawMessage
		Item     json.RawMessage
		Response json.RawMessage
	}
	if json.Unmarshal(line, &event) != nil {
		s.invalid = true
		return
	}
	switch event.Type {
	case "response.output_text.delta", "response.function_call_arguments.delta", "response.custom_tool_call_input.delta", "response.refusal.delta":
		if len(event.Delta) > 2 && event.Delta[0] == '"' {
			if s.first.IsZero() {
				s.first = s.received
			}
			s.last = s.received
		}
	case "response.output_item.done":
		if mayHaveCheckpoint(event.Item) {
			var cp checkpointItem
			if json.Unmarshal(event.Item, &cp) == nil {
				s.seals = append(s.seals, checkpointSeals([]checkpointItem{cp})...)
			}
		}
	case "response.completed":
		s.response = event.Response
	case "response.failed", "response.incomplete", "error":
		s.invalid = true
	}
}

func (s *responseEvents) completed() bool {
	if len(s.line) > 0 {
		s.readLine()
	}
	var response struct{ ID, Status string }
	return !s.invalid && json.Unmarshal(s.response, &response) == nil && response.ID != "" && response.Status == "completed"
}

func compactResponse(stream io.Reader, body []byte, trace *routeEntry) ([]byte, error) {
	var events responseEvents
	buf := make([]byte, 32<<10)
	for {
		n, err := stream.Read(buf)
		events.feed(buf[:n])
		if err == io.EOF || events.invalid {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if !events.completed() {
		return nil, errors.New("压缩流未完成")
	}
	var request struct{ Input []json.RawMessage }
	if err := json.Unmarshal(body, &request); err != nil {
		return nil, err
	}
	var response struct {
		ID      string            `json:"id"`
		Object  string            `json:"object"`
		Created json.RawMessage   `json:"created_at,omitempty"`
		Output  []json.RawMessage `json:"output"`
		Usage   json.RawMessage   `json:"usage,omitempty"`
	}
	if err := json.Unmarshal(events.response, &response); err != nil {
		return nil, err
	}
	var output []json.RawMessage
	for _, raw := range request.Input {
		var msg struct{ Role, Type string }
		if json.Unmarshal(raw, &msg) == nil && msg.Role == "user" && (msg.Type == "" || msg.Type == "message") {
			output = append(output, raw)
		}
	}
	kept := len(output)
	for _, raw := range response.Output {
		var item struct {
			Type   string
			Sealed string `json:"encrypted_content"`
		}
		if json.Unmarshal(raw, &item) == nil && item.Type == "compaction" && item.Sealed != "" {
			output = append(output, raw)
		}
	}
	if len(output) == kept {
		return nil, errors.New("缺少加密的压缩结果")
	}
	response.Object = "response.compaction"
	response.Output = output
	trace.Tokens = events.tokens()
	return json.Marshal(response)
}
