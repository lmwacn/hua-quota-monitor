//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

const gatewayAddress = "127.0.0.1:47831"
const gatewayBodyLimit = 16 << 20

type routeAccount struct {
	profile
	remaining  float64
	weight     int
	roundRobin bool
}

var errPrivacyModel = errors.New("本地隐私模型未就绪或推理失败，请检查模型安装；请求尚未发送")

type modelGateway struct {
	compactFails                  compactFails
	portQueue                     *rolloutQueue
	snapshot                      historySnapshot
	historyWarning                atomic.Bool
	history                       historyIndex
	compression                   func() (string, string)
	localReads                    sync.Mutex
	nativeAuthFile                string
	nativeEnabled                 func() bool
	nativeFailed                  func(int)
	stopping                      atomic.Bool
	verified                      func()
	publish                       func(routeEntry)
	modelConfig                   func() (string, string)
	modelSlot                     chan struct{}
	key, host, upstream, wordFile string
	automatic                     func() bool
	accounts                      func() []routeAccount
	client                        *http.Client
	slots                         chan struct{}

	mu             sync.Mutex
	sessions       map[string]gatewayRoute
	checkpoints    checkpointStore
	persistMu      sync.Mutex
	sessionFile    string
	cooldown       map[string]time.Time
	load           map[string]int
	scores         map[string]int
	lastWeights    map[string]int
	lastRoundRobin string
	turns          [64]sync.Mutex
}

