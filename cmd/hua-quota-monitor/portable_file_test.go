//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func testPortFile(t *testing.T, ext string) (string, string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(home, "thread-writer-locks"), 0700); err != nil {
		t.Fatal(err)
	}
	path := makeHistoryPath(t, home, "12", historyTestPrefix+historyTestA+"_"+historyTestB+ext)
	return home, path
}

func testPortItem(s string) string {
	return `{"type":"compaction","encrypted_content":"tide1:` + base64.StdEncoding.EncodeToString([]byte(s+strings.Repeat(" ", 1024))) + `"}`
}

func TestPortRollout(t *testing.T) {
	for _, ext := range []string{".jsonl", ".jsonl.zst"} {
		t.Run(ext, func(t *testing.T) {
			home, path := testPortFile(t, ext)
			item := testPortItem("完成 <A>，继续 🐦\n第二行")
			foreign := `{"type":"compaction","encrypted_content":"unchanged"}`
			untouched := `{"type":"event_msg","payload":` + item + `}` + "\r\n"
			row := `{"type":"response_item", "payload":` + item + `}` + "\n"
			end := `{"type":"compacted","payload":{"extra":` + item + `,"replacement_history":[` + foreign + `,` + item + `,` + item + `]}}`
			data := []byte(untouched + row + end)
			if ext == ".jsonl.zst" {
				z, err := zstd.NewWriter(nil)
				if err != nil {
					t.Fatal(err)
				}
				data = z.EncodeAll(data, nil)
				z.Close()
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			orig, err := rolloutIdentity(path)
			if err != nil {
				t.Fatal(err)
			}
			if changed, err := portRollout(context.Background(), home, path); err != nil || !changed {
				t.Fatal(changed, err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if os.SameFile(info, orig) {
				t.Fatal("未原子替换原文件")
			}
			if info.Mode().Perm() != orig.Mode().Perm() {
				t.Fatal("权限变化", info.Mode().Perm(), orig.Mode().Perm())
			}
			if !info.ModTime().Equal(orig.ModTime()) {
				t.Fatal("时间变化", info.ModTime(), orig.ModTime())
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if ext == ".jsonl.zst" {
				d, err := zstd.NewReader(nil)
				if err != nil {
					t.Fatal(err)
				}
				got, err = d.DecodeAll(got, nil)
				d.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			if len(got) != len(untouched+row+end) || !bytes.HasPrefix(got, []byte(untouched)) || got[len(untouched+row)-1] != '\n' || !bytes.Contains(got, []byte(foreign)) || bytes.Count(got, []byte(item)) != 2 || bytes.Count(got, []byte(codexSummaryPrefix)) != 3 || bytes.Count(got, []byte("第二行")) != 3 {
				t.Fatal("替换内容、范围或行偏移不符合预期")
			}
			for _, line := range bytes.Split(got, []byte("\n")) {
				if !json.Valid(line) {
					t.Fatal("破坏了 JSON")
				}
			}
			if changed, err := portRollout(context.Background(), home, path); err != nil || changed {
				t.Fatal(changed, err)
			}
		})
	}
}

func TestPortRolloutRefusesUnsafeChange(t *testing.T) {
	home, path := testPortFile(t, ".jsonl")
	data := []byte(`{"type":"response_item","payload":` + testPortItem("继续") + `}` + "\n")
	check := func(ctx context.Context, raw []byte, want error) {
		t.Helper()
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if ok, err := portRollout(ctx, home, path); ok || err == nil || want != nil && !errors.Is(err, want) {
			t.Fatal(ok, err)
		}
		if b, err := os.ReadFile(path); err != nil || !bytes.Equal(b, raw) {
			t.Fatal("原文件被修改", err)
		}
	}
	check(context.Background(), append(data, `{"type":"response_item","payload":{"type":"compaction","encrypted_content":"tide1:YWJj"}}`...), nil)
	check(context.Background(), append(data, `{"type":"response_item","payload":{"type":"compaction","encrypted_content":"tide1:!!!"}}`...), nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	check(ctx, data, context.Canceled)
	if err := os.Remove(filepath.Join(home, "thread-writer-locks")); err != nil {
		t.Fatal(err)
	}
	check(context.Background(), data, errRolloutBusy)
}

func TestPortRefusesSymlink(t *testing.T) {
	home, path := testPortFile(t, ".jsonl")
	if err := os.Symlink(path, path+".zst"); err != nil {
		t.Skip(err)
	}
	if ok, err := portRollout(context.Background(), home, path+".zst"); ok || err == nil {
		t.Fatal("不能通过软链接转换历史文件")
	}
}
