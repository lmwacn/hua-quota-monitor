//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

type textMask interface{ Replace(string) string }

type observedMask struct {
	mask  textMask
	trace *routeEntry
}

func (m observedMask) Replace(text string) string {
	result := m.mask.Replace(text)
	if result != text {
		m.trace.Privacy = "已替换"
	}
	return result
}

type automaticMask struct{ custom *strings.Replacer }

var credentialPattern = regexp.MustCompile(`(?i)-----BEGIN ([A-Z0-9 ]+ )?PRIVATE KEY-----[\s\S]*?-----END ([A-Z0-9 ]+ )?PRIVATE KEY-----|\b(sk-[a-z0-9_-]{16,}|gh[pousr]_[a-z0-9]{20,}|github_pat_[a-z0-9_]{20,}|xox[baprs]-[a-z0-9-]{16,})|\bBearer[ \t]+[a-z0-9._~+/=-]{12,}|[a-z0-9.!#$%&'*+/=?^_{}|~-]+@[a-z0-9-]+(\.[a-z0-9-]+)+`)

func (m automaticMask) Replace(text string) string {
	text = credentialPattern.ReplaceAllString(text, "[REDACTED]")
	if m.custom != nil {
		text = m.custom.Replace(text)
	}
	return text
}

type privacyScan func(string) (string, error)

func prepareModelRequest(raw []byte, words textMask, session string, detectors ...privacyScan) ([]byte, string, bool, error) {
	var doc map[string]any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if !utf8.Valid(raw) || !json.Valid(raw) || d.Decode(&doc) != nil || doc == nil {
		return nil, "", false, errors.New("请求必须是有效的 JSON 对象")
	}
	if session == "" {
		session, _ = doc["prompt_cache_key"].(string)
	}
	if session != "" {
		// 自定义会话标识可能含业务信息，上游只需要稳定的标识。
		sum := sha256.Sum256([]byte(session))
		session = fmt.Sprintf("%x-%x-%x-%x-%x", sum[:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
	}
	if _, ok := doc["prompt_cache_key"]; ok {
		doc["prompt_cache_key"] = session
	}
	doc["store"] = false
	bound := false
	var scan privacyScan
	if len(detectors) > 0 {
		scan = detectors[0]
	}
	if _, err := scrubValue(doc, "", words, &bound, 0, scan, false); err != nil {
		return nil, "", false, err
	}
	body, err := json.Marshal(doc)
	return body, session, bound, err
}

func scrubValue(v any, key string, words textMask, bound *bool, depth int, scan privacyScan, embedded bool) (any, error) {
	if depth > 128 {
		return nil, errors.New("请求结构过深")
	}
	switch val := v.(type) {
	case map[string]any:
		kind, _ := val["type"].(string)
		if kind == "item_reference" || (key == "conversation" && depth == 1) {
			*bound = true
		}
		if (words != nil || scan != nil) && (kind == "input_image" || kind == "input_file" || kind == "input_audio") {
			return nil, errors.New("脱敏已开启，附件内容无法检查，请改发文本")
		}
		for k, item := range val {
			if words != nil && words.Replace(k) != k {
				return nil, errors.New("字段名命中脱敏词，请在本机改名后重试")
			}
			next, err := scrubValue(item, k, words, bound, depth+1, scan, embedded)
			if err != nil {
				return nil, err
			}
			val[k] = next
		}
	case []any:
		for i, item := range val {
			next, err := scrubValue(item, key, words, bound, depth+1, scan, embedded)
			if err != nil {
				return nil, err
			}
			val[i] = next
		}
	case string:
		switch key {
		case "previous_response_id", "encrypted_content", "encrypted_function_args", "file_id", "conversation", "container_id":
			if val != "" {
				*bound = true
			}
		}
		if words == nil && scan == nil {
			return val, nil
		}
		if key == "arguments" || key == "output" || key == "text" {
			trim := strings.TrimSpace(val)
			if strings.HasPrefix(trim, "{") || strings.HasPrefix(trim, "[") {
				var nested any
				d := json.NewDecoder(strings.NewReader(trim))
				d.UseNumber()
				if json.Valid([]byte(trim)) && d.Decode(&nested) == nil {
					before, err := json.Marshal(nested)
					if err != nil {
						return nil, err
					}
					result, err := scrubValue(nested, "", words, bound, depth+1, scan, true)
					if err != nil {
						return nil, err
					}
					// 仅重编码命中的内嵌 JSON，保存其余文本格式。
					after, err := json.Marshal(result)
					if err != nil {
						return nil, err
					}
					if !bytes.Equal(before, after) {
						return string(after), nil
					}
					if scan != nil {
						return val, nil
					}
				}
			}
		}
		next := val
		if words != nil {
			next = words.Replace(val)
		}
		scanValue := embedded
		switch key {
		case "text", "input", "instructions", "output", "arguments", "description", "content", "summary":
			scanValue = true
		}
		if scan != nil && scanValue {
			redacted, err := scan(next)
			if err != nil {
				return nil, errPrivacyModel
			}
			next = redacted
		}
		if next != val {
			switch key {
			case "model", "type", "name", "id", "call_id", "role", "previous_response_id", "encrypted_content", "encrypted_function_args", "file_id":
				return nil, errors.New("协议标识命中脱敏词，请调整词表或输入")
			}
		}
		return next, nil
	}
	return v, nil
}

// 只重放已经脱敏的完整历史。模型的推理密文和有明文副本的输出不随账号迁移，
// 压缩检查点、子任务密文、文件和服务端 ID 仍要求原账号。
func portableHistory(body []byte) ([]byte, bool) {
	if !bytes.Contains(body, []byte(`"encrypted_content"`)) {
		return body, true
	}
	var doc map[string]any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if decoder.Decode(&doc) != nil {
		return body, true
	}
	items, ok := doc["input"].([]any)
	if !ok {
		return body, true
	}
	kept := items[:0]
	changed, hasMessage := false, false
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		kind, _ := item["type"].(string)
		role, _ := item["role"].(string)
		hasText := false
		switch content := item["content"].(type) {
		case string:
			hasText = strings.TrimSpace(content) != ""
		case []any:
			for _, part := range content {
				field, _ := part.(map[string]any)
				if text, _ := field["text"].(string); strings.TrimSpace(text) != "" {
					hasText = true
					break
				}
			}
		}
		if role == "user" && (kind == "message" || kind == "") && hasText {
			hasMessage = true
		}
		if seal, _ := item["encrypted_content"].(string); seal != "" {
			switch kind {
			case "reasoning":
				changed = true
				continue
			case "message":
				if hasText {
					delete(item, "encrypted_content")
					changed = true
				}
			case "function_call", "custom_tool_call", "web_search_call":
				args, _ := item["arguments"].(string)
				input, _ := item["input"].(string)
				action, _ := item["action"].(map[string]any)
				if (kind == "function_call" && args != "") || (kind == "custom_tool_call" && input != "") || (kind == "web_search_call" && len(action) != 0) {
					delete(item, "encrypted_content")
					changed = true
				}
			}
		}
		kept = append(kept, raw)
	}
	if !changed || !hasMessage {
		return body, true
	}
	doc["input"] = kept
	bound := false
	if _, err := scrubValue(doc, "", nil, &bound, 0, nil, false); err != nil {
		return body, true
	}
	out, err := json.Marshal(doc)
	if err != nil {
		return body, true
	}
	return out, bound
}
