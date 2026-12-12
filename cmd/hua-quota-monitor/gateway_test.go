//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testGateway(t *testing.T, upstream http.HandlerFunc) *modelGateway {
	t.Helper()
	dir := t.TempDir()
	back := httptest.NewServer(upstream)
	t.Cleanup(back.Close)
	words := filepath.Join(dir, "words")
	if err := os.WriteFile(words, []byte("内部项目\n项目\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var accounts []routeAccount
	for i, id := range []string{"alpha", "beta"} {
		path := filepath.Join(dir, id)
		if err := os.WriteFile(path, []byte(fmt.Sprintf(`{"tokens":{"access_token":"fake-%s","account_id":"%s"}}`, id, id)), 0600); err != nil {
			t.Fatal(err)
		}
		accounts = append(accounts, routeAccount{profile: profile{ID: id, Path: path}, remaining: float64(90 - i*10)})
	}
	return &modelGateway{key: "test-only", host: gatewayAddress, upstream: back.URL, wordFile: words,
		client: back.Client(), accounts: func() []routeAccount { return append([]routeAccount(nil), accounts...) },
		slots: make(chan struct{}, 8), sessions: map[string]gatewayRoute{}, load: map[string]int{}, cooldown: map[string]time.Time{}}
}

func callGateway(g *modelGateway, body string, amend func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "http://"+g.host+"/v1/responses", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-only")
	req.Header.Set("Session_id", "local-session")
	if amend != nil {
		amend(req)
	}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req)
	return w
}

func TestGatewayRoutesAndRedacts(t *testing.T) {
	var seen []string
	g := testGateway(t, func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("ChatGPT-Account-Id")
		if r.Header.Get("Authorization") != "Bearer fake-"+id || r.Header.Get("Cookie") != "" || r.Header.Get("Session_id") == "local-session" {
			t.Error("上游身份或请求头错误")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || bytes.Contains(body, []byte("项目")) || !bytes.Contains(body, []byte("[REDACTED]")) {
			t.Error("请求未正确脱敏")
		}
		seen = append(seen, id)
		if id == "alpha" {
			w.WriteHeader(429)
			fmt.Fprint(w, `{"error":{"type":"usage_limit_reached"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: ok\n\n")
	})
	body := `{"input":"内部项目","instructions":"项目","tools":[{"description":"内部项目"}],"store":true}`
	for i := 0; i < 2; i++ {
		got := callGateway(g, body, func(r *http.Request) { r.Header.Set("Cookie", "private") })
		if got.Code != 200 || got.Body.String() != "data: ok\n\n" {
			t.Fatalf("响应 %d", got.Code)
		}
	}
	if strings.Join(seen, ",") != "alpha,beta,beta" {
		t.Fatalf("路由顺序 %v", seen)
	}
	g.backoff("beta", time.Minute)
	if got := callGateway(g, `{"previous_response_id":"priv","input":"内部项目"}`, nil); got.Code != 409 || len(seen) != 3 {
		t.Fatal("续接请求越过了原账号")
	}
}

func TestGatewayStopsBeforeForwarding(t *testing.T) {
	calls := 0
	g := testGateway(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(429)
		fmt.Fprint(w, `{"error":{"type":"rate_limit_error"}}`)
	})
	for _, test := range []struct {
		body   string
		change func(*http.Request)
		code   int
	}{
		{`{}`, func(r *http.Request) { r.Header.Del("Authorization") }, 403},
		{`{}`, func(r *http.Request) { r.Host = "other.local" }, 403},
		{`{}`, func(r *http.Request) { r.Header.Set("Origin", "https://example.com") }, 403},
		{`{"input":[{"type":"input_image"}]}`, nil, 400},
		{`{"model":"内部项目"}`, nil, 400},
		{`{"previous_response_id":"old"}`, nil, 409},
		{`{}`, func(r *http.Request) { r.URL.Path = "/v1/other" }, 404},
	} {
		if got := callGateway(g, test.body, test.change); got.Code != test.code {
			t.Fatalf("got %d want %d", got.Code, test.code)
		}
	}
	if calls != 0 {
		t.Fatal("被拒绝的请求抵达上游")
	}
	if got := callGateway(g, "{}", nil); got.Code != 429 || calls != 1 {
		t.Fatal("临时限流重复发送")
	}
	if err := os.Remove(g.wordFile); err != nil {
		t.Fatal(err)
	}
	if got := callGateway(g, "{}", nil); got.Code != 503 || calls != 1 {
		t.Fatal("词表无法读取时仍转发")
	}
}

func TestGatewayNestedJSON(t *testing.T) {
	data, _, _, err := prepareModelRequest([]byte(`{"input":[{"arguments":"{\"text\":\"\\u9879\\u76ee\"}"}],"number":9007199254740993}`), strings.NewReplacer("项目", "[REDACTED]"), "")
	if err != nil || !bytes.Contains(data, []byte("[REDACTED]")) || !bytes.Contains(data, []byte("9007199254740993")) {
		t.Fatalf("脱敏后的 JSON：%s %v", data, err)
	}
}

// 用独立 CODEX_HOME 和模拟模型验证本机安装的 Codex 客户端。普通 CI 不依赖 Codex。
func TestGatewayCodexClient(t *testing.T) {
	t.Run("profile", func(t *testing.T) { testCodexClient(t, false) })
	t.Run("default", func(t *testing.T) { testCodexClient(t, true) })
}

type testModelTransport struct{ http.RoundTripper }

func (t testModelTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host == "chatgpt.com" {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"models":[]}`)), Request: r}, nil
	}
	return t.RoundTripper.RoundTrip(r)
}

