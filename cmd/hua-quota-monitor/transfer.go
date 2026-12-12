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
	"strings"
	"time"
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

func (g *modelGateway) canSummarize() bool {
	return g.summaryEnabled != nil && g.summaryEnabled()
}

// 摘要也是用户数据。取用时再按当前规则检查，避免绕过后来开启的脱敏选项。
func (g *modelGateway) restoreSummary(r *http.Request, body []byte, mask textMask, trace *routeEntry, remainingRefs *bool) ([]byte, bool, error) {
	if !mayHaveCheckpoint(body) || (!g.canSummarize() && !g.canRecover()) {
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
		if g.canSummarize() {
			msg, err = g.readSummary(cp.Sealed)
			if err != nil {
				return body, false, err
			}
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

// 流式原生压缩必须把原始密文交给 Codex，确保退出网关后仍可直连。
// 单独让生成它的账号提取文本摘要，不发送其他会话内容或再次执行工具。
func (g *modelGateway) backupSummary(parent *http.Request, a routeAccount, seal, model string) {
	if model == "" || !g.canSummarize() {
		return
	}
	if cached, err := g.readSummary(seal); err != nil || cached != nil {
		return
	}
	select {
	case g.slots <- struct{}{}:
	default:
		return
	}
	if g.stopping.Load() {
		<-g.slots
		return
	}
	key := g.checkpointHash(seal)
	g.mu.Lock()
	if g.summaryJobs == nil {
		g.summaryJobs = make(map[string]time.Time)
	}
	now := time.Now()
	for k, until := range g.summaryJobs {
		if !until.After(now) {
			delete(g.summaryJobs, k)
		}
	}
	if _, ok := g.summaryJobs[key]; ok {
		g.mu.Unlock()
		<-g.slots
		return
	}
	// 含九十秒超时的在途任务和刚失败的任务，避免每个请求重复消耗额度。
	g.summaryJobs[key] = now.Add(10 * time.Minute)
	g.mu.Unlock()
	headers := parent.Header.Clone()
	go func() {
		defer func() { <-g.slots }()
		start := time.Now()
		trace := routeEntry{ID: routeSequence.Add(1), Time: start.Format("15:04:05"), Model: model, Strategy: "生成跨账号摘要", Privacy: "仅提交原生摘要", Status: "处理中", Accounts: []string{a.Label}}
		if a.Label == "" {
			trace.Accounts[0] = a.Name
		}
		trace.Code = 502
		trace.Failure = "未能生成跨账号摘要，原生摘要仍可用"
		defer func() {
			trace.elapsed = time.Since(start)
			trace.Duration = formatRouteDuration(trace.elapsed)
			trace.Status = fmt.Sprintf("HTTP %d · %s", trace.Code, trace.Duration)
			g.notifyRoute(trace)
		}()
		if !g.canSummarize() || !g.stillEligible(a.ID) {
			trace.Failure = "摘要任务已取消"
			return
		}
		g.notifyRoute(trace)
		input, _ := json.Marshal(object{"model": model, "input": []checkpointItem{{Type: "compaction", Sealed: seal}}})
		body, err := portableSummaryRequest(input)
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.upstream, bytes.NewReader(body))
		if err != nil {
			return
		}
		req.Header = headers
		req.Header.Del("Session_id")
		resp, err := g.client.Do(req)
		if err != nil {
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			trace.Code = resp.StatusCode
			return
		}
		data, err := portableSummaryResponse(resp.Body, body, &trace)
		if err != nil {
			return
		}
		var doc struct{ Output []json.RawMessage }
		if json.Unmarshal(data, &doc) != nil || len(doc.Output) != 1 {
			return
		}
		if !g.canSummarize() || g.saveSummary(seal, a.ID, doc.Output[0]) != nil {
			trace.Failure = "跨账号摘要未保存"
			return
		}
		trace.Code = 200
		trace.Failure = ""
	}()
}

func (g *modelGateway) stillEligible(id string) bool {
	for _, candidate := range g.accounts() {
		if candidate.ID == id {
			return true
		}
	}
	return false
}

func (g *modelGateway) trackCheckpoint(req *http.Request, body []byte, events *responseEvents, a routeAccount, trace *routeEntry) {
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
		g.backupSummary(req, a, seals[len(seals)-1], trace.Model)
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
	g.backupSummary(req, a, old[0], trace.Model)
}
