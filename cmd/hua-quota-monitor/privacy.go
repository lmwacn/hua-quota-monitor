//go:build darwin && cgo

package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"time"
)

//go:embed privacy_models.py
var privacyHelper string

// 每个请求只加载一次模型。输入和结果只通过子进程管道传递。
func modelScan(ctx context.Context, root, model string) (func(string) (string, error), func(), error) {
	if model != "astrlink" && model != "privacy-filter" {
		return nil, nil, errors.New("未知隐私模型")
	}
	folder := filepath.Join(root, "privacy", model)
	python := "/usr/bin/python3"
	if model == "astrlink" {
		python = filepath.Join(folder, "env", "bin", "python")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	cmd := exec.CommandContext(ctx, python, "-I", "-c", privacyHelper, "scan", model, folder)
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, nil, err
	}
	if err = cmd.Start(); err != nil {
		cancel()
		return nil, nil, err
	}
	encode, decode := json.NewEncoder(in), json.NewDecoder(out)
	scan := func(s string) (string, error) {
		if s == "" {
			return s, nil
		}
		var result *string
		if err := encode.Encode(s); err != nil {
			return "", err
		}
		if err := decode.Decode(&result); err != nil {
			return "", err
		}
		if result == nil {
			return "", errors.New("缺少模型结果")
		}
		return *result, nil
	}
	return scan, func() { in.Close(); cancel(); cmd.Wait() }, nil
}