func testCodexClient(t *testing.T, managed bool) {
	binary := os.Getenv("TIDE_TEST_CODEX")
	if binary == "" {
		t.Skip("set TIDE_TEST_CODEX to run the Codex integration")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("CODEX_HOME", dir)
	var mu sync.Mutex
	passed, verified := false, false
	g := testGateway(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		passed = r.Header.Get("X-Tide-Source") == "" && bytes.Contains(body, []byte("[REDACTED]")) && !bytes.Contains(body, []byte("内部项目")) && r.Header.Get("Authorization") == "Bearer fake-alpha"
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		item := map[string]any{"type": "message", "id": "msg_demo", "role": "assistant", "content": []map[string]string{{"type": "output_text", "text": "TIDE_OK"}}}
		for _, ev := range []map[string]any{
			{"type": "response.created", "response": map[string]any{"id": "resp_demo", "status": "in_progress"}},
			{"type": "response.output_item.done", "output_index": 0, "item": item},
			{"type": "response.completed", "response": map[string]any{"id": "resp_demo", "status": "completed", "output": []any{item}}},
		} {
			data, _ := json.Marshal(ev)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev["type"], data)
		}
	})
	g.key = strings.Repeat("a", 64)
	g.verified = func() { mu.Lock(); verified = true; mu.Unlock() }
	front := httptest.NewUnstartedServer(g)
	g.host = front.Listener.Addr().String()
	front.Start()
	defer front.Close()
	key := filepath.Join(dir, "gateway.key")
	profile := strings.ReplaceAll(string(gatewayProfile(key)), gatewayAddress, g.host)
	for k, v := range map[string]string{key: g.key, filepath.Join(dir, "tide.config.toml"): profile, filepath.Join(dir, "auth.json"): `{"tokens":{"account_id":"unchanged","access_token":"fake-client"}}`} {
		if err := os.WriteFile(k, []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	before, _ := os.ReadFile(filepath.Join(dir, "auth.json"))
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	args := []string{"exec", "--ephemeral", "--skip-git-repo-check", "--model", "gpt-5.4", "--sandbox", "read-only"}
	if managed {
		g.client.Transport = testModelTransport{g.client.Transport}
		g.nativeAuthFile = filepath.Join(dir, "auth.json")
		before = nativeTestAuth()
		if err := os.WriteFile(g.nativeAuthFile, before, 0600); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "config.toml")
		if err := os.WriteFile(file, nativeTestConfig(t), 0600); err != nil {
			t.Fatal(err)
		}
		if ok, err := takeoverConfig(binary, dir, key, "enable"); !ok || err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(file)
		if err != nil || !bytes.Contains(raw, []byte(gatewayAddress)) {
			t.Fatal("未找到接管地址")
		}
		if err := os.WriteFile(file, bytes.ReplaceAll(raw, []byte(gatewayAddress), []byte(g.host)), 0600); err != nil {
			t.Fatal(err)
		}
		assertNativeCodexIdentity(t, binary, dir)
	} else {
		args = append(args, "--profile", "tide")
	}
	cmd := exec.CommandContext(ctx, binary, append(args, "内部项目")...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "CODEX_HOME=" + dir, "HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost"}
	out, err := cmd.CombinedOutput()
	after, _ := os.ReadFile(filepath.Join(dir, "auth.json"))
	mu.Lock()
	defer mu.Unlock()
	if err != nil || !passed || verified != managed || !bytes.Equal(before, after) || !bytes.Contains(out, []byte("TIDE_OK")) {
		t.Fatalf("真实 CLI 流程失败：%v，模型收到脱敏请求 %v\n%s", err, passed, out)
	}
}

