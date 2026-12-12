//go:build (darwin && cgo) || windows

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

// 只在隔离的 CODEX_HOME 和回环模拟服务中使用，避免依赖测试机登录状态。
func nativeTestAuth() []byte {
	payload, _ := json.Marshal(object{"email": "tide@example.invalid", "exp": time.Now().Add(time.Hour).Unix(), "https://api.openai.com/auth": object{"chatgpt_account_id": "fake-tide", "chatgpt_plan_type": "plus", "chatgpt_user_id": "u_test"}})
	token := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`)) + "." + base64.RawURLEncoding.EncodeToString(payload) + ".fake"
	data, _ := json.Marshal(object{"auth_mode": "chatgpt", "tokens": object{"access_token": "fake-client", "account_id": "fake-tide", "refresh_token": "fixture", "id_token": token}, "last_refresh": time.Now().UTC()})
	return data
}

// 通过桌面端使用的 account/read 检查身份，单看 auth.json 未改动无法识别提供商切换。
func assertNativeCodexIdentity(t *testing.T, binary, dir string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := codexAppServer(ctx, binary, dir)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "CODEX_HOME=" + dir, "HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1", "ALL_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1,localhost"}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { in.Close(); cancel(); cmd.Wait() }()
	send := json.NewEncoder(in).Encode
	recv := json.NewDecoder(out)
	for _, req := range []object{
		{"id": 1, "method": "initialize", "params": object{"clientInfo": object{"name": "tide", "version": "1.0"}}},
		{"method": "initialized"},
		{"id": 2, "method": "account/read", "params": object{"refreshToken": false}},
	} {
		if err := send(req); err != nil {
			t.Fatal(err)
		}
		id, ok := req["id"].(int)
		if !ok {
			continue
		}
		for {
			var reply struct {
				ID     int
				Error  json.RawMessage
				Result struct {
					Account struct{ Type, Email, PlanType string }
					UserID  string
				}
			}
			if err := recv.Decode(&reply); err != nil {
				t.Fatal(err)
			}
			if reply.ID != id {
				continue
			}
			if len(reply.Error) > 0 {
				t.Fatalf("%s 调用失败：%s", req["method"], reply.Error)
			}
			a := reply.Result.Account
			if id == 2 && (a.Type != "chatgpt" || a.Email != "tide@example.invalid" || a.PlanType != "plus" || reply.Result.UserID != "u_test") {
				t.Fatal("接管后未保留原生 ChatGPT 测试账号")
			}
			break
		}
	}
}

// 原生账号会先查询工作区归属，测试中将这类请求与模型请求分别限制在本机。
func nativeTestConfig(t *testing.T) []byte {
	t.Helper()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/backend-api/wham/accounts/check" {
			fmt.Fprint(w, `{"accounts":[{"id":"fake-tide","workspace_backend_origin":"https://chatgpt.com","account_routing_override":"NO_CONSTRAINT"}]}`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(backend.Close)
	return []byte(fmt.Sprintf("chatgpt_base_url = %q\ncli_auth_credentials_store = \"file\"\n", backend.URL+"/backend-api"))
}
