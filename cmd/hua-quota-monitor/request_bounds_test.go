//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDynamicLimits(t *testing.T) {
	for _, tc := range []struct{ gb, native, room int64 }{{0, 512, 64}, {8, 512, 256}, {16, 1024, 512}, {24, 1536, 768}, {64, 2048, 2048}} {
		got := newRequestBounds(tc.gb << 30)
		if got.native != tc.native*mib || got.capacity != tc.room*mib {
			t.Fatal(tc, got)
		}
	}
	t.Logf("本机接管上限 %d MiB，并发预算 %d MiB", gatewayBounds.native/mib, gatewayBounds.capacity/mib)
}

func TestRequestBudget(t *testing.T) {
	b := newRequestBounds(0)
	a := requestLease{bounds: b}
	if err := a.reserve(context.Background(), 80*mib); err != nil {
		t.Fatal(err)
	}
	a.finishAdmission()
	if a.held != b.capacity {
		t.Fatal(a.held)
	}
	small := requestLease{bounds: b}
	if err := small.reserve(context.Background(), mib-1); err != nil || small.held != 0 {
		t.Fatal(err)
	}
	waiting := requestLease{bounds: b}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	if err := waiting.reserve(ctx, mib); err != context.DeadlineExceeded {
		t.Fatal(err)
	}
	waiting.finishAdmission()
	a.release()
	if !b.room.TryAcquire(b.capacity) || !b.admission.TryAcquire(1) {
		t.Fatal("预算泄漏")
	}
}

func TestDecodedLimit(t *testing.T) {
	for _, n := range []int{mib, mib + 1} {
		var buf bytes.Buffer
		z := gzip.NewWriter(&buf)
		if _, err := z.Write(bytes.Repeat([]byte{'x'}, n)); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "/", &buf)
		r.Header.Set("Content-Encoding", "gzip")
		lease := requestLease{bounds: newRequestBounds(0)}
		var trace routeEntry
		raw, status, reason := lease.read(httptest.NewRecorder(), r, mib, &trace)
		lease.release()
		if n == mib && (len(raw) != n || status != 0 || !strings.Contains(trace.RequestSize, "解压后")) || n > mib && (status != 413 || !strings.Contains(reason, "解压后")) {
			t.Fatal(n, status, reason, trace)
		}
	}
}

func TestZstdWindowLimit(t *testing.T) {
	// zstd 帧头声明 128 MiB 窗口，不用分配实际载荷。
	r := httptest.NewRequest("POST", "/", bytes.NewReader([]byte{0x28, 0xb5, 0x2f, 0xfd, 0, 17 << 3, 1, 0, 0}))
	r.Header.Set("Content-Encoding", "zstd")
	lease := requestLease{bounds: newRequestBounds(0)}
	defer lease.release()
	_, code, reason := lease.read(httptest.NewRecorder(), r, standardBody, &routeEntry{})
	if code != 413 || !strings.Contains(reason, "窗口") {
		t.Fatal(code, reason)
	}
}
