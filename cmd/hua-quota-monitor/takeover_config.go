//go:build (darwin && cgo) || windows

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
)

const nativeEndpoint = "http://" + gatewayAddress + "/native/v1"

const takeoverFile = "gateway-takeover.json"

var takeoverLock sync.Mutex

type takeoverSnapshot struct {
	Native     bool    `json:"native,omitempty"`
	Verified   bool    `json:"verified,omitempty"`
	Helper     string  `json:"helper,omitempty"`
	Home       string  `json:"home"`
	Key        string  `json:"key"`
	Default    *string `json:"default"`
	Registered bool    `json:"registered"`
}

// 先记录由 Tide 改动的键，再一次写入提供商和默认选择。即使写入后中断，也能按当前配置继续恢复。
func takeoverConfig(binary, home, key, action string) (bool, error) {
	takeoverLock.Lock()
	defer takeoverLock.Unlock()
	if action != "inspect" && action != "enable" && action != "restore" && action != "resume" {
		return false, errors.New("未知接管操作")
	}
	home, err := filepath.EvalSymlinks(home)
	if err != nil {
		return false, err
	}
	path := filepath.Join(filepath.Dir(key), takeoverFile)
	raw, err := readRegular(path)
	saved := err == nil
	if !saved && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	var prior takeoverSnapshot
	if saved {
		if json.Unmarshal(raw, &prior) != nil || !sameConfigPath(prior.Home, home) || !sameConfigPath(prior.Key, key) || prior.Default != nil && *prior.Default != "openai" {
			return false, errors.New("接管记录与当前 Codex 配置不匹配，无法安全恢复")
		}
	}

	managed := false
	err = editUserConfig(binary, home, func(config userConfig) ([]object, error) {
		current, exists := config.Providers["tide"]
		isDefault := config.Default != nil && *config.Default == "tide"
		old := tideProvider(key, true)
		if prior.Helper != "" {
			old["auth"].(object)["command"] = prior.Helper
		}
		legacy := isDefault && reflect.DeepEqual(current, old)
		native := config.BaseURL != nil && *config.BaseURL == nativeEndpoint
		if !saved && (native || legacy) {
			return nil, errors.New("接管恢复记录丢失，请先核对 Codex 配置，网关将保持运行")
		}
		if !saved && action == "restore" {
			return nil, nil
		}
		if saved && legacy && !prior.Native {
			// 仅迁移完整匹配的旧版记录，保留原提供商登记以便旧会话仍能打开。
			managed = true
			var provider any
			if prior.Registered || action != "restore" {
				original := tideProvider(key, false)
				if prior.Helper != "" {
					original["auth"].(object)["command"] = prior.Helper
				}
				provider = original
			}
			edits := []object{replaceConfig("model_provider", prior.Default), replaceConfig("model_providers.tide", provider)}
			if action == "restore" {
				return edits, nil
			}
			if config.BaseURL != nil {
				return nil, errors.New("已配置其他 OpenAI 地址，请先关闭旧版接管")
			}
			if action == "inspect" {
				return nil, errors.New("当前仍使用旧版接管，请重新启用接管")
			}
			return append(edits, replaceConfig("openai_base_url", nativeEndpoint)), nil
		}
		if saved && !reflect.DeepEqual(config.Default, prior.Default) {
			return nil, errors.New("默认提供商已被其他程序修改，请核对配置")
		}
		if native && saved {
			managed = true
			if action == "restore" {
				return []object{replaceConfig("openai_base_url", nil)}, nil
			}
			return nil, nil
		}
		if config.BaseURL != nil {
			return nil, errors.New("已配置其他 OpenAI 地址，请先核对，Tide 未覆盖")
		}
		if config.Default != nil && *config.Default != "openai" {
			return nil, errors.New("Codex 已指定其他默认提供商，请先核对配置")
		}
		if action != "enable" {
			return nil, nil
		}
		if !saved {
			prior = takeoverSnapshot{Home: home, Key: key, Default: config.Default, Native: true, Registered: exists}
			data, err := json.Marshal(prior)
			if err != nil {
				return nil, err
			}
			if err := createGatewayFile(path, data); err != nil {
				return nil, err
			}
		}
		return []object{replaceConfig("openai_base_url", nativeEndpoint)}, nil
	})
	if err != nil {
		return managed, err
	}
	if action == "restore" {
		if saved {
			if err := os.Remove(path); err != nil {
				return false, err
			}
		}
		return false, nil
	}
	if (managed || action == "enable") && !prior.Native {
		prior.Native = true
		prior.Verified = false
		data, err := json.Marshal(prior)
		if err != nil {
			return true, err
		}
		if err := writePrivate(path, data); err != nil {
			return true, err
		}
	}
	return managed || action == "enable", nil
}
