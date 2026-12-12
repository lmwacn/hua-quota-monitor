//go:build (darwin && cgo) || windows

package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lmwacn/codex-tide/internal/guard"
)

type privacySpan struct{ start, end int }
type privacyDetector func(string) ([]privacySpan, error)

func modelScan(ctx context.Context, root, model string) (func(string) (string, error), func(), error) {
	folder := filepath.Join(root, "privacy", model)
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	var detect privacyDetector
	var stop func()
	var err error
	switch model {
	case "astrlink":
		detect, err = guardDetector(folder)
	case "privacy-filter":
		detect, stop, err = pfDetector(ctx, folder)
	default:
		err = errors.New("未知隐私模型")
	}
	if err != nil {
		cancel()
		return nil, nil, err
	}
	return func(text string) (string, error) { return redactModel(ctx, text, detect) }, func() {
		cancel()
		if stop != nil {
			stop()
		}
	}, nil
}

// 重叠区避免敏感信息被切断。限制每次推理的大小，并允许长请求在窗口之间取消。
func redactModel(ctx context.Context, text string, detect privacyDetector) (string, error) {
	var spans []privacySpan
	for offset := 0; offset < len(text); {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		end, next := offset, offset
		for i := 0; i < 512 && end < len(text); i++ {
			_, n := utf8.DecodeRuneInString(text[end:])
			end += n
			if i == 463 {
				next = end
			}
		}
		hits, err := detect(text[offset:end])
		if err != nil {
			return "", err
		}
		for _, hit := range hits {
			a, b := offset+hit.start, offset+hit.end
			if a < offset || b <= a || b > end || !utf8.RuneStart(text[a]) || (b < len(text) && !utf8.RuneStart(text[b])) {
				return "", errors.New("模型返回无效位置")
			}
			spans = append(spans, privacySpan{a, b})
		}
		if end == len(text) {
			break
		}
		offset = next
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	var out strings.Builder
	cursor := 0
	for _, hit := range spans {
		if hit.start >= cursor {
			out.WriteString(text[cursor:hit.start])
			out.WriteString("[REDACTED]")
		}
		cursor = max(cursor, hit.end)
	}
	if cursor == 0 {
		return text, nil
	}
	out.WriteString(text[cursor:])
	return out.String(), nil
}

func guardDetector(folder string) (privacyDetector, error) {
	for name, hash := range guardFiles {
		if !validAsset(filepath.Join(folder, name), hash) {
			return nil, errors.New("AstrLink 模型文件校验失败")
		}
	}
	m, err := guard.Load(folder)
	if err != nil {
		return nil, err
	}
	return func(text string) (hits []privacySpan, err error) {
		// CPU 内核会把并行计算异常重新抛给调用者。停止转发，避免影响其他会话。
		defer func() {
			if recover() != nil {
				hits = nil
				err = errors.New("AstrLink 推理异常")
			}
		}()
		for _, s := range m.Find(text) {
			if s.Score >= guard.MinScore {
				hits = append(hits, privacySpan{s.Start, s.End})
			}
		}
		return hits, nil
	}, nil
}

func pfDetector(ctx context.Context, folder string) (privacyDetector, func(), error) {
	engine := privacyEngine()
	path := filepath.Join(folder, engine.file)
	if !validAsset(path, engine.fileSHA) {
		return nil, nil, errors.New("Privacy Filter 推理程序校验失败")
	}
	// Windows 程序使用系统代码页读取参数，模型文件名保持 ASCII，中文用户目录交给系统解析。
	cmd := exec.CommandContext(ctx, path, pfFile)
	cmd.Dir = folder
	cmd.Env = append(os.Environ(), "GGML_METAL_NO_RESIDENCY=1")
	configureCodexProcess(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	stop := func() { in.Close(); cmd.Wait() }
	reader := bufio.NewReader(out)
	line, err := reader.ReadSlice('\n')
	var hello struct{ Device string }
	if err != nil || json.Unmarshal(line, &hello) != nil || hello.Device == "" {
		stop()
		return nil, nil, errors.New("模型加载失败")
	}
	return func(text string) ([]privacySpan, error) {
		if err := binary.Write(in, binary.LittleEndian, [2]uint32{1, uint32(len(text))}); err != nil {
			return nil, err
		}
		if _, err := io.WriteString(in, text); err != nil {
			return nil, err
		}
		return readPFSpans(reader, len(text))
	}, stop, nil
}

func readPFSpans(reader io.Reader, size int) ([]privacySpan, error) {
	var status, count uint32
	if err := binary.Read(reader, binary.LittleEndian, &status); err != nil {
		return nil, err
	}
	if status != 0 {
		return nil, errors.New("Privacy Filter 推理失败")
	}
	if err := binary.Read(reader, binary.LittleEndian, &count); err != nil {
		return nil, err
	}
	if count > uint32(size) {
		return nil, errors.New("无效的模型结果数量")
	}
	var spans []privacySpan
	for range count {
		var row struct {
			Start, End uint32
			Score      float32
			LabelBytes uint8
		}
		if err := binary.Read(reader, binary.LittleEndian, &row); err != nil {
			return nil, err
		}
		if _, err := io.CopyN(io.Discard, reader, int64(row.LabelBytes)); err != nil {
			return nil, err
		}
		if row.Start >= row.End || row.End > uint32(size) || math.IsNaN(float64(row.Score)) || row.Score < 0 || row.Score > 1 {
			return nil, errors.New("无效的模型结果")
		}
		if row.Score >= 0.5 {
			spans = append(spans, privacySpan{int(row.Start), int(row.End)})
		}
	}
	return spans, nil
}