func gatewayError(w http.ResponseWriter, status int, message string) {
	if rw, ok := w.(*routeWriter); ok {
		rw.failure = message
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": message}})
}

func (g *modelGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host != g.host || len(r.Header.Values("Origin")) != 0 {
		gatewayError(w, 403, "Tide 网关鉴权失败")
		return
	}
	native := strings.HasPrefix(r.URL.Path, nativePrefix+"/")
	if native {
		r = g.nativeRequest(w, r)
		if r == nil {
			return
		}
	} else if len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+g.key)) != 1 {
		gatewayError(w, 403, "Tide 网关鉴权失败")
		return
	}
	if !native && ((r.URL.Path != "/v1/responses" && r.URL.Path != "/v1/responses/compact") || r.URL.RawQuery != "" || r.Method != http.MethodPost) {
		gatewayError(w, 404, "仅支持 POST /v1/responses 和 /v1/responses/compact")
		return
	}
	start := time.Now()
	trace := routeEntry{ID: routeSequence.Add(1), Time: start.Format("15:04:05"), Status: "处理中", Strategy: "尚未分配", Privacy: "未检查"}
	recorded := &routeWriter{ResponseWriter: w}
	w = recorded
	defer func() {
		if trace.localHistory {
			trace.Strategy = "本地历史恢复 · " + trace.Strategy
		}
		trace.elapsed = time.Since(start)
		trace.Code = recorded.status
		trace.Failure = recorded.failure
		if trace.Code == 413 && trace.Failure == "" {
			trace.Failure = "上游拒绝了过大的请求"
		}
		trace.Duration = formatRouteDuration(trace.elapsed)
		trace.interrupted = trace.interrupted || r.Context().Err() != nil
		trace.Status = fmt.Sprintf("HTTP %d · %s", trace.Code, trace.Duration)
		if trace.interrupted {
			trace.Tokens = nil
			trace.Status = "已中断 · " + trace.Duration
		}
		if native && (trace.Code < 200 || trace.Code >= 300 || trace.interrupted) {
			code := trace.Code
			if code < 300 {
				code = 502
			}
			g.reportNativeFailure(code)
		}
		g.notifyRoute(trace)
	}()
	select {
	case g.slots <- struct{}{}:
		defer func() { <-g.slots }()
		if g.stopping.Load() {
			gatewayError(w, 503, "网关正在关闭，请稍后重试")
			return
		}
	default:
		gatewayError(w, 503, "网关繁忙，请稍后重试")
		return
	}
	limit := int64(standardBody)
	if native {
		limit = gatewayBounds.native
	}
	lease := requestLease{bounds: gatewayBounds}
	defer lease.release()
	raw, code, reason := lease.read(w, r, limit, &trace)
	if code != 0 {
		w.Header().Set("Connection", "close")
		gatewayError(w, code, reason)
		return
	}
	var meta struct{ Model string }
	if json.Unmarshal(raw, &meta) == nil {
		trace.Model = routeModel(meta.Model)
	}
	g.notifyRoute(trace)
	words, err := readGatewayWords(g.wordFile)
	if err != nil {
		trace.Privacy = "词表读取失败"
		gatewayError(w, 503, "请检查本机脱敏词表，请求尚未发送")
		return
	}
	var mask textMask
	if words != nil {
		mask = words
	}
	if g.automatic != nil && g.automatic() {
		mask = automaticMask{words}
	}
	if native {
		raw, err = expandHandoff(raw)
		if err != nil {
			gatewayError(w, 400, err.Error())
			return
		}
	}
	body, session, bound, err := g.prepare(r, raw, mask, &trace)
	if r.Context().Err() != nil {
		return
	}
	if errors.Is(err, errPrivacyModel) {
		trace.Privacy = "模型检查失败"
		gatewayError(w, 503, err.Error())
		return
	}
	if err != nil {
		gatewayError(w, 400, err.Error())
		return
	}
	unary := strings.HasSuffix(r.URL.Path, "/responses/compact")
	mode, model := g.compressionSettings()
	portable := false
	if native && mode != "native" {
		var trigger bool
		body, trigger, err = withoutCompactTrigger(body)
		if err != nil {
			gatewayError(w, 400, err.Error())
			return
		}
		portable = unary || trigger
	}
	if session != "" {
		bucket := &g.turns[sha256.Sum256([]byte(session))[0]%64]
		bucket.Lock()
		defer bucket.Unlock()
	}
	if portable {
		if model != "" && mode != "local" {
			trace.Model = routeModel(model)
		}
		key := ""
		if session != "" && trace.Model != "" && mode != "local" {
			key = trace.Model + "\x00" + session
		}
		held := g.compactFails.held(key)
		if mode == "local" || held {
			if held {
				trace.Strategy = "模型摘要连续失败，暂停调用"
			}
			if bound && mayHaveCheckpoint(body) {
				body, _, err = g.restoreSummary(r, body, mask, &trace, nil)
				if err != nil {
					recoveryError(w, err)
					return
				}
			}
			if !g.serveLocalCompact(w, r, body, &trace) {
				if held {
					gatewayError(w, 400, "模型摘要连续失败且无法本地摘录，请稍后重试或更换压缩模型")
				} else {
					gatewayError(w, 409, "缺少可摘录的对话或存在原账号专属引用，请关闭仅本地摘录或使用原生压缩")
				}
			}
			return
		}
		defer func() {
			if trace.compactStatus == http.StatusOK {
				g.compactFails.done(key)
			} else if trace.compactStatus != 0 && r.Context().Err() == nil {
				g.compactFails.failed(key, trace.compactStatus)
			}
		}()
		body, err = portableSummaryRequest(body, model)
	} else if unary {
		body, err = compactRequest(body)
	}
	if err != nil {
		gatewayError(w, 400, err.Error())
		return
	}
	g.forward(w, r, body, session, bound, &trace, mask, portable)
}

func (g *modelGateway) prepare(r *http.Request, raw []byte, mask textMask, trace *routeEntry) ([]byte, string, bool, error) {
	var scan privacyScan
	if g.modelConfig != nil {
		model, root := g.modelConfig()
		if model != "" {
			select {
			case g.modelSlot <- struct{}{}:
				defer func() { <-g.modelSlot }()
			case <-r.Context().Done():
				return nil, "", false, r.Context().Err()
			}
			fn, closeWorker, err := modelScan(r.Context(), root, model)
			if err != nil {
				return nil, "", false, errPrivacyModel
			}
			defer closeWorker()
			scan = func(value string) (string, error) {
				result, err := fn(value)
				if err == nil && result != value {
					trace.Privacy = "已替换"
				}
				return result, err
			}
		}
	}
	trace.Privacy = "未开启"
	if mask != nil || scan != nil {
		trace.Privacy = "未命中"
	}
	if mask != nil {
		mask = observedMask{mask, trace}
	}
	body, session, bound, err := prepareModelRequest(raw, mask, r.Header.Get("Session_id"), scan)
	if err != nil {
		trace.Privacy = "检查未完成"
	}
	return body, session, bound, err
}

