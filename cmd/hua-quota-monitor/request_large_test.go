//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/klauspost/compress/zstd"
)

func TestGatewayLargeRequestRedaction(t *testing.T) {
	const padding = 16 << 20
	// 将敏感词放在旧上限之后，同时检查完整转发和脱敏。
	var request strings.Builder
	request.Grow(padding + 100)
	request.WriteString(`{"model":"gpt-5.4","input":"`)
	chunk := strings.Repeat("x", 64<<10)
	for i := 0; i < padding; i += len(chunk) {
		request.WriteString(chunk)
	}
	request.WriteString(`内部项目"}`)
	payload := request.String()
	for _, mode := range []string{"plain", "native-zstd"} {
		t.Run(mode, func(t *testing.T) {
			g := newNativeGateway(t, func(w http.ResponseWriter, r *http.Request) {
				if _, err := io.CopyN(io.Discard, r.Body, padding); err != nil {
					t.Errorf("转发请求不完整：%v", err)
				}
				tail, err := io.ReadAll(io.LimitReader(r.Body, 1024))
				if err != nil || !bytes.Contains(tail, []byte("[REDACTED]")) || bytes.Contains(tail, []byte("内部项目")) {
					t.Error("旧上限之后的敏感词未正确处理")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
			})
			var route routeEntry
			g.publish = func(row routeEntry) { route = row }
			if mode == "native-zstd" {
				var compressed bytes.Buffer
				encoder, err := zstd.NewWriter(&compressed, zstd.WithEncoderConcurrency(1))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := io.WriteString(encoder, payload); err != nil {
					t.Fatal(err)
				}
				if err := encoder.Close(); err != nil {
					t.Fatal(err)
				}
				res := nativeCall(g, http.MethodPost, "/responses", &compressed, func(r *http.Request) {
					r.Header.Set("Content-Encoding", "zstd")
				})
				if res.Code != http.StatusOK {
					t.Fatalf("压缩请求返回 %d", res.Code)
				}
			} else if res := callGateway(g, payload, nil); res.Code != http.StatusOK {
				t.Fatalf("普通请求返回 %d", res.Code)
			}
			if route.Code != http.StatusOK || len(route.Accounts) == 0 || route.Privacy != "已替换" || route.RequestSize == "" || route.Failure != "" {
				t.Fatalf("大请求路由记录不符：%+v", route)
			}
		})
	}
}

func TestGatewayBodyFailureClassification(t *testing.T) {
	g := newNativeGateway(t, func(http.ResponseWriter, *http.Request) { t.Error("读取失败的请求到达上游") })
	for _, tc := range []struct {
		name, encoding string
		body           io.Reader
		length         int64
		want           int
	}{
		{"truncated", "", io.MultiReader(strings.NewReader("{"), iotest.ErrReader(io.ErrUnexpectedEOF)), 8, 400},
		{"timeout", "", iotest.ErrReader(os.ErrDeadlineExceeded), -1, 408},
		{"unsupported", "unknown", strings.NewReader("{}"), 2, 415},
		{"damaged-zstd", "zstd", strings.NewReader("broken"), 6, 400},
		{"declared-over-limit", "", iotest.ErrReader(io.ErrUnexpectedEOF), 3 << 30, 413},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var route routeEntry
			g.publish = func(row routeEntry) { route = row }
			res := nativeCall(g, http.MethodPost, "/responses", tc.body, func(r *http.Request) {
				r.ContentLength = tc.length
				if tc.encoding != "" {
					r.Header.Set("Content-Encoding", tc.encoding)
				}
			})
			if res.Code != tc.want || route.Code != tc.want || route.Failure == "" || len(route.Accounts) != 0 {
				t.Fatalf("预期状态 %d，实际返回 %d，路由记录 %+v", tc.want, res.Code, route)
			}
			if tc.want == 413 && route.RequestSize == "" {
				t.Fatal("超限详情缺少请求大小")
			}
		})
	}
}
