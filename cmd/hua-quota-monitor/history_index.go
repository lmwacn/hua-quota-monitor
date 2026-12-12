//go:build (darwin && cgo) || windows

package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	historyPartLimit = 8
	historyIDLimit   = 65536
	historyDirLimit  = 4096
)

var (
	historyUUID         = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	errHistoryAmbiguous = errors.New("同一会话对应多个历史文件，无法确认来源")
)

type historyIndex struct {
	mu       sync.RWMutex
	snapshot *historyIndexSnapshot
}

type historyIndexSnapshot struct {
	root  string
	paths map[string][]string
	dirs  map[string]os.FileInfo
}

func historyIDs(name string) (string, string) {
	name = strings.TrimSuffix(name, ".zst")
	if !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, ".jsonl") {
		return "", ""
	}
	stem := strings.TrimSuffix(name[len("rollout-"):], ".jsonl")
	const layout = "2006-01-02T15-04-05"
	if len(stem) <= len(layout) || stem[len(layout)] != '-' {
		return "", ""
	}
	if _, err := time.Parse(layout, stem[:len(layout)]); err != nil {
		return "", ""
	}
	first, second, pair := strings.Cut(stem[len(layout)+1:], "_")
	if !historyUUID.MatchString(first) || pair && !historyUUID.MatchString(second) {
		return "", ""
	}
	return strings.ToLower(first), strings.ToLower(second)
}

func historyRoot(home string) (string, error) {
	if !filepath.IsAbs(home) || filepath.Clean(home) != home {
		return "", os.ErrInvalid
	}
	info, err := os.Lstat(home)
	if err != nil {
		return "", err
	}
	if !plainDirectory(info) {
		return "", os.ErrInvalid
	}
	return filepath.Join(home, "sessions"), nil
}

// 目录项变化也可能意味着新增重名文件，不能只检查缓存命中的旧路径。
func (s *historyIndexSnapshot) current(ctx context.Context, root string) bool {
	if s.root != root {
		return false
	}
	for path, prev := range s.dirs {
		if ctx.Err() != nil {
			return false
		}
		info, err := os.Lstat(path)
		if err != nil || !plainDirectory(info) || !os.SameFile(prev, info) || !prev.ModTime().Equal(info.ModTime()) {
			return false
		}
	}
	return true
}

func (idx *historyIndex) refresh(ctx context.Context, home string) error {
	root, err := historyRoot(home)
	if err != nil {
		return err
	}
	_, err = idx.scan(ctx, root, "")
	return err
}

func (idx *historyIndex) candidates(ctx context.Context, home, id string) ([]string, error) {
	if !historyUUID.MatchString(id) {
		return nil, os.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := historyRoot(home)
	if err != nil {
		return nil, err
	}
	id = strings.ToLower(id)
	idx.mu.RLock()
	cached := idx.snapshot
	idx.mu.RUnlock()
	var paths []string
	if cached != nil && len(cached.paths[id]) != 0 && cached.current(ctx, root) {
		paths = cached.paths[id]
	} else if paths, err = idx.scan(ctx, root, id); err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, os.ErrNotExist
	}
	if len(paths) > historyPartLimit {
		return nil, errHistoryAmbiguous
	}
	for _, path := range paths {
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, os.ErrInvalid
		}
	}
	result := slices.Clone(paths)
	slices.Sort(result)
	return result, nil
}

// 多留一个分卷标记超限，避免取前八个而遗漏后续同名文件。
func addHistoryPart(paths []string, path string) []string {
	if len(paths) > historyPartLimit || slices.Contains(paths, path) {
		return paths
	}
	return append(paths, path)
}

// 索引超限时仍扫描到末尾，只保留本次查询结果，不发布不完整的索引。
func (idx *historyIndex) scan(ctx context.Context, root, wanted string) ([]string, error) {
	s := &historyIndexSnapshot{root: root, paths: make(map[string][]string), dirs: make(map[string]os.FileInfo)}
	var found []string
	add := func(id, path string) {
		if id == "" {
			return
		}
		if id == wanted {
			found = addHistoryPart(found, path)
		}
		if s == nil {
			return
		}
		s.paths[id] = addHistoryPart(s.paths[id], path)
		if len(s.paths) > historyIDLimit {
			s = nil
		}
	}
	var visit func(string, int) error
	visit = func(dir string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		if !plainDirectory(info) {
			return os.ErrInvalid
		}
		if s != nil {
			s.dirs[dir] = info
			if len(s.dirs) > historyDirLimit {
				s = nil
			}
		}
		f, err := os.Open(dir)
		if err != nil {
			return err
		}
		defer f.Close()
		actual, err := f.Stat()
		if err != nil {
			return err
		}
		if !os.SameFile(info, actual) {
			return os.ErrInvalid
		}
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			entries, err := f.ReadDir(128)
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			for _, e := range entries {
				if e.IsDir() && depth < 3 {
					if err := visit(filepath.Join(dir, e.Name()), depth+1); err != nil {
						return err
					}
				} else if e.Type().IsRegular() {
					a, b := historyIDs(e.Name())
					if a != "" {
						path := filepath.Join(dir, e.Name())
						add(a, path)
						add(b, path)
					}
				}
			}
		}
	}
	if err := visit(root, 0); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	idx.mu.Lock()
	idx.snapshot = s
	idx.mu.Unlock()
	return found, nil
}
