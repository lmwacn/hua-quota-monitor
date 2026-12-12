//go:build (darwin && cgo) || windows

package main

import (
	"archive/zip"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/cpu"
)

const (
	guardURL = "https://huggingface.co/QuantumNous/astrlink-guard/resolve/7216b6a3b897ef903d4b1ba367ae6fb95b0fa5e4/int8/"
	pfURL    = "https://huggingface.co/LocalAI-io/privacy-filter-GGUF/resolve/935d86882f4b5dc6e0eef05aae48ae5ba0a82a7a/privacy-filter-q8.gguf"
	pfFile   = "privacy-filter-q8-80efc1803eda.gguf"
	pfHash   = "80efc1803eda7c095a79741d2008c07e2e0a57b01bac8825fbeb448fd097998c"
)

var guardFiles = map[string]string{
	"model_int8.onnx":      "0a070d3113615e33ba3b84d6bd486f663a377c04c4b056e7381732179f51832a",
	"model_int8.onnx_data": "0ba34216ceead01e0ae2dfd8e46d52b67e7aee80b04f722d9b758613a91c0067",
	"tokenizer.json":       "0cf3b235ef125658015a6c8026a5fe6f28088bf825101a990ec18a10200feef4",
}

type pfEngine struct{ target, archiveSHA, file, fileSHA string }

// pf-v5 仅发布了 Windows x64 程序。Windows 11 ARM 的 x64 仿真使用基础指令集版本。
func privacyEngine() pfEngine {
	fast := cpu.X86.HasAVX && cpu.X86.HasAVX2 && cpu.X86.HasFMA && cpu.X86.HasBMI2
	if runtime.GOOS == "windows" {
		e := pfEngine{"windows-amd64", "ef346232d356107fbe6e612e92d6f09717b7d8c267081c9ec29f2a9d47566e10", "pf-serve-base.exe", "a00f40880593aeacf3f06bb10bbaeaee4d43c17abca9f4e1eb1e1f9127482a5f"}
		if fast {
			e.file = "pf-serve.exe"
			e.fileSHA = "89b6315b6a60c8cc9ae9590b574cf292c54919ec575f8952a7d9631c0febd052"
		}
		return e
	}
	if runtime.GOARCH == "arm64" {
		return pfEngine{"darwin-arm64", "ad4cd32db6cced9997534648fbfe2b0ec51f3f5133f727441d343a56021c5357", "pf-serve", "3f734be73f986f7436c4d4edf9070fd83d20deb4df2f8c8c82c61ccb4e4ea21f"}
	}
	e := pfEngine{"darwin-amd64", "4b1575c2e1bf8e1686f9ac74a38f65efb70f3dddf234db163bddbd083fe23e58", "pf-serve", "51729597f3e4ca1d5d1be559ce1f3ea829e3df0a811b0069f6e7e33a30a6b22e"}
	if !fast {
		e.file = "pf-serve-base"
		e.fileSHA = "16560de639819effe26e065eb9ecbff5de3366fe4a4254200da7ba76f6b69769"
	}
	return e
}

func modelFiles(root, model string) string {
	var files []string
	switch model {
	case "":
		return "未启用"
	case "astrlink":
		for name := range guardFiles {
			files = append(files, name)
		}
	case "privacy-filter":
		files = []string{privacyEngine().file, pfFile}
	default:
		return "无法检测"
	}
	for i, name := range files {
		file, err := os.Lstat(filepath.Join(root, "privacy", model, name))
		if errors.Is(err, os.ErrNotExist) {
			return "文件不全"
		}
		if err != nil {
			return "无法检测"
		}
		if !file.Mode().IsRegular() || file.Size() == 0 || (model == "privacy-filter" && i == 0 && runtime.GOOS != "windows" && file.Mode().Perm()&0111 == 0) {
			return "文件不全"
		}
	}
	return "文件齐全"
}

func validAsset(path, want string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	hash := sha256.New()
	_, err = io.Copy(hash, f)
	return err == nil && fmt.Sprintf("%x", hash.Sum(nil)) == want
}

func storeAsset(path string, src io.Reader, want string, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".privacy-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	hash := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, hash), io.LimitReader(src, 2<<30))
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if want != "" && fmt.Sprintf("%x", hash.Sum(nil)) != want {
		return errors.New("隐私模型文件校验失败")
	}
	if err := os.Chmod(f.Name(), mode); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func fetchModelFile(path, url, digest string) error {
	if validAsset(path, digest) {
		return nil
	}
	client := http.Client{Timeout: 45 * time.Minute}
	r, err := client.Get(url)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return fmt.Errorf("模型下载失败 HTTP %d", r.StatusCode)
	}
	return storeAsset(path, r.Body, digest, 0600)
}

func installPrivacyModel(name, folder string) error {
	if name != "astrlink" && name != "privacy-filter" {
		return errors.New("未知隐私模型")
	}
	if err := os.MkdirAll(folder, 0700); err != nil {
		return err
	}
	if name == "astrlink" {
		for file, sha := range guardFiles {
			if err := fetchModelFile(filepath.Join(folder, file), guardURL+file, sha); err != nil {
				return err
			}
		}
		return nil
	}
	engine := privacyEngine()
	zipName := "pf-serve-" + engine.target + ".zip"
	archive := filepath.Join(folder, zipName)
	if err := fetchModelFile(archive, "https://github.com/yetone/magpie/releases/download/pf-v5/"+zipName, engine.archiveSHA); err != nil {
		return err
	}
	z, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer z.Close()
	found := false
	for _, part := range z.File {
		checksum, mode := "", os.FileMode(0600)
		if part.Name == engine.file {
			found = true
			checksum, mode = engine.fileSHA, 0700
		} else if !strings.HasPrefix(part.Name, "LICENSE-") || filepath.Base(part.Name) != part.Name {
			continue
		}
		r, err := part.Open()
		if err != nil {
			return err
		}
		err = storeAsset(filepath.Join(folder, part.Name), r, checksum, mode)
		r.Close()
		if err != nil {
			return err
		}
	}
	if !found {
		return errors.New("推理程序缺失")
	}
	path := filepath.Join(folder, pfFile)
	if validAsset(path, pfHash) {
		return nil
	}
	if home, err := os.UserHomeDir(); err == nil {
		cached := filepath.Join(home, ".cache", "magpie", "privacy-filter", pfFile)
		if validAsset(cached, pfHash) {
			f, err := os.Open(cached)
			if err != nil {
				return err
			}
			defer f.Close()
			return storeAsset(path, f, pfHash, 0600)
		}
	}
	return fetchModelFile(path, pfURL, pfHash)
}
