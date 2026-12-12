//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

const nativePrefix = "/native/v1"

func (g *modelGateway) reportNativeFailure(code int) {
	if g.nativeFailed != nil {
		g.nativeFailed(code)
	}
}

// 原生入口仅承认当前桌面登录。每次重新读取，避免账号切换后旧凭据继续生效。
func (g *modelGateway) nativeRequest(w http.ResponseWriter, r *http.Request) *http.Request {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() || g.nativeAuthFile == "" || (g.nativeEnabled != nil && !g.nativeEnabled()) {
		gatewayError(w, http.StatusForbidden, "Tide 未启用本机接管")
		return nil
	}
	path := strings.TrimPrefix(r.URL.Path, nativePrefix)
	if path == "/responses" && r.Method == http.MethodGet && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		gatewayError(w, http.StatusUpgradeRequired, "请使用 HTTP 流式响应")
		return nil
	}
	models := path == "/models" && r.Method == http.MethodGet
	if !models && (r.Method != http.MethodPost || r.URL.RawQuery != "" || (path != "/responses" && path != "/responses/compact")) {
		gatewayError(w, http.StatusNotFound, "不支持此 Codex 接口")
		return nil
	}
	raw, readErr := readRegular(g.nativeAuthFile)
	auth, decodeErr := decodeCredentials(raw)
	id := r.Header.Get("ChatGPT-Account-Id")
	if readErr != nil || decodeErr != nil || auth.ID == "" || (id != "" && auth.ID != id) || len(r.Header.Values("Authorization")) != 1 || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+auth.Token)) != 1 {
		// 未认证的本机请求无权改变接管状态。
		gatewayError(w, http.StatusForbidden, "当前 Codex 登录与本机账号不一致")
		return nil
	}
	if models {
		g.nativeModels(w, r, auth)
		return nil
	}
	// 重新构造白名单头，原始登录信息不进入请求分配或模型转发。
	req := r.Clone(r.Context())
	req.Header = make(http.Header)
	req.Header.Set("Content-Encoding", r.Header.Get("Content-Encoding"))
	for _, name := range []string{"Session-Id", "Session_id", "Thread-Id"} {
		if id := r.Header.Get(name); id != "" {
			req.Header.Set("Session_id", id)
			break
		}
	}
	return req
}

var clientVersion = regexp.MustCompile(`^[0-9][a-zA-Z0-9.+_-]{0,63}$`)

func (g *modelGateway) nativeModels(w http.ResponseWriter, r *http.Request, auth credentials) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || (len(query) > 0 && (len(query) != 1 || len(query["client_version"]) != 1 || !clientVersion.MatchString(query.Get("client_version")))) {
		gatewayError(w, 400, "模型目录参数无效")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://chatgpt.com/backend-api/codex/models", nil)
	if err != nil {
		gatewayError(w, 500, "模型目录地址无效")
		return
	}
	req.URL.RawQuery = query.Encode()
	req.Header.Set("Authorization", "Bearer "+auth.Token)
	req.Header.Set("ChatGPT-Account-Id", auth.ID)
	req.Header.Set("Accept", "application/json")
	client := *g.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		gatewayError(w, 502, "模型目录请求失败")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		code := resp.StatusCode
		if code < 400 {
			code = 502
		}
		gatewayError(w, code, "模型目录暂不可用")
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, gatewayBodyLimit+1))
	if err != nil || len(data) > gatewayBodyLimit || !json.Valid(data) {
		gatewayError(w, 502, "模型目录响应无效")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if tag := resp.Header.Get("ETag"); tag != "" {
		w.Header().Set("ETag", tag)
	}
	_, _ = w.Write(data)
}

func unpackNativePayload(data []byte) ([]byte, error) {
	reader, err := zstd.NewReader(bytes.NewReader(data), zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(gatewayBodyLimit), zstd.WithDecoderMaxWindow(gatewayBodyLimit))
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	raw, err := io.ReadAll(io.LimitReader(reader, gatewayBodyLimit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > gatewayBodyLimit {
		return nil, errors.New("解压后超过大小限制")
	}
	return raw, nil
}
