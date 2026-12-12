//go:build darwin && cgo

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"time"
)

func desktopCLI() (string, error) {
	for _, bundle := range []string{"/Applications/ChatGPT.app", "/Applications/Codex.app"} {
		path := filepath.Join(bundle, "Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex")
		if binary, err := exec.LookPath(path); err == nil {
			return binary, nil
		}
	}
	return findCLI()
}

var errProviderMissing = errors.New("未注册 Tide 提供商")
var errProviderConflict = errors.New("Codex 已有同名 Tide 提供商，请先核对配置")

func registerGatewayProvider(binary, home, key string) error {
	return gatewayProvider(binary, home, key, true)
}

// 由 Codex 负责解析、校验和原子更新 TOML，并通过配置版本避免覆盖同时发生的编辑。
func gatewayProvider(binary, home, key string, register bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "app-server")
	cmd.Dir = home
	cmd.Env = append(os.Environ(), "CODEX_HOME="+home, "PATH="+filepath.Dir(binary)+":/opt/homebrew/bin:/usr/local/bin:"+os.Getenv("PATH"))
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() { input.Close(); cancel(); cmd.Wait() }()
	lines := bufio.NewScanner(output)
	lines.Buffer(make([]byte, 16384), 8<<20)
	send := json.NewEncoder(input).Encode
	id := 0
	call := func(method string, params any, result any) error {
		id++
		if err := send(object{"id": id, "method": method, "params": params}); err != nil {
			return err
		}
		for lines.Scan() {
			var reply struct {
				ID     int
				Error  *struct{ Code int }
				Result json.RawMessage
			}
			if json.Unmarshal(lines.Bytes(), &reply) != nil || reply.ID != id {
				continue
			}
			if reply.Error != nil {
				return errors.New("Codex 拒绝了配置操作，请检查配置权限或重新加载后重试")
			}
			if result != nil {
				return json.Unmarshal(reply.Result, result)
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := lines.Err(); err != nil {
			return err
		}
		return errors.New("Codex 配置服务在回复前退出，请检查桌面端安装和配置")
	}
	if err := call("initialize", object{"clientInfo": object{"name": "tide", "version": "1.0"}}, nil); err != nil {
		return err
	}
	if err := send(object{"method": "initialized"}); err != nil {
		return err
	}
	var read struct {
		Layers []struct {
			Name    struct{ Type, File, Profile string }
			Version string
			Config  struct {
				Providers map[string]any `json:"model_providers"`
			}
		}
	}
	if err := call("config/read", object{"includeLayers": true}, &read); err != nil {
		return err
	}
	provider := object{"name": "Tide", "base_url": "http://" + gatewayAddress + "/v1", "wire_api": "responses", "supports_websockets": false,
		"auth": object{"command": "/bin/cat", "args": []any{key}}}
	for _, layer := range read.Layers {
		if layer.Name.Type != "user" || layer.Name.Profile != "" || filepath.Clean(layer.Name.File) != filepath.Join(home, "config.toml") {
			continue
		}
		if current, ok := layer.Config.Providers["tide"]; ok {
			if reflect.DeepEqual(current, provider) {
				return nil
			}
			return errProviderConflict
		}
		if !register {
			return errProviderMissing
		}
		edit := object{"keyPath": "model_providers.tide", "value": provider, "mergeStrategy": "replace"}
		return call("config/batchWrite", object{"edits": []object{edit}, "expectedVersion": layer.Version, "filePath": layer.Name.File}, nil)
	}
	return errors.New("无法确定 Codex 用户配置的位置")
}
