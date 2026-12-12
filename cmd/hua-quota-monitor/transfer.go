//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

func hasOtherReferences(body []byte) bool {
	var doc map[string]any
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	if d.Decode(&doc) != nil {
		return true
	}
	items, _ := doc["input"].([]any)
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		kind, _ := item["type"].(string)
		seal, _ := item["encrypted_content"].(string)
		if len(checkpointSeals([]checkpointItem{{Type: kind, Sealed: seal}})) != 0 {
			delete(item, "encrypted_content")
		}
	}
	bound := false
	_, err := scrubValue(doc, "", nil, &bound, 0, nil, false)
	return err != nil || bound
}

func (g *modelGateway) compressionSettings() (string, string) {
	if g.compression != nil {
		return g.compression()
	}
	return "smart", ""
}

// 摘要也是用户数据。取用时再按当前规则检查，避免绕过后来开启的脱敏选项。
func (g *modelGateway) restoreSummary(r *http.Request, body []byte, mask textMask, trace *routeEntry, remainingRefs *bool) ([]byte, bool, error) {
	if !mayHaveCheckpoint(body) || !g.canRecover() {
		return body, false, nil
	}
	var doc map[string]json.RawMessage
	var input []json.RawMessage
	if json.Unmarshal(body, &doc) != nil || json.Unmarshal(doc["input"], &input) != nil {
		return body, false, nil
	}
	changed := false
	local := false
	for i, item := range input {
		var cp checkpointItem
		if json.Unmarshal(item, &cp) != nil || len(checkpointSeals([]checkpointItem{cp})) == 0 {
			continue
		}
		var msg []byte
		var err error
		// 旧版已生成的加密缓存仍能续接，不再另发生成请求。
		msg, err = g.readSummary(cp.Sealed)
		if err != nil {
			return body, false, err
		}
		if msg == nil && g.canRecover() && len(sealedCheckpoints(body)) == 1 {
			msg, err = g.recoverMessage(r, cp.Sealed)
			if err != nil {
				return body, false, err
			}
			local = msg != nil
		}
		if msg == nil {
			return body, false, nil
		}
		var m summaryInput
		if json.Unmarshal(msg, &m) != nil || !m.summary() {
			return body, false, errors.New("摘要格式无效")
		}
		old := trace.Privacy
		checked, _, blocked, err := g.prepare(r, append(append([]byte(`{"input":[`), msg...), ']', '}'), mask, trace)
		if err != nil {
			return body, false, err
		}
		if old == "已替换" {
			trace.Privacy = old
		}
		var result struct{ Input []json.RawMessage }
		if blocked || json.Unmarshal(checked, &result) != nil || len(result.Input) != 1 {
			return body, false, errors.New("摘要内容检查失败")
		}
		input[i] = result.Input[0]
		changed = true
	}
	if !changed {
		return body, false, nil
	}
	doc["input"], _ = json.Marshal(input)
	raw, err := json.Marshal(doc)
	if err != nil {
		return body, false, err
	}
	// 去掉可省略的旧推理副本，其他私有引用仍须单独检查。
	out, _ := portableHistory(raw)
	var docCheck map[string]any
	d := json.NewDecoder(bytes.NewReader(out))
	d.UseNumber()
	if err := d.Decode(&docCheck); err != nil {
		return body, false, err
	}
	blocked := false
	if _, err := scrubValue(docCheck, "", nil, &blocked, 0, nil, false); err != nil {
		return body, false, err
	}
	if remainingRefs != nil {
		*remainingRefs = blocked
	} else if blocked {
		return body, false, nil
	}
	if local {
		if !g.canRecover() {
			return body, false, nil
		}
		trace.localHistory = true
	}
	return out, true, nil
}

// 只对生成前的明确密文错误重试。只读有限的错误前缀，其余原样交还客户端。
func refusedSeal(response *http.Response) bool {
	if response.StatusCode != 400 && response.StatusCode != 422 {
		return false
	}
	prefix, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	response.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(prefix), response.Body), response.Body}
	if err != nil {
		return false
	}
	var payload struct {
		Error struct{ Code, Type, Message string }
	}
	if json.Unmarshal(prefix, &payload) != nil {
		return false
	}
	e := payload.Error
	return e.Code == "invalid_encrypted_content" || e.Type == "invalid_encrypted_content" || e.Code == "invalid_encrypted_summary" || strings.Contains(strings.ToLower(e.Message), "could not decrypt the provided encrypted_content")
}

func checkpointResult(seals []string) []byte {
	var output []checkpointItem
	for _, seal := range seals {
		output = append(output, checkpointItem{Type: "compaction", Sealed: seal})
	}
	data, _ := json.Marshal(object{"output": output})
	return data
}

func (g *modelGateway) stillEligible(id string) bool {
	for _, candidate := range g.accounts() {
		if candidate.ID == id {
			return true
		}
	}
	return false
}

func (g *modelGateway) trackCheckpoint(body []byte, events *responseEvents, a routeAccount, trace *routeEntry) {
	seals := sealedOutputs(events.response)
	if len(seals) == 0 {
		seals = events.seals
	}
	if len(seals) > 0 {
		if err := g.rememberCheckpoints(checkpointResult(seals), a.ID); err != nil {
			trace.Strategy += " · 摘要归属保存失败"
			return
		}
		trace.Strategy += " · 原生压缩"
		return
	}
	old := sealedCheckpoints(body)
	if len(old) != 1 {
		return
	}
	cp, e := g.checkpointOwner(body)
	if e != nil || (cp.Account != "" && cp.Account != g.accountHash(a.ID)) {
		trace.Strategy += " · 摘要归属冲突"
		return
	}
	if cp.Account == "" {
		if e := g.rememberCheckpoints(checkpointResult(old), a.ID); e != nil {
			trace.Strategy += " · 摘要归属保存失败"
			return
		}
	}
}
