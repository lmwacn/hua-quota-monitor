//go:build (darwin && cgo) || windows

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// 先扫描，再写同目录临时文件。仅发布时持有 Codex 的协调锁，避免阻塞其他会话。
func portRollout(ctx context.Context, home, path string) (bool, error) {
	id, _ := historyIDs(filepath.Base(path))
	root, err := historyRoot(home)
	if err != nil {
		return false, err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || id == "" || !filepath.IsLocal(rel) || filepath.Clean(path) != path {
		return false, os.ErrInvalid
	}
	checkDir := func() error {
		for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
			info, err := os.Lstat(dir)
			if err != nil {
				return err
			}
			if !plainDirectory(info) {
				return os.ErrInvalid
			}
			if dir == root {
				return nil
			}
			if dir == filepath.Dir(dir) {
				return os.ErrInvalid
			}
		}
	}
	if err := checkDir(); err != nil {
		return false, err
	}
	file, err := openRollout(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, os.ErrInvalid
	}
	packed := strings.HasSuffix(path, ".zst")
	pass := func(w io.Writer) (bool, error) {
		var src io.Reader = io.NewSectionReader(file, 0, info.Size())
		if packed {
			dec, err := zstd.NewReader(src, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(128<<20))
			if err != nil {
				return false, err
			}
			defer dec.Close()
			src = dec
		}
		return portRolloutLines(ctx, src, w)
	}
	if found, err := pass(nil); err != nil || !found {
		return false, err
	}
	tmp, err := createPrivateTemp(filepath.Dir(path))
	if err != nil {
		return false, err
	}
	defer func() { tmp.Close(); os.Remove(tmp.Name()) }()
	var w io.Writer = tmp
	var enc *zstd.Encoder
	if packed {
		enc, err = zstd.NewWriter(tmp, zstd.WithEncoderConcurrency(1))
		if err != nil {
			return false, err
		}
		w = enc
	}
	out := bufio.NewWriterSize(w, 64<<10)
	changed, err := pass(out)
	if err == nil {
		err = out.Flush()
	}
	if enc != nil {
		if e := enc.Close(); err == nil {
			err = e
		}
	}
	if err != nil {
		return false, err
	}
	if !changed {
		return false, errRolloutBusy
	}
	if err = tmp.Sync(); err != nil {
		return false, err
	}
	if err = tmp.Close(); err != nil {
		return false, err
	}
	if err = os.Chmod(tmp.Name(), info.Mode().Perm()); err != nil {
		return false, err
	}
	if err = os.Chtimes(tmp.Name(), info.ModTime(), info.ModTime()); err != nil {
		return false, err
	}
	locked, err := withRolloutLock(home, id, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := checkDir(); err != nil {
			return err
		}
		now, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !os.SameFile(info, now) || now.Size() != info.Size() || !now.ModTime().Equal(info.ModTime()) || info.Mode() != now.Mode() {
			return errRolloutBusy
		}
		// Windows 即使授予共享删除权限，MoveFileEx 仍可能拒绝覆盖打开的目标。
		if runtime.GOOS == "windows" {
			if err := file.Close(); err != nil {
				return err
			}
		}
		return replacePrivate(tmp.Name(), path)
	})
	if err != nil {
		return false, err
	}
	if !locked {
		return false, errRolloutBusy
	}
	return true, nil
}

func portRolloutLines(ctx context.Context, src io.Reader, w io.Writer) (bool, error) {
	limited := &io.LimitedReader{R: src, N: 1 << 30}
	scan := bufio.NewScanner(limited)
	scan.Buffer(make([]byte, 64<<10), 128<<20)
	scan.Split(func(data []byte, eof bool) (int, []byte, error) {
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			return i + 1, data[:i+1], nil
		}
		if eof && len(data) > 0 {
			return len(data), data, nil
		}
		return 0, nil, nil
	})
	changed := false
	for scan.Scan() {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		line := scan.Bytes()
		if bytes.Contains(line, []byte(tideSummaryMark)) {
			edited, err := portRolloutLine(line)
			if err != nil {
				return false, err
			}
			changed = changed || edited
			if w == nil && changed {
				return true, nil
			}
		}
		if w != nil {
			if _, err := w.Write(line); err != nil {
				return false, err
			}
		}
	}
	if limited.N == 0 {
		return false, errors.New("会话超过整理大小上限")
	}
	return changed, scan.Err()
}

// 按字段定位 JSON 原文，不重新序列化其他字段、附件或工具返回值。
func rolloutField(raw []byte, name string) ([]byte, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil, os.ErrInvalid
	}
	var field []byte
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return nil, err
		}
		var v json.RawMessage
		if err = d.Decode(&v); err != nil {
			return nil, err
		}
		if key == name {
			if field != nil {
				return nil, os.ErrInvalid
			}
			end := int(d.InputOffset())
			field = raw[end-len(v) : end]
		}
	}
	return field, nil
}

func portRolloutLine(line []byte) (bool, error) {
	var row struct{ Type string }
	if err := json.Unmarshal(line, &row); err != nil {
		return false, err
	}
	if row.Type != "compacted" && row.Type != "response_item" {
		return false, nil
	}
	payload, err := rolloutField(line, "payload")
	if err != nil {
		return false, err
	}
	if row.Type == "response_item" {
		return portRolloutItem(payload)
	}
	items, err := rolloutField(payload, "replacement_history")
	if err != nil {
		return false, err
	}
	if items == nil || bytes.Equal(items, []byte("null")) {
		return false, nil
	}
	d := json.NewDecoder(bytes.NewReader(items))
	if tok, err := d.Token(); err != nil || tok != json.Delim('[') {
		return false, os.ErrInvalid
	}
	changed := false
	for d.More() {
		var v json.RawMessage
		if err := d.Decode(&v); err != nil {
			return false, err
		}
		end := int(d.InputOffset())
		edited, err := portRolloutItem(items[end-len(v) : end])
		if err != nil {
			return false, err
		}
		changed = changed || edited
	}
	return changed, nil
}

func portRolloutItem(raw []byte) (bool, error) {
	if !bytes.Contains(raw, []byte(tideSummaryMark)) {
		return false, nil
	}
	var cp checkpointItem
	if err := json.Unmarshal(raw, &cp); err != nil {
		return false, err
	}
	if cp.Type != "compaction" || !strings.HasPrefix(cp.Sealed, tideSummaryMark) {
		return false, nil
	}
	msg, err := decodeHandoff(cp.Sealed)
	if err != nil {
		return false, err
	}
	// Codex 分支和回滚记录通过字节偏移引用历史，不允许改变后续记录的位置。
	if len(msg) > len(raw) {
		return false, errors.New("会话摘要空间不足，无法保持字节偏移")
	}
	copy(raw, msg)
	for i := len(msg); i < len(raw); i++ {
		raw[i] = ' '
	}
	return true, nil
}
