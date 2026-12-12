//go:build (darwin && cgo) || windows

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

func codexAppServer(ctx context.Context, binary, home string, options ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, binary, append([]string{"app-server"}, options...)...)
	cmd.Dir = home
	cmd.Env = append(os.Environ(), "CODEX_HOME="+home, "PATH="+codexPath(binary))
	configureCodexProcess(cmd)
	return cmd
}

var errProviderMissing = errors.New("未注册 Tide 提供商")
var errProviderConflict = errors.New("Codex 已有同名 Tide 提供商，请先核对配置")

func registerGatewayProvider(binary, home, key string) error {
	return gatewayProvider(binary, home, key, true)
}

func tideProvider(key string, managed bool) object {
	command, args := gatewayAuth(key)
	provider := object{"name": "Tide", "base_url": "http://" + gatewayAddress + "/v1", "wire_api": "responses", "supports_websockets": false,
		"auth": object{"command": command, "args": args}}
	if managed {
		provider["http_headers"] = object{"X-Tide-Source": "managed"}
	}
	return provider
}

func gatewayProvider(binary, home, key string, register bool) error {
	return editUserConfig(binary, home, func(config userConfig) ([]object, error) {
		if current, ok := config.Providers["tide"]; ok {
			if reflect.DeepEqual(current, tideProvider(key, false)) || reflect.DeepEqual(current, tideProvider(key, true)) {
				return nil, nil
			}
			return nil, errProviderConflict
		}
		if !register {
			return nil, errProviderMissing
		}
		return []object{replaceConfig("model_providers.tide", tideProvider(key, false))}, nil
	})
}

type userConfig struct {
	BaseURL   *string        `json:"openai_base_url"`
	Default   *string        `json:"model_provider"`
	Providers map[string]any `json:"model_providers"`
}

func replaceConfig(path string, value any) object {
	return object{"keyPath": path, "value": value, "mergeStrategy": "replace"}
}

// 由 Codex 负责解析、校验和原子更新 TOML，并通过配置版本避免覆盖同时发生的编辑。
func editUserConfig(binary, home string, edit func(userConfig) ([]object, error)) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := codexAppServer(ctx, binary, home)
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
			Config  userConfig
		}
	}
	if err := call("config/read", object{"includeLayers": true}, &read); err != nil {
		return err
	}
	for _, layer := range read.Layers {
		if layer.Name.Type != "user" || layer.Name.Profile != "" || !sameConfigPath(layer.Name.File, filepath.Join(home, "config.toml")) {
			continue
		}
		edits, err := edit(layer.Config)
		if err != nil || len(edits) == 0 {
			return err
		}
		if layer.Version == "" {
			return errors.New("缺少 Codex 配置版本，无法安全写入")
		}
		var reply struct{ Status string }
		if err := call("config/batchWrite", object{"edits": edits, "expectedVersion": layer.Version, "filePath": layer.Name.File}, &reply); err != nil {
			return err
		}
		if reply.Status != "ok" {
			return errors.New("Codex 未确认配置生效，请检查是否存在更高优先级的配置")
		}
		return nil
	}
	return errors.New("无法确定 Codex 用户配置的位置")
}

func gatewayProfile(key string) []byte {
	command, args := gatewayAuth(key)
	var quoted []string
	for _, arg := range args {
		quoted = append(quoted, fmt.Sprintf("%q", arg))
	}
	return []byte(fmt.Sprintf(`model_provider = "tide"

[model_providers.tide]
name = "Tide"
base_url = "http://%s/v1"
wire_api = "responses"
supports_websockets = false

[model_providers.tide.auth]
command = %q
args = [%s]
`, gatewayAddress, command, strings.Join(quoted, ", ")))
}