func TestGatewayDesktopProvider(t *testing.T) {
	binary := os.Getenv("TIDE_TEST_CODEX")
	if binary == "" {
		t.Skip("set TIDE_TEST_CODEX to test provider registration")
	}
	dir := t.TempDir()
	// 部分系统路径经过 /var -> /private/var，Codex 返回的是解析后的路径。
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(config, []byte("model_provider = \"openai\"\n# user setting\n"), 0600); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "gateway.key")
	for i := 0; i < 2; i++ {
		if err := registerGatewayProvider(binary, dir, key); err != nil {
			t.Fatal(err)
		}
	}
	body, err := os.ReadFile(config)
	if err != nil || !bytes.Contains(body, []byte("model_provider = \"openai\"")) || !bytes.Contains(body, []byte(key)) || !bytes.Contains(body, []byte("# user setting")) {
		t.Fatal("模型提供商注册失败或更改了原设置")
	}
	if err := registerGatewayProvider(binary, dir, key+".other"); err == nil {
		t.Fatal("覆盖了不同的提供商配置")
	}
}

func TestGatewayQuotaPool(t *testing.T) {
	pct := func(used float64) quotaWindow { return quotaWindow{Key: "main:604800", Used: &used} }
	c := &menuController{results: map[string]quotaResult{}, gateway: gatewayService{settings: gatewaySettings{Accounts: []string{"one", "two", "three", "four"}}}}
	for _, id := range []string{"one", "two", "three", "four", "private"} {
		c.profiles = append(c.profiles, profile{ID: id, Name: id})
		c.results[id] = quotaResult{Usage: object{}, Windows: []quotaWindow{pct(2), pct(80)}}
	}
	q := c.results["two"]
	q.Windows = append(q.Windows, pct(100))
	c.results["two"] = q
	q = c.results["three"]
	q.Cached = true
	c.results["three"] = q
	q = c.results["four"]
	q.Err = errLoginExpired
	c.results["four"] = q
	pool := c.gatewayAccounts()
	if len(pool) != 1 || pool[0].ID != "one" || pool[0].remaining != 20 {
		t.Fatalf("错误的额度池：%v", pool)
	}
}

