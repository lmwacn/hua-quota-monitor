//go:build (darwin && cgo) || windows

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func webLogin(parent context.Context, onURL func(string)) ([]byte, error) {
	cli, err := findCLI()
	if err != nil {
		return nil, err
	}
	return isolatedLogin(parent, cli, onURL)
}

func isolatedLogin(parent context.Context, cli string, onURL func(string)) ([]byte, error) {
	home, err := os.MkdirTemp("", "hua-quota-login-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(home)
	ctx, cancel := context.WithTimeout(parent, 5*time.Minute)
	defer cancel()
	command := codexAppServer(ctx, cli, home, "-c", `cli_auth_credentials_store="file"`)
	input, err := command.StdinPipe()
	if err != nil {
		return nil, err
	}
	defer input.Close()
	output, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	defer output.Close()
	if err := command.Start(); err != nil {
		return nil, errors.New("无法启动 Codex 网页授权")
	}
	defer func() {
		input.Close()
		stopLogin(command)
		timer := time.AfterFunc(2*time.Second, func() { command.Process.Kill() })
		command.Wait()
		timer.Stop()
	}()
	send := json.NewEncoder(input).Encode
	if err := send(object{"id": 1, "method": "initialize", "params": object{
		"clientInfo": object{"name": "hua-quota-monitor", "version": "1.0"},
	}}); err != nil {
		return nil, err
	}

	type loginEvent struct {
		LoginID string `json:"loginId"`
		URL     string `json:"authUrl"`
		Success bool   `json:"success"`
	}
	var loginID string
	lines := bufio.NewScanner(output)
	lines.Buffer(make([]byte, 32768), 1<<20)
	for lines.Scan() {
		var message struct {
			ID     int             `json:"id"`
			Error  json.RawMessage `json:"error"`
			Method string          `json:"method"`
			Result loginEvent      `json:"result"`
			Params loginEvent      `json:"params"`
		}
		if json.Unmarshal(lines.Bytes(), &message) != nil {
			continue
		}
		if (message.ID == 1 || message.ID == 2) && len(message.Error) > 0 {
			return nil, errors.New("Codex 无法启动网页授权，请检查 CLI 版本")
		}
		switch {
		case message.ID == 1:
			if err := send(object{"method": "initialized"}); err != nil {
				return nil, err
			}
			if err := send(object{"id": 2, "method": "account/login/start", "params": object{"type": "chatgpt"}}); err != nil {
				return nil, err
			}
		case message.ID == 2:
			result := message.Result
			parsed, err := url.Parse(result.URL)
			if err != nil || parsed.Scheme != "https" || parsed.Host != "auth.openai.com" ||
				parsed.User != nil || result.LoginID == "" {
				return nil, errors.New("Codex 没有返回有效的 OpenAI 授权链接")
			}
			loginID = result.LoginID
			onURL(result.URL)
		case message.Method == "account/login/completed" && loginID != "" && message.Params.LoginID == loginID:
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !message.Params.Success {
				return nil, errors.New("ChatGPT 网页授权未完成")
			}
			data, err := readRegular(filepath.Join(home, "auth.json"))
			if err != nil {
				return nil, fmt.Errorf("无法读取网页授权结果：%w", err)
			}
			if _, err := decodeCredentials(data); err != nil {
				return nil, err
			}
			return data, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, errors.New("Codex 网页授权服务已退出，请重试")
}

func suggestAlias(email string) string {
	local, _, _ := strings.Cut(email, "@")
	var result strings.Builder
	for _, char := range strings.ToLower(local) {
		if char >= 'a' && char <= 'z' || char >= '0' && char <= '9' {
			result.WriteRune(char)
		} else if result.Len() > 0 && (char == '-' || char == '_' || char == '.') {
			result.WriteByte('-')
		}
		if result.Len() >= 24 {
			break
		}
	}
	if result.Len() == 0 {
		return "account"
	}
	return strings.TrimRight(result.String(), "-")
}
