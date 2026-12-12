//go:build darwin && cgo

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
)

const takeoverFile = "gateway-takeover.json"

var takeoverLock sync.Mutex

type takeoverSnapshot struct {
	Home       string  `json:"home"`
	Key        string  `json:"key"`
	Default    *string `json:"default"`
	Registered bool    `json:"registered"`
}

// 先记录由 Tide 改动的键，再一次写入提供商和默认选择。即使写入后中断，也能按当前配置继续恢复。
func takeoverConfig(binary, home, key, action string) (bool, error) {
	takeoverLock.Lock()
	defer takeoverLock.Unlock()
	if action != "inspect" && action != "enable" && action != "restore" {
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
		if json.Unmarshal(raw, &prior) != nil || prior.Home != home || prior.Key != key || prior.Default != nil && *prior.Default != "openai" {
			return false, errors.New("接管记录与当前 Codex 配置不匹配，无法安全恢复")
		}
	}

	managed := false
	err = editUserConfig(binary, home, func(config userConfig) ([]object, error) {
		current, exists := config.Providers["tide"]
		registered := reflect.DeepEqual(current, tideProvider(key, false))
		isDefault := config.Default != nil && *config.Default == "tide"
		if !saved && isDefault && reflect.DeepEqual(current, tideProvider(key, true)) {
			return nil, errors.New("接管恢复记录丢失，请先核对 Codex 默认提供商，网关将保持运行")
		}
		if !saved && action == "restore" {
			return nil, nil
		}
		if saved && isDefault && reflect.DeepEqual(current, tideProvider(key, true)) {
			managed = true
			if action != "restore" {
				return nil, nil
			}
			var provider any
			if prior.Registered {
				provider = tideProvider(key, false)
			}
			return []object{replaceConfig("model_provider", prior.Default), replaceConfig("model_providers.tide", provider)}, nil
		}
		if saved && (!reflect.DeepEqual(config.Default, prior.Default) || registered != prior.Registered || exists != prior.Registered) {
			return nil, errors.New("接管后 Codex 默认提供商或 Tide 配置已被修改，请先核对")
		}
		if exists && !registered {
			return nil, errProviderConflict
		}
		if config.Default != nil && *config.Default != "openai" {
			return nil, errors.New("Codex 已指定其他默认提供商，请先核对配置")
		}
		if action != "enable" {
			return nil, nil
		}
		if !saved {
			prior = takeoverSnapshot{Home: home, Key: key, Default: config.Default, Registered: registered}
			data, err := json.Marshal(prior)
			if err != nil {
				return nil, err
			}
			if err := createGatewayFile(path, data); err != nil {
				return nil, err
			}
		}
		return []object{replaceConfig("model_providers.tide", tideProvider(key, true)), replaceConfig("model_provider", "tide")}, nil
	})
	if err != nil {
		return managed, err
	}
	if action == "restore" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		return false, nil
	}
	return managed || action == "enable", nil
}