func (g *modelGateway) availableCount(accounts []routeAccount) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	n := 0
	for _, a := range accounts {
		if !g.cooldown[a.ID].After(now) {
			n++
		}
	}
	return n
}

func (g *modelGateway) reserve(previous gatewayRoute, bound bool, tried map[string]bool) (routeAccount, string) {
	accounts := g.accounts()
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	oldID := ""
	if previous.Account != "" {
		for _, a := range accounts {
			if g.accountHash(a.ID) == previous.Account {
				oldID = a.ID
				break
			}
		}
	}
	sort.SliceStable(accounts, func(i, j int) bool {
		a, b := accounts[i], accounts[j]
		if (a.ID == oldID) != (b.ID == oldID) {
			return a.ID == oldID
		}
		if g.load[a.ID] != g.load[b.ID] {
			return g.load[a.ID] < g.load[b.ID]
		}
		return a.remaining > b.remaining
	})
	eligible := accounts[:0]
	for _, a := range accounts {
		if !tried[a.ID] && !g.cooldown[a.ID].After(now) && (!bound || oldID == a.ID) {
			eligible = append(eligible, a)
		}
	}
	if len(eligible) == 0 {
		if bound {
			return routeAccount{}, "原会话账号不可用"
		}
		return routeAccount{}, "无可用账号"
	}
	pick := eligible[0]
	strategy := "自动分配"
	if pick.weight == 0 {
		g.lastWeights = nil
	}
	if !pick.roundRobin {
		g.lastRoundRobin = ""
	}
	switch {
	case pick.ID == oldID:
		strategy = "沿用原会话"
	case pick.roundRobin:
		// 用稳定的账号标识确定轮次，避免实时负载和界面排序改变顺序。
		sort.Slice(eligible, func(i, j int) bool { return eligible[i].ID < eligible[j].ID })
		index := sort.Search(len(eligible), func(i int) bool { return eligible[i].ID > g.lastRoundRobin })
		pick = eligible[index%len(eligible)]
		g.lastRoundRobin = pick.ID
		strategy = "轮询"
	case pick.weight > 0:
		strategy = "按权重"
		// 只对新分配计权，已有会话继续使用原账号。
		weights := make(map[string]int, len(eligible))
		for _, a := range eligible {
			weights[a.ID] = a.weight
		}
		if !maps.Equal(weights, g.lastWeights) {
			g.scores = map[string]int{}
			g.lastWeights = weights
		}
		total := 0
		for _, a := range eligible {
			total += a.weight
			g.scores[a.ID] += a.weight
			if g.scores[a.ID] > g.scores[pick.ID] {
				pick = a
			}
		}
		g.scores[pick.ID] -= total
	}
	g.load[pick.ID]++
	return pick, strategy
}

