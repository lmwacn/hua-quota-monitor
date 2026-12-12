//go:build (darwin && cgo) || windows

package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var errRolloutBusy = errors.New("Codex 正在使用会话或缺少写锁目录")

// 只处理 Tide 实际生成过压缩项的线程。待办仅记录线程 ID，不再复制摘要或会话。
type rolloutQueue struct {
	home, root string
	mu         sync.Mutex
	draining   sync.Mutex
	warning    atomic.Bool
}

func (q *rolloutQueue) dir() string { return filepath.Join(q.root, "pending-rollouts") }

func (q *rolloutQueue) mark(r *http.Request) error {
	if q == nil {
		return nil
	}
	id := r.Header.Get("Thread-Id")
	if id == "" {
		id = r.Header.Get("Session_id")
	}
	if !historyUUID.MatchString(id) {
		return errors.New("没有可核对的会话 ID")
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return writePrivate(filepath.Join(q.dir(), strings.ToLower(id)), nil)
}

func (q *rolloutQueue) drain(ctx context.Context) error {
	if q == nil {
		return nil
	}
	if !q.draining.TryLock() {
		return errRolloutBusy
	}
	defer q.draining.Unlock()
	dir := q.dir()
	stat, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !plainDirectory(stat) {
		return os.ErrInvalid
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var index historyIndex
	var first error
	for _, e := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !historyUUID.MatchString(e.Name()) || !e.Type().IsRegular() {
			continue
		}
		if err := q.convert(ctx, &index, e.Name()); err != nil && (first == nil || errors.Is(first, errRolloutBusy)) {
			first = err
		}
	}
	return first
}

func (q *rolloutQueue) convert(ctx context.Context, index *historyIndex, id string) error {
	marker := filepath.Join(q.dir(), id)
	original, err := rolloutIdentity(marker)
	if err != nil {
		return err
	}
	// 避免为仍在写入的长会话反复生成整份临时文件。发布前仍会再次加锁。
	available, err := withRolloutLock(q.home, id, func() error { return nil })
	if err != nil {
		return err
	}
	if !available {
		return errRolloutBusy
	}
	paths, err := index.candidates(ctx, q.home, id)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	changed := false
	for _, path := range paths {
		thread, _ := historyIDs(filepath.Base(path))
		if thread != id {
			continue
		}
		ok, err := portRollout(ctx, q.home, path)
		if err != nil {
			return err
		}
		changed = changed || ok
	}
	// 客户端可能尚未写入；最近的未命中项留给下一轮。
	if !changed && time.Since(original.ModTime()) < 24*time.Hour {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	current, err := os.Lstat(marker)
	if err != nil {
		return err
	}
	if !os.SameFile(original, current) {
		return nil
	}
	return os.Remove(marker)
}

func (q *rolloutQueue) run(timeout time.Duration, disconnect bool) {
	if q == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	err := q.drain(ctx)
	if disconnect || !errors.Is(err, errRolloutBusy) {
		q.warning.Store(err != nil)
	}
}

func (q *rolloutQueue) maintain() {
	for {
		q.run(30*time.Second, false)
		time.Sleep(2 * time.Minute)
	}
}

// Windows 的路径 Stat 可能延迟到 SameFile 时才获取文件 ID，必须在替换前固定身份。
func rolloutIdentity(path string) (os.FileInfo, error) {
	f, err := openNoFollow(path)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return info, err
}
