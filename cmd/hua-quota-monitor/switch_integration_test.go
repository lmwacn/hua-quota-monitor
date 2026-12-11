//go:build darwin && cgo

package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// 使用应用附带的真实 app-server，模拟桌面父进程。凭据和配置全部隔离。
func TestSwitchWithBundledAppServer(t *testing.T) {
	cli := os.Getenv("HUA_QUOTA_TEST_CODEX")
	if cli == "" {
		t.Skip("未指定用于隔离测试的 Codex 二进制")
	}
	bundle, _, ok := strings.Cut(cli, "/Contents/Resources/")
	if !ok {
		t.Fatal("请指定 ChatGPT.app 内的 Codex 二进制绝对路径")
	}
	store := newTestStore(t)
	home := filepath.Dir(store.canonical)
	for _, name := range []string{"first", "second"} {
		claims := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"email":%q}`, name+"@example.test")))
		data, err := json.Marshal(object{
			"auth_mode": "chatgpt", "last_refresh": time.Now().UTC(),
			"tokens": object{"access_token": "token-" + name, "refresh_token": "refresh-" + name,
				"id_token": "eyJhbGciOiJub25lIn0." + claims + ".signature"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.add(name, name, data); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.change("first", "activate", "", nil); err != nil {
		t.Fatal(err)
	}
	sessions := filepath.Join(home, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	rollout, err := os.Create(filepath.Join(sessions, "rollout-test.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer rollout.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	type instance struct {
		command *exec.Cmd
		in      io.WriteCloser
		out     *bufio.Scanner
	}
	start := func(files ...*os.File) (instance, error) {
		command := exec.CommandContext(ctx, cli, "-c", `chatgpt_base_url="http://127.0.0.1:9"`, "app-server")
		command.ExtraFiles = files
		command.Env = []string{"HOME=" + filepath.Dir(home), "CODEX_HOME=" + home, "PATH=/usr/bin:/bin"}
		in, err := command.StdinPipe()
		if err != nil {
			return instance{}, err
		}
		out, err := command.StdoutPipe()
		if err != nil {
			in.Close()
			return instance{}, err
		}
		if err := command.Start(); err != nil {
			in.Close()
			out.Close()
			return instance{}, err
		}
		return instance{command, in, bufio.NewScanner(out)}, nil
	}
	email := func(server instance) string {
		t.Helper()
		send := json.NewEncoder(server.in).Encode
		for _, request := range []object{
			{"id": 1, "method": "initialize", "params": object{"clientInfo": object{"name": "hua-test", "version": "1.0"}}},
			{"method": "initialized"},
			{"id": 2, "method": "account/read", "params": object{"refreshToken": false}},
		} {
			if err := send(request); err != nil {
				t.Fatal(err)
			}
			if request["id"] == nil {
				continue
			}
			for server.out.Scan() {
				var reply struct {
					ID     int `json:"id"`
					Result struct {
						Account struct{ Email string } `json:"account"`
					} `json:"result"`
				}
				if json.Unmarshal(server.out.Bytes(), &reply) != nil || reply.ID != request["id"] {
					continue
				}
				if reply.ID == 2 {
					return reply.Result.Account.Email
				}
				break
			}
		}
		t.Fatal("Codex 未响应账号查询")
		return ""
	}
	before, err := start(rollout)
	if err != nil {
		t.Fatal(err)
	}
	if got := email(before); got != "first@example.test" {
		before.in.Close()
		before.command.Wait()
		t.Fatalf("初始登录账号不符：%q", got)
	}
	// 模拟后台持有的运行中会话，不向真实服务发起任务。
	if _, err := fmt.Fprintf(rollout, `{"timestamp":%q,"type":"event_msg","payload":{"type":"task_started","turn_id":"test"}}`+"\n", time.Now().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	desktop := desktopApp{PID: os.Getpid(), Bundle: bundle}
	asked := false
	if err := activateInDesktop(store, "second", desktop, func() bool {
		asked = true
		return false
	}); err != nil {
		t.Fatal(err)
	}
	profiles, err := store.profiles(false)
	if err != nil {
		t.Fatal(err)
	}
	if !asked || !slices.ContainsFunc(profiles, func(p profile) bool { return p.Name == "first" && p.Active }) {
		t.Fatal("取消中断后应保留原账号")
	}
	type replacement struct {
		instance instance
		err      error
	}
	next := make(chan replacement, 1)
	go func() {
		if err := before.command.Wait(); err != nil {
			next <- replacement{err: err}
			return
		}
		restarted, err := start()
		next <- replacement{restarted, err}
	}()
	if err := activateInDesktop(store, "second", desktop, func() bool {
		return true
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case restarted := <-next:
		if restarted.err != nil {
			t.Fatal(restarted.err)
		}
		defer restarted.instance.command.Wait()
		defer restarted.instance.in.Close()
		if got := email(restarted.instance); got != "second@example.test" {
			t.Fatalf("重连后未读取目标账号：%q", got)
		}
	case <-ctx.Done():
		t.Fatal("未观察到 Codex 后台进程重启")
	}
}
