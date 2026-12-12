//go:build (darwin && cgo) || windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	historyTestA      = "0194269a-ba41-7ccc-854e-38bf20200000"
	historyTestB      = "0194269a-ba41-7ccc-854e-38bf20200001"
	historyTestC      = "0194269a-ba41-7ccc-854e-38bf20200002"
	historyTestPrefix = "rollout-2026-12-12T16-17-28-"
)

func makeHistoryPath(t *testing.T, home, day, name string) string {
	t.Helper()
	dir := filepath.Join(home, "sessions", "2026", "12", day)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestHistoryIndexLookup(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	a := makeHistoryPath(t, home, "12", historyTestPrefix+historyTestA+"_"+historyTestB+".jsonl.zst")
	var idx historyIndex
	find := func(id, want string) {
		t.Helper()
		got, err := idx.candidates(ctx, home, id)
		if err != nil || len(got) != 1 || got[0] != want {
			t.Fatalf("索引 %s 得到 %q, %v", id, got, err)
		}
	}
	find(historyTestA, a)
	find(strings.ToUpper(historyTestB), a)
	if err := idx.refresh(ctx, home); err != nil {
		t.Fatal(err)
	}
	c := makeHistoryPath(t, home, "13", historyTestPrefix+historyTestC+".jsonl")
	find(historyTestC, c)
	other := makeHistoryPath(t, home, "13", historyTestPrefix+historyTestA+".jsonl")
	// 避免依赖底层文件系统的目录时间精度。
	future := time.Now().Add(time.Minute)
	if err := os.Chtimes(filepath.Dir(c), future, future); err != nil {
		t.Fatal(err)
	}
	if got, err := idx.candidates(ctx, home, historyTestA); err != nil || !slices.Equal(got, []string{a, other}) {
		t.Fatal("未找到完整分卷", got, err)
	}
	find(historyTestB, a)
	if _, err := idx.candidates(ctx, t.TempDir(), historyTestB); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("误用了另一个 HOME 的索引", err)
	}
}

func TestHistoryIndexRejectsInvalid(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	var idx historyIndex
	for _, bad := range []string{"", "../" + historyTestA, historyTestA + ".jsonl", historyTestA + "_", "{" + historyTestA + "}"} {
		if _, err := idx.candidates(ctx, home, bad); !errors.Is(err, os.ErrInvalid) {
			t.Fatal(bad, err)
		}
	}
	for _, bad := range []string{historyTestPrefix + historyTestA + ".jsonl.bak", historyTestPrefix + historyTestA + "_.jsonl", historyTestPrefix + historyTestA + "_x.jsonl.zst", "rollout-2026-02-30T16-17-28-" + historyTestA + ".jsonl"} {
		makeHistoryPath(t, home, "12", bad)
	}
	if _, err := idx.candidates(ctx, home, historyTestA); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := idx.refresh(cancelled, home); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestHistoryIndexNoLinks(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	other := t.TempDir()
	name := historyTestPrefix + historyTestA + ".jsonl"
	file := makeHistoryPath(t, other, "12", name)
	root := filepath.Join(home, "sessions")
	if err := os.Symlink(filepath.Join(other, "sessions"), root); err != nil {
		t.Skip("无符号链接权限", err)
	}
	var idx historyIndex
	if _, err := idx.candidates(ctx, home, historyTestA); err == nil {
		t.Fatal("误跟随 sessions 链接")
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, filepath.Join(root, name)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(file), filepath.Join(root, "2026")); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.candidates(ctx, home, historyTestA); err == nil {
		t.Fatal("误跟随历史链接")
	}
}

func TestHistoryIndexConcurrent(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	want := makeHistoryPath(t, home, "12", historyTestPrefix+historyTestA+".jsonl")
	var idx historyIndex
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := idx.refresh(ctx, home); err != nil {
				t.Error(err)
			}
			if got, err := idx.candidates(ctx, home, historyTestA); err != nil || len(got) != 1 || got[0] != want {
				t.Error(got, err)
			}
		}()
	}
	wg.Wait()
}

func TestHistoryIndexCandidateLimit(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	var idx historyIndex
	var want []string
	for i := 1; i <= 9; i++ {
		path := makeHistoryPath(t, home, fmt.Sprintf("%02d", i), historyTestPrefix+historyTestA+"_"+historyTestA+".jsonl")
		want = append(want, path)
		if err := idx.refresh(ctx, home); err != nil {
			t.Fatal(err)
		}
		got, err := idx.candidates(ctx, home, historyTestA)
		if i == 9 {
			if !errors.Is(err, errHistoryAmbiguous) || len(got) != 0 {
				t.Fatal("超过八个分卷必须拒绝", err, got)
			}
		} else if err != nil || !slices.Equal(got, want) {
			t.Fatal("相同 UUID 不应重复计数", err, got)
		}
	}
}
