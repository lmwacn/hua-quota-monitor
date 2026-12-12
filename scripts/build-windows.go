//go:build ignore

// 在仓库根目录运行 go run ./scripts/build-windows.go。
package main

import (
	"archive/zip"
	"bytes"
	"debug/pe"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const application = "./cmd/hua-quota-monitor"

func command(arch string, args ...string) *exec.Cmd {
	cmd := exec.Command("go", args...)
	cmd.Stderr = os.Stderr
	if arch != "" {
		cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH="+arch, "CGO_ENABLED=0")
	}
	return cmd
}

func notices() ([]byte, error) {
	var result bytes.Buffer
	include := func(name, file string) error {
		text, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		fmt.Fprintf(&result, "===== %s =====\n\n%s\n\n", name, text)
		return nil
	}
	if err := include("Go", filepath.Join(runtime.GOROOT(), "LICENSE")); err != nil {
		return nil, err
	}
	for _, name := range []string{"NOTICE", "LICENSE", "Apache-2.0.txt"} {
		if err := include("Magpie / "+name, "internal/magpie/"+name); err != nil {
			return nil, err
		}
	}
	// 只收集实际链接的模块，新增依赖缺许可证时让构建明确失败。
	output, err := command("amd64", "list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}|{{.Dir}}{{end}}{{end}}", application).Output()
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(string(output), "\n") {
		name, dir, ok := strings.Cut(strings.TrimSpace(line), "|")
		if !ok || seen[name] {
			continue
		}
		seen[name] = true
		file := "LICENSE"
		if strings.HasPrefix(name, "github.com/jchv/go-winloader ") {
			file = "LICENSE.md"
		}
		if err := include(name, filepath.Join(dir, file)); err != nil {
			return nil, err
		}
		switch strings.Fields(name)[0] {
		case "github.com/jchv/go-webview2":
			if err := include("Microsoft WebView2Loader", filepath.Join(dir, "webviewloader/sdk/LICENSE.txt")); err != nil {
				return nil, err
			}
		case "github.com/klauspost/compress":
			if err := include("xxhash", filepath.Join(dir, "zstd/internal/xxhash/LICENSE.txt")); err != nil {
				return nil, err
			}
		}
	}
	return result.Bytes(), nil
}

func build(arch string, licenses []byte) error {
	dir := filepath.Join("dist", "windows-"+arch)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	exe := filepath.Join(dir, "Tide.exe")
	if err := command(arch, "build", "-trimpath", "-buildvcs=false", "-ldflags=-H windowsgui -s -w", "-o", exe, application).Run(); err != nil {
		return err
	}
	if err := command("", "run", "github.com/tc-hib/go-winres@v0.3.3", "patch", "--in", "scripts/windows-resources.json", "--no-backup", exe).Run(); err != nil {
		return err
	}
	app, err := os.ReadFile(exe)
	if err != nil {
		return err
	}
	binary, err := pe.NewFile(bytes.NewReader(app))
	if err != nil {
		return err
	}
	want := map[string]uint16{"amd64": pe.IMAGE_FILE_MACHINE_AMD64, "arm64": pe.IMAGE_FILE_MACHINE_ARM64}
	header, ok := binary.OptionalHeader.(*pe.OptionalHeader64)
	if !ok || header.Subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_GUI || binary.Machine != want[arch] || binary.Section(".rsrc") == nil {
		return fmt.Errorf("Windows 程序架构、窗口类型或应用资源异常：%s", exe)
	}
	if arch == "amd64" {
		if err := os.WriteFile("dist/Tide.exe", app, 0755); err != nil {
			return err
		}
	}
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, name := range []string{"Tide.exe", "LICENSE", "THIRD-PARTY-NOTICES.txt", "docs/windows.md"} {
		var data []byte
		switch name {
		case "Tide.exe":
			data = app
		case "THIRD-PARTY-NOTICES.txt":
			data = licenses
		default:
			data, err = os.ReadFile(name)
			if err != nil {
				return err
			}
		}
		file, err := w.Create(filepath.Base(name))
		if err != nil {
			return err
		}
		if _, err = file.Write(data); err != nil {
			return err
		}
	}
	if err = w.Close(); err != nil {
		return err
	}
	target := "dist/Tide-windows-" + arch + ".zip"
	if err = os.WriteFile(target, buf.Bytes(), 0644); err != nil {
		return err
	}
	fmt.Println(target)
	return nil
}

func main() {
	licenses, err := notices()
	if err != nil {
		log.Fatal(err)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		if err := build(arch, licenses); err != nil {
			log.Fatalf("打包 Windows %s 失败：%v", arch, err)
		}
	}
}
