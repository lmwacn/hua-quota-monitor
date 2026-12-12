//go:build (darwin && cgo) || windows

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

var errHistoryRollback = errors.New("会话含撤回记录，无法安全摘录，请恢复原线路或新建会话")

func recoveryError(w http.ResponseWriter, err error) {
	if errors.Is(err, errHistoryRollback) || errors.Is(err, errHistoryAmbiguous) {
		gatewayError(w, http.StatusConflict, err.Error())
		return
	}
	gatewayError(w, http.StatusServiceUnavailable, "无法安全读取或检查会话摘要，未转发")
}

func (g *modelGateway) canRecover() bool {
	return g.localEnabled != nil && g.localEnabled() && g.nativeAuthFile != ""
}

// 索引只保留路径。退出或断开时无需改写 Codex 的会话，原生压缩记录始终保留。
func (g *modelGateway) maintainHistory(ctx context.Context) {
	timer := time.NewTimer(2 * time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if g.canRecover() {
				scan, cancel := context.WithTimeout(ctx, 30*time.Second)
				err := g.history.refresh(scan, filepath.Dir(g.nativeAuthFile))
				cancel()
				if err != nil && ctx.Err() == nil && !errors.Is(err, os.ErrNotExist) {
					g.historyWarning.Store(true)
				} else {
					g.historyWarning.Store(false)
				}
			}
			timer.Reset(10 * time.Minute)
		}
	}
}

type historySnapshot struct {
	key, matched string
	at           time.Time
	files        map[string]os.FileInfo
	msg          json.RawMessage
}

func (s historySnapshot) valid(key string, paths []string) bool {
	if key != s.key || time.Since(s.at) > 10*time.Minute || len(paths) != len(s.files) {
		return false
	}
	for _, path := range paths {
		old := s.files[path]
		info, err := os.Lstat(path)
		if err != nil || old == nil || !os.SameFile(info, old) || info.Size() != old.Size() {
			return false
		}
		if !info.ModTime().Equal(old.ModTime()) {
			return false
		}
	}
	return true
}

func (g *modelGateway) recoverMessage(r *http.Request, seal string) (json.RawMessage, error) {
	login, _ := r.Context().Value(nativeLoginKey{}).(string)
	if login == "" || !g.canRecover() || seal == "" {
		return nil, nil
	}
	id := r.Header.Get("Thread-Id")
	if id == "" {
		id = r.Header.Get("Session_id")
	}
	if !historyUUID.MatchString(id) {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	// 同一时刻只允许读取一份可能含大图片的会话文件。
	g.localReads.Lock()
	defer g.localReads.Unlock()
	if ctx.Err() != nil || !g.canRecover() {
		return nil, nil
	}
	home := filepath.Dir(g.nativeAuthFile)
	paths, err := g.history.candidates(ctx, home, id)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	key := g.accountHash(login + "\x00" + id + "\x00" + seal)
	if g.snapshot.valid(key, paths) {
		return g.snapshot.msg, nil
	}
	next := historySnapshot{key: key, files: make(map[string]os.FileInfo)}
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		msg, info, err := scanRollout(ctx, path, id, seal)
		if err != nil {
			return nil, err
		}
		next.files[path] = info
		if msg == nil {
			continue
		}
		if next.matched != "" {
			return nil, errHistoryAmbiguous
		}
		next.matched, next.msg = path, msg
	}
	if next.msg == nil || !g.canRecover() {
		return nil, nil
	}
	next.at = time.Now()
	g.snapshot = next
	return next.msg, nil
}

func scanRollout(ctx context.Context, path, id, seal string) (json.RawMessage, os.FileInfo, error) {
	f, err := openRollout(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil, errors.New("会话文件不可读")
	}
	// 读取打开时的长度，避开 Codex 之后追加的内容。
	var src io.Reader = io.NewSectionReader(f, 0, info.Size())
	if strings.HasSuffix(path, ".zst") {
		z, err := zstd.NewReader(src, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(128<<20))
		if err != nil {
			return nil, nil, err
		}
		defer z.Close()
		src = z
	}
	msg, err := excerptAtCheckpoint(ctx, src, id, seal)
	return msg, info, err
}

// 只取匹配压缩点之前的可见记录。分支文件可能拼接了父会话，遇到其他身份就清空摘录。
func excerptAtCheckpoint(ctx context.Context, src io.Reader, id, seal string) (json.RawMessage, error) {
	var excerpt localExcerpt
	active := false
	var matched json.RawMessage
	limited := &io.LimitedReader{R: src, N: 1 << 30}
	lines := bufio.NewScanner(limited)
	lines.Buffer(make([]byte, 64<<10), 128<<20)
	for lines.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		raw := lines.Bytes()
		var line struct {
			Type    string
			Payload struct {
				ID      string
				Session string           `json:"session_id"`
				History []checkpointItem `json:"replacement_history"`
				Type    string
				Sealed  string `json:"encrypted_content"`
			}
		}
		if err := json.Unmarshal(raw, &line); err != nil {
			return nil, err
		}
		p := line.Payload
		if line.Type == "session_meta" {
			active = id != "" && (p.ID == id || p.Session == id)
			excerpt = localExcerpt{}
			continue
		}
		if !active {
			continue
		}
		// 撤回记录也可能出现在压缩点之后，必须核对至文件末尾。
		if line.Type == "event_msg" && p.Type == "thread_rolled_back" {
			return nil, errHistoryRollback
		}
		if matched != nil {
			continue
		}
		switch line.Type {
		case "compacted":
			for _, s := range checkpointSeals(p.History) {
				if s == seal {
					matched = excerpt.message()
					continue
				}
			}
		case "response_item":
			if p.Sealed == seal && len(checkpointSeals([]checkpointItem{{Type: p.Type, Sealed: p.Sealed}})) != 0 {
				matched = excerpt.message()
				continue
			}
			if p.Type == "reasoning" {
				continue
			}
			var item struct{ Payload json.RawMessage }
			if err := json.Unmarshal(raw, &item); err != nil {
				return nil, err
			}
			excerpt.add(item.Payload)
		}
	}
	if limited.N == 0 {
		return nil, errors.New("历史记录超出读取上限")
	}
	return matched, lines.Err()
}

func serveLocalCompact(w http.ResponseWriter, body []byte, trace *routeEntry) bool {
	data, err := localCompactResponse(body)
	if err != nil {
		return false
	}
	trace.Strategy = "本地摘录压缩"
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if _, err = w.Write(data); err != nil {
		trace.interrupted = true
	}
	return true
}
