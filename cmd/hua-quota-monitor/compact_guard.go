//go:build (darwin && cgo) || windows

// 改编自 yetone/magpie 的 codex_compact_guard.go，见 internal/magpie/LICENSE。
package main

import (
	"net/http"
	"sync"
	"time"
)

// 避免客户端在每次对话后重复请求已经连续失败的模型摘要。
const (
	compactFailsMost = 3
	compactHeldFor   = 5 * time.Minute
)

type compactFails struct {
	mu sync.Mutex
	m  map[string]compactFail
}

type compactFail struct {
	n    int
	last time.Time
}

func (f *compactFails) held(key string) bool {
	if key == "" {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.m[key]
	return ok && c.n >= compactFailsMost && time.Since(c.last) < compactHeldFor
}

func (f *compactFails) failed(key string, status int) {
	if key == "" || status == http.StatusUnauthorized || status == http.StatusForbidden {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.m == nil {
		f.m = map[string]compactFail{}
	}
	c := f.m[key]
	if time.Since(c.last) >= compactHeldFor {
		c.n = 0
	}
	c.n, c.last = c.n+1, time.Now()
	f.m[key] = c
	for k, v := range f.m {
		if time.Since(v.last) >= compactHeldFor {
			delete(f.m, k)
		}
	}
}

func (f *compactFails) done(key string) {
	if key == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.m, key)
}
