//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCheckpointPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway-checkpoints.json")
	start := func() *modelGateway {
		g := &modelGateway{key: "fake-gateway-key"}
		if err := g.loadCheckpoints(path); err != nil {
			t.Fatal(err)
		}
		return g
	}
	const seal = "fake-private-seal"
	const account = "private-account"
	response := []byte(`{"output":[{"type":"compaction","encrypted_content":"fake-private-seal"},{"type":"reasoning","encrypted_content":"fake-reasoning"}]}`)
	message := []byte(`{"type":"message","role":"user","content":"private-summary"}`)
	g := start()
	if err := g.saveSummary(seal, account, message); err != nil {
		t.Fatal(err)
	}
	if err := g.rememberCheckpoints(response, account); err != nil {
		t.Fatal(err)
	}
	if err := g.rememberCheckpoints(response, "other"); !errors.Is(err, errCheckpointConflict) {
		t.Fatal("不能改写原归属", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "private-") || len(g.checkpoints.owners) != 1 {
		t.Fatal("摘要或账号泄露，或误记推理项", err)
	}
	for _, file := range []string{path, filepath.Join(filepath.Dir(path), "gateway-summary.key")} {
		if info, err := os.Stat(file); err != nil || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
			t.Fatal("文件权限不安全", err)
		}
	}
	g = start()
	for _, kind := range []string{"compaction", "context_compaction", "compaction_summary"} {
		entry, err := g.checkpointOwner([]byte(fmt.Sprintf(`{"input":[{"type":%q,"encrypted_content":"fake-private-seal"}]}`, kind)))
		if err != nil || entry.Account != g.accountHash(account) {
			t.Fatal(kind, entry, err)
		}
	}
	if got, err := g.readSummary(seal); err != nil || !bytes.Equal(got, message) {
		t.Fatal("重启后摘要不可读", err)
	}
	if _, err := g.checkpointOwner([]byte(`{"input":[{"type":"compaction","encrypted_content":"fake-private-seal"},{"type":"context_compaction","encrypted_content":"unknown"}]}`)); !errors.Is(err, errCheckpointConflict) {
		t.Fatal("未知摘要不能借用另一摘要的归属", err)
	}
	if err := g.rememberCheckpoints([]byte(`{"output":[{"type":"compaction_summary","encrypted_content":"two"}]}`), "second"); err != nil {
		t.Fatal(err)
	}
	if _, err := g.checkpointOwner([]byte(`{"input":[{"type":"compaction","encrypted_content":"fake-private-seal"},{"type":"context_compaction","encrypted_content":"two"}]}`)); !errors.Is(err, errCheckpointConflict) {
		t.Fatal("混合账号摘要未拒绝", err)
	}
	if err := os.Remove(filepath.Join(filepath.Dir(path), "gateway-summary.key")); err != nil {
		t.Fatal(err)
	}
	if _, err := g.readSummary(seal); err == nil {
		t.Fatal("遗失密钥不应被当作无摘要")
	}
	if err := g.saveSummary("new", account, message); err == nil {
		t.Fatal("遗失密钥不应重建")
	}
}

func TestCheckpointLimitsAndAuthentication(t *testing.T) {
	g := &modelGateway{key: "test"}
	if err := g.loadCheckpoints(""); err != nil {
		t.Fatal(err)
	}
	if err := g.saveSummary("first", "one", []byte(`{"text":"hidden"}`)); err != nil {
		t.Fatal(err)
	}
	if msg, err := g.readSummary("first"); err != nil || len(msg) == 0 {
		t.Fatal(err)
	}
	db := g.checkpoints.owners
	db[g.checkpointHash("copy")] = db[g.checkpointHash("first")]
	if _, err := g.readSummary("copy"); err == nil {
		t.Fatal("摘要密文替换未识别")
	}
	old := db[g.checkpointHash("first")]
	old.Seen = time.Now().Add(-time.Hour)
	db[g.checkpointHash("copy")] = old
	old.Seen = time.Now().Add(-checkpointLifetime)
	db[g.checkpointHash("first")] = old
	if msg, err := g.readSummary("first"); err != nil || msg != nil {
		t.Fatal("过期摘要被读取", err)
	}
	if err := g.saveSummary("large", "one", []byte(`"`+strings.Repeat("x", checkpointSummaryLimit)+`"`)); err == nil {
		t.Fatal("过大摘要被保存")
	}
	items := make([]checkpointItem, checkpointLimit)
	for i := range items {
		items[i] = checkpointItem{Type: "compaction", Sealed: fmt.Sprint(i)}
	}
	raw, _ := json.Marshal(map[string]any{"output": items})
	if err := g.rememberCheckpoints(raw, "one"); err != nil {
		t.Fatal(err)
	}
	if len(db) != checkpointLimit || db[g.checkpointHash("copy")].Account != "" || db[g.checkpointHash("first")].Account != "" {
		t.Fatal("未正确淘汰旧记录")
	}
}