func (g *modelGateway) forward(w http.ResponseWriter, r *http.Request, body []byte, session string, bound bool, trace *routeEntry, mask textMask, portable bool) {
	tried := map[string]bool{}
	previous := g.previousRoute(session)
	native := strings.HasPrefix(r.URL.Path, nativePrefix+"/")
	var owner gatewayRoute
	if native && bound {
		var err error
		owner, err = g.checkpointOwner(body)
		if err != nil {
			gatewayError(w, 409, "摘要归属冲突，请回原线路继续")
			return
		}
	}
	hasOwner := owner.Account != ""
	transferred := false
	replay := previous.Replay
	if hasOwner && previous.Account == "" {
		// 摘要归属比会话绑定保留更久，不能用它推断同一请求里其他私有引用的归属。
		body, _ = portableHistory(body)
		if hasOtherReferences(body) {
			trace.Strategy = "私有引用缺少会话绑定"
			gatewayError(w, 409, "仅能确认摘要归属，其他私有引用的会话绑定已失效，请恢复原线路")
			return
		}
		previous = owner
	} else if hasOwner && previous.Account != owner.Account {
		// 此时其他私有引用可能属于当前会话账号，不能整包交给摘要原账号。
		var private *bool
		if previous.Replay {
			private = &bound
		}
		next, ok, err := g.restoreSummary(r, body, mask, trace, private)
		if err != nil {
			recoveryError(w, err)
			return
		}
		if !ok {
			trace.Strategy = "会话与摘要归属冲突"
			gatewayError(w, 409, "会话与原生摘要归属不同，无法安全迁移，请恢复原线路")
			return
		}
		body, bound, transferred, replay = next, previous.Replay && bound, true, true
	}
	if native && bound && replay && !transferred && !hasOwner && len(sealedCheckpoints(body)) > 0 {
		// 已在该会话使用过重放时，不能把原始密文重新交给接手账号。
		next, ok, err := g.restoreSummary(r, body, mask, trace, &bound)
		if err != nil {
			recoveryError(w, err)
			return
		}
		if ok {
			body, transferred = next, true
		} else {
			gatewayError(w, 409, "无法核对本地压缩记录，请恢复原线路")
			return
		}
	}
	if native && bound && replay && !transferred {
		body, bound = portableHistory(body)
	}
	for r.Context().Err() == nil {
		a, strategy := g.reserve(previous, bound, tried)
		if a.ID == "" && bound && !replay && native {
			if portable, needsOwner := portableHistory(body); !needsOwner {
				body, bound, replay = portable, false, true
				a, strategy = g.reserve(previous, false, tried)
				if a.ID != "" {
					strategy = "续接历史 · " + strategy
				}
			}
		}
		if a.ID == "" && native && bound && !transferred {
			next, ok, err := g.restoreSummary(r, body, mask, trace, nil)
			if err != nil {
				recoveryError(w, err)
				return
			}
			if ok {
				body, bound, replay, transferred = next, false, true, true
				a, strategy = g.reserve(g.previousRoute(session), false, tried)
			}
		}
		// 接管前的原生会话没有网关绑定。不可重放的内容只走已验证的当前登录，
		// 仍须满足参与路由、额度及冷却条件，不能轮询其他账号。
		if a.ID == "" && native && bound && previous.Account == "" && len(tried) == 0 {
			if login, _ := r.Context().Value(nativeLoginKey{}).(string); login != "" {
				a, _ = g.reserve(gatewayRoute{Account: login}, true, tried)
				strategy = "原登录续接"
			}
		}
		switch {
		case transferred && trace.localHistory:
			strategy = "续接会话 · " + strategy
		case transferred:
			strategy = "跨账号摘要续接 · " + strategy
		case hasOwner:
			strategy = "摘要原账号 · " + strategy
		case native && hasPortableSummary(body):
			strategy = "文本摘要续接 · " + strategy
		}
		if portable {
			strategy = "生成文本摘要 · " + strategy
		}
		if len(tried) == 0 {
			trace.Strategy = strategy
		} else {
			trace.Strategy += " → " + strategy
		}
		if a.ID == "" {
			if portable && g.canRecover() && g.serveLocalCompact(w, r, body, trace) {
				return
			}
			if bound {
				if previous.Account == "" {
					trace.Strategy = "缺少原会话绑定"
					if native {
						gatewayError(w, 409, "缺少原账号绑定，当前登录账号不可用，请检查参与路由、登录和额度")
					} else {
						gatewayError(w, 409, "缺少原账号绑定，无法续接服务端引用或加密摘要，请回原线路继续")
					}
				} else {
					if hasOwner {
						gatewayError(w, 409, "加密摘要的原账号不可用，暂无可用的跨账号摘要，请恢复原账号参与路由")
					} else {
						gatewayError(w, 409, "原会话账号不可用，请检查参与路由、登录和额度")
					}
				}
			} else {
				gatewayError(w, 503, "暂无可用额度账号，请检查网关账号和额度")
			}
			return
		}
		tried[a.ID] = true
		retry := g.attempt(w, r, body, session, a, replay, trace, mask, portable, false)
		g.mu.Lock()
		g.load[a.ID]--
		g.mu.Unlock()
		if !retry {
			return
		}
	}
}

