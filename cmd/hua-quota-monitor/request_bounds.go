//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
	"golang.org/x/sync/semaphore"
)

const (
	mib          = 1 << 20
	standardBody = 512 * mib
	// 解码器可能在首次输出前分配整个历史窗口，单独约束它，不限制流式输出总长。
	zstdWindow = 64 * mib
	bodyWait   = 100 * time.Second
)

type requestBounds struct {
	native, capacity int64
	room, admission  *semaphore.Weighted
}

func newRequestBounds(memory int64) *requestBounds {
	// 查不到物理内存时按下限运行，仍限制并发占用。
	capacity := max(64*mib, memory/32)
	return &requestBounds{min(2<<30, max(standardBody, memory/16)), capacity, semaphore.NewWeighted(capacity), semaphore.NewWeighted(1)}
}

var gatewayBounds = newRequestBounds(physicalMemory())

type requestLease struct {
	bounds   *requestBounds
	held     int64
	admitted bool
	wait     time.Duration
}

func (l *requestLease) finishAdmission() {
	if l.admitted {
		l.bounds.admission.Release(1)
		l.admitted = false
	}
}

func (l *requestLease) acquire(ctx context.Context, sem *semaphore.Weighted, n int64) error {
	if sem.TryAcquire(n) {
		return nil
	}
	start := time.Now()
	wait, cancel := context.WithTimeout(ctx, bodyWait-l.wait)
	defer cancel()
	err := sem.Acquire(wait, n)
	l.wait += time.Since(start)
	return err
}

func (l *requestLease) release() {
	if l.held > 0 {
		l.bounds.room.Release(l.held)
	}
}

// 未知解压长度时让一个请求逐步追加预算，避免多个请求各占一部分后互相等待。
func (l *requestLease) reserve(ctx context.Context, n int64) error {
	if n < mib || n <= l.held || l.held == l.bounds.capacity {
		return nil
	}
	if !l.admitted {
		if err := l.acquire(ctx, l.bounds.admission, 1); err != nil {
			return err
		}
		l.admitted = true
	}
	target := min(l.bounds.capacity, n)
	if err := l.acquire(ctx, l.bounds.room, target-l.held); err != nil {
		return err
	}
	l.held = target
	return nil
}

type wireReader struct {
	io.Reader
	ctl *http.ResponseController
	n   int64
}

func (r *wireReader) Read(p []byte) (int, error) {
	if err := r.ctl.SetReadDeadline(time.Now().Add(time.Minute)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return 0, err
	}
	n, err := r.Reader.Read(p)
	r.n += int64(n)
	return n, err
}

func bodySize(n int64) string {
	if n >= 1024 && n < mib {
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	}
	if n < mib {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f MiB", float64(n)/mib)
}

var requestBuffers = sync.Pool{New: func() any { return new([64 << 10]byte) }}

func (l *requestLease) read(w http.ResponseWriter, r *http.Request, limit int64, trace *routeEntry) ([]byte, int, string) {
	wire := &wireReader{Reader: http.MaxBytesReader(w, r.Body, limit), ctl: http.NewResponseController(w)}
	var body bytes.Buffer
	enc := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding")))
	compressed := enc != "" && enc != "identity"
	defer func() {
		l.finishAdmission()
		size := wire.n
		if r.ContentLength > 0 {
			size = r.ContentLength
		}
		trace.RequestSize = bodySize(size)
		if compressed && body.Len() > 0 {
			trace.RequestSize += " · 解压后 " + bodySize(int64(body.Len()))
		}
		_ = wire.ctl.SetReadDeadline(time.Time{})
	}()
	tooBig := func(which string) ([]byte, int, string) {
		return nil, 413, fmt.Sprintf("%s超过 %d MiB", which, limit/mib)
	}
	if r.ContentLength > limit {
		return tooBig("请求体")
	}
	if len(r.Header.Values("Content-Encoding")) > 1 {
		return nil, 415, "不支持多重请求编码"
	}
	ctx := r.Context()
	busy := func() ([]byte, int, string) { return nil, 503, "请求内存预算不足，请稍后重试" }
	if err := l.reserve(ctx, r.ContentLength); err != nil {
		return busy()
	}
	if !compressed && r.ContentLength > 0 {
		l.finishAdmission()
	}
	failure := func(err error) ([]byte, int, string) {
		var maxErr *http.MaxBytesError
		var timeout net.Error
		switch {
		case errors.Is(err, zstd.ErrWindowSizeExceeded), errors.Is(err, zstd.ErrDecoderSizeExceeded):
			return nil, 413, fmt.Sprintf("zstd 解压窗口超过 %d MiB", zstdWindow/mib)
		case errors.As(err, &maxErr):
			return tooBig("请求体")
		case errors.As(err, &timeout) && timeout.Timeout():
			return nil, 408, "读取请求超时"
		case compressed:
			return nil, 400, "压缩数据损坏或读取不完整"
		default:
			return nil, 400, "请求体读取失败或不完整"
		}
	}
	var reader io.Reader = wire
	switch enc {
	case "", "identity":
	case "zstd":
		d, err := zstd.NewReader(wire, zstd.WithDecoderConcurrency(1), zstd.WithDecoderLowmem(true), zstd.WithDecoderMaxMemory(zstdWindow), zstd.WithDecoderMaxWindow(zstdWindow))
		if err != nil {
			return failure(err)
		}
		defer d.Close()
		reader = d
	case "gzip", "x-gzip":
		d, err := gzip.NewReader(wire)
		if err != nil {
			return failure(err)
		}
		defer d.Close()
		reader = d
	default:
		return nil, 415, "仅支持未压缩、gzip 或 zstd 请求"
	}
	buf := requestBuffers.Get().(*[64 << 10]byte)
	defer requestBuffers.Put(buf)
	for {
		n, err := reader.Read(buf[:min(int64(len(buf)), limit+1-int64(body.Len()))])
		total := int64(body.Len()) + int64(n)
		if total > limit {
			if compressed {
				return tooBig("解压后请求体")
			}
			return tooBig("请求体")
		}
		if n > 0 {
			if !compressed && r.ContentLength > 0 && total > r.ContentLength {
				return failure(io.ErrUnexpectedEOF)
			}
			if err := l.reserve(ctx, total); err != nil {
				return busy()
			}
			body.Write(buf[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return failure(err)
		}
	}
	if r.ContentLength > 0 && wire.n != r.ContentLength {
		return failure(io.ErrUnexpectedEOF)
	}
	return body.Bytes(), 0, ""
}