func TestGatewayMissingRulesAfterRestart(t *testing.T) {
	c := &menuController{store: accountStore{root: t.TempDir()}}
	if _, err := c.ensureGatewayFiles(); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(c.gatewayFile("gateway.json"), []byte(`{"enabled":true}`)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(c.gatewayFile("gateway-words.txt")); err != nil {
		t.Fatal(err)
	}
	c.loadGateway()
	if c.gateway.server != nil {
		c.gateway.server.Close()
		t.Fatal("词表丢失后自动恢复了转发")
	}
	if c.gateway.problem == nil {
		t.Fatal("未报告词表丢失")
	}
}

func TestAutomaticMaskWithoutWordList(t *testing.T) {
	const prompt = "联系 demo@example.org，令牌 ghp_012345678901234567890123"
	enabled := true
	var received string
	g := testGateway(t, func(w http.ResponseWriter, r *http.Request) {
		var doc struct{ Input string }
		if err := json.NewDecoder(r.Body).Decode(&doc); err != nil {
			t.Error(err)
		}
		received = doc.Input
	})
	if err := os.WriteFile(g.wordFile, nil, 0600); err != nil {
		t.Fatal(err)
	}
	g.automatic = func() bool { return enabled }
	data, _ := json.Marshal(map[string]string{"input": prompt})
	for _, want := range []string{"联系 [REDACTED]，令牌 [REDACTED]", prompt} {
		if got := callGateway(g, string(data), nil); got.Code != 200 || received != want {
			t.Fatalf("HTTP %d, got %q", got.Code, received)
		}
		enabled = false
	}
}

func TestGatewayLocalPrivacyModels(t *testing.T) {
	root := os.Getenv("TIDE_TEST_MODEL_ROOT")
	if root == "" {
		t.Skip("set TIDE_TEST_MODEL_ROOT to verify installed weights")
	}
	for _, name := range []string{"astrlink", "privacy-filter"} {
		t.Run(name, func(t *testing.T) {
			var received string
			g := testGateway(t, func(w http.ResponseWriter, r *http.Request) {
				var doc struct{ Input string }
				if err := json.NewDecoder(r.Body).Decode(&doc); err != nil {
					t.Error(err)
				}
				received = doc.Input
			})
			g.modelConfig = func() (string, string) { return name, root }
			g.modelSlot = make(chan struct{}, 1)
			got := callGateway(g, `{"input":"Please call Alice Johnson at alice@example.org tomorrow."}`, nil)
			if got.Code != 200 || received != "Please call [REDACTED] at [REDACTED] tomorrow." {
				t.Fatalf("模型请求未按预期脱敏: %d %q", got.Code, received)
			}
		})
	}
}
func TestGatewayModelFailureBlocksForwarding(t *testing.T) {
	g := testGateway(t, func(http.ResponseWriter, *http.Request) { t.Error("模型不可用时仍转发") })
	root := t.TempDir()
	g.modelConfig = func() (string, string) { return "astrlink", root }
	g.modelSlot = make(chan struct{}, 1)
	if got := callGateway(g, `{"input":"test"}`, nil); got.Code != 503 {
		t.Fatalf("HTTP %d", got.Code)
	}
}

func TestRouteHistoryCapturesFailover(t *testing.T) {
	g := testGateway(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("ChatGPT-Account-Id") == "alpha" {
			w.WriteHeader(429)
			fmt.Fprint(w, `{"error":{"type":"usage_limit_reached"}}`)
			return
		}
		fmt.Fprint(w, "ok")
	})
	accounts := g.accounts()
	accounts[0].Label = "A"
	accounts[1].Label = "B"
	g.accounts = func() []routeAccount { return append([]routeAccount(nil), accounts...) }
	var record routeEntry
	g.publish = func(e routeEntry) { record = e }
	w := callGateway(g, `{"model":"example-model","input":"private prompt"}`, nil)
	if w.Code != 200 || record.Model != "example-model" || strings.Join(record.Accounts, ",") != "A (429),B (200)" || !strings.HasPrefix(record.Status, "HTTP 200") {
		t.Fatalf("%d %+v", w.Code, record)
	}
	id := record.ID
	callGateway(g, `{}`, func(r *http.Request) { r.Header.Del("Authorization") })
	if record.ID != id {
		t.Fatal("未鉴权请求进入记录")
	}
}

func TestWeightedNewSessionsAndAffinity(t *testing.T) {
	g := testGateway(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.Header.Get("ChatGPT-Account-Id"))
	})
	accounts := g.accounts()
	accounts[0].weight = 1
	accounts[1].weight = 3
	g.accounts = func() []routeAccount { return append([]routeAccount(nil), accounts...) }
	request := func(id int) string {
		w := callGateway(g, `{"input":"test"}`, func(r *http.Request) { r.Header.Set("Session_id", fmt.Sprintf("chat-%d", id)) })
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	counts := map[string]int{}
	for i := 0; i < 40; i++ {
		id := request(i)
		counts[id]++
		if i%3 == 0 && request(i) != id {
			t.Fatal("已有会话换号")
		}
	}
	if counts["alpha"] != 10 || counts["beta"] != 30 {
		t.Fatal(counts)
	}
	g.backoff("beta", time.Minute)
	if request(100) != "alpha" {
		t.Fatal("冷却账号仍被分配")
	}
}

func TestAccountDisplayOrderIndependentOfRouting(t *testing.T) {
	c := menuController{store: accountStore{root: t.TempDir()}, profiles: []profile{
		{Name: "pin", ID: "p", Selected: true}, {Name: "a", ID: "a", Active: true}, {Name: "b", ID: "b"},
	}}
	c.gateway.settings.Accounts = []string{"a", "b"}
	for _, op := range []string{"weighted", "weight-up", "reorder"} {
		if err := c.gatewayAction(op, c.profiles[1], `["pin","b","a"]`); err != nil {
			t.Fatal(err)
		}
	}
	restored := menuController{store: c.store, profiles: c.profiles}
	restored.loadGateway()
	panel := restored.panelModelLocked("pin", nil, nil)
	if !panel.Weighted || panel.Accounts[1].Name != "b" || panel.Accounts[2].Weight != 2 || restored.profiles[1].Name != "a" || restored.gateway.settings.Accounts[0] != "a" {
		t.Fatalf("%+v", panel)
	}
	if err := c.gatewayAction("reorder", profile{}, `["pin","a","a"]`); err == nil {
		t.Fatal("接受了重复的账号")
	}
}