func (g *modelGateway) attempt(w http.ResponseWriter, r *http.Request, body []byte, session string, a routeAccount, replay bool, trace *routeEntry, mask textMask, portable, retried bool) bool {
	raw, err := readRegular(a.Path)
	if err != nil {
		return true
	}
	auth, err := decodeCredentials(raw)
	if err != nil || auth.ID != a.ID {
		return true
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, g.upstream, bytes.NewReader(body))
	if err != nil {
		gatewayError(w, 500, "网关上游地址无效")
		return false
	}
	req.Header.Set("Authorization", "Bearer "+auth.Token)
	req.Header.Set("ChatGPT-Account-Id", auth.ID)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if session != "" {
		req.Header.Set("Session_id", session)
	}
	name := a.Label
	if name == "" {
		name = a.Name
	}
	trace.Accounts = append(trace.Accounts, name)
	g.notifyRoute(*trace)
	if portable {
		trace.compactStatus = http.StatusBadGateway
	}
	response, err := g.client.Do(req)
	if err != nil {
		if portable && g.serveLocalCompact(w, r, body, trace) {
			return false
		}
		gatewayError(w, 502, "模型连接失败，请稍后重试")
		return false
	}
	defer response.Body.Close()
	if portable && response.StatusCode >= 400 {
		trace.compactStatus = response.StatusCode
	}
	trace.Accounts[len(trace.Accounts)-1] = fmt.Sprintf("%s (%d)", name, response.StatusCode)
	native := strings.HasPrefix(r.URL.Path, nativePrefix+"/")
	if native && !retried && refusedSeal(response) {
		next, ok, err := g.restoreSummary(r, body, mask, trace, nil)
		if err != nil {
			recoveryError(w, err)
			return false
		}
		label := "改用跨账号摘要重试"
		if trace.localHistory {
			label = "改用本地摘录重试"
		}
		if !ok {
			next, _ = portableHistory(body)
			label = "移除可省略的密文后重试"
		}
		if !bytes.Equal(next, body) && g.stillEligible(a.ID) {
			response.Body.Close()
			trace.Strategy += " → " + label
			return g.attempt(w, r, next, session, a, true, trace, mask, portable, true)
		}
	}
	if response.StatusCode == 401 {
		g.backoff(a.ID, time.Minute)
		return true
	}
	if portable && response.StatusCode >= 400 && response.StatusCode != 429 && g.serveLocalCompact(w, r, body, trace) {
		return false
	}
	if response.StatusCode == 429 {
		// 仅额度耗尽允许换账号；一般频率限制按上游指示返回。
		data, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
		if err != nil {
			gatewayError(w, 502, "无法读取上游限额响应")
			return false
		}
		var limit struct {
			Error struct {
				Type, Code string
				ResetsAt   int64 `json:"resets_at"`
			}
		}
		if json.Unmarshal(data, &limit) == nil && (limit.Error.Type == "usage_limit_reached" || limit.Error.Code == "insufficient_quota") {
			delay := time.Until(time.Unix(limit.Error.ResetsAt, 0))
			if delay <= 0 {
				delay = time.Minute
			}
			g.backoff(a.ID, delay)
			if portable && g.serveLocalCompact(w, r, body, trace) {
				return false
			}
			return true
		}
		if portable && g.serveLocalCompact(w, r, body, trace) {
			return false
		}
		w.Header().Set("Retry-After", response.Header.Get("Retry-After"))
		gatewayError(w, 429, "上游暂时限流，请稍后重试")
		return false
	}
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		gatewayError(w, 502, "模型接口返回了重定向")
		return false
	}
	success := response.StatusCode >= 200 && response.StatusCode < 300
	compact := portable || strings.HasSuffix(r.URL.Path, "/responses/compact")
	if compact && success {
		decode := compactResponse
		if portable {
			decode = portableSummaryResponse
		}
		result, err := decode(response.Body, body, trace)
		if err != nil {
			if portable && g.canRecover() && r.Context().Err() == nil && g.serveLocalCompact(w, r, body, trace) {
				return false
			}
			gatewayError(w, 502, "上游未返回完整的压缩结果")
			return false
		}
		if portable && streamCompact(r) {
			result, err = compactEvents(result)
			if err != nil {
				if g.serveLocalCompact(w, r, body, trace) {
					return false
				}
				gatewayError(w, 502, "压缩结果无效")
				return false
			}
			if err := g.portQueue.mark(r); err != nil {
				trace.Strategy += " · 未登记直连转换"
			}
			response.Header.Set("Content-Type", "text/event-stream")
		} else {
			response.Header.Set("Content-Type", "application/json")
		}
		if portable {
			trace.compactStatus = http.StatusOK
		}
		if native && !portable && g.rememberCheckpoints(result, a.ID) != nil {
			trace.Strategy += " · 摘要归属保存失败"
		}
		response.Body = io.NopCloser(bytes.NewReader(result))
	}
	w.Header().Set("Content-Type", response.Header.Get("Content-Type"))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(response.StatusCode)
	measure := success && !compact
	var events responseEvents
	stream := http.NewResponseController(w)
	buf := make([]byte, 32<<10)
	for {
		n, err := response.Body.Read(buf)
		if n > 0 {
			if measure {
				events.feed(buf[:n])
			}
			if written, e := w.Write(buf[:n]); e != nil || written != n {
				trace.interrupted = true
				break
			}
			if e := stream.Flush(); e != nil {
				trace.interrupted = true
				break
			}
		}
		if err != nil {
			trace.interrupted = err != io.EOF
			break
		}
	}
	if !success || trace.interrupted || r.Context().Err() != nil {
		return false
	}
	// 原生响应可能在 HTTP 200 后返回失败事件，不能把试探账号写成会话归属。
	if measure {
		if !events.completed() {
			if native {
				trace.interrupted = true
			}
		} else {
			trace.Tokens = events.tokens()
			if native {
				g.trackCheckpoint(body, &events, a, trace)
			}
			if g.verified != nil && native {
				g.verified()
			}
		}
	}
	if !trace.interrupted && session != "" {
		if err := g.rememberSession(session, a.ID, replay); err != nil {
			trace.Strategy += " · 会话绑定未能保存"
		}
	}
	return false
}

func (g *modelGateway) backoff(id string, delay time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cooldown[id] = time.Now().Add(delay)
}

func readGatewayWords(path string) (*strings.Replacer, error) {
	f, err := openNoFollow(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("词表须为普通文本文件")
	}
	raw, err := io.ReadAll(io.LimitReader(f, (64<<10)+1))
	if err != nil || len(raw) > 64<<10 || !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return nil, errors.New("词表须为不超过 64 KiB 的 UTF-8 文本")
	}
	var words []string
	for _, line := range strings.FieldsFunc(strings.TrimPrefix(string(raw), "\ufeff"), func(r rune) bool { return r == '\r' || r == '\n' }) {
		if word := strings.TrimSpace(line); word != "" {
			words = append(words, word)
		}
	}
	sort.SliceStable(words, func(i, j int) bool { return len(words[i]) > len(words[j]) })
	var pairs []string
	for _, word := range words {
		pairs = append(pairs, word, "[REDACTED]")
	}
	if len(pairs) == 0 {
		return nil, nil
	}
	return strings.NewReplacer(pairs...), nil
}
