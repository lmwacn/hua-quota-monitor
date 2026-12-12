//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"time"
)

func isDesktopServer(args [][]byte) bool {
	for len(args) >= 2 && (string(args[0]) == "-c" || string(args[0]) == "--config") {
		args = args[2:]
	}
	if len(args) == 0 || string(args[0]) != "app-server" {
		return false
	}
	if len(args) > 1 && !bytes.HasPrefix(args[1], []byte("-")) {
		return false
	}
	for _, arg := range args[1:] {
		if string(arg) == "--listen" || bytes.HasPrefix(arg, []byte("--listen=")) {
			return false
		}
	}
	return true
}

// 从文件末尾查最近的主回合事件，避免轮询时反复解析整段图片和历史对话。
func rolloutBusy(path string, started time.Time) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return false, err
	}
	const chunk = 64 << 10
	buf := make([]byte, chunk)
	var tail [][]byte
	for end := info.Size(); end > 0; {
		pos := max(int64(0), end-chunk)
		part := buf[:end-pos]
		if _, err := file.ReadAt(part, pos); err != nil {
			return false, err
		}
		end = pos
		for {
			idx := bytes.LastIndexByte(part, '\n')
			if idx < 0 && pos > 0 {
				tail = append(tail, bytes.Clone(part))
				break
			}
			line := part[idx+1:]
			if len(tail) > 0 {
				slices.Reverse(tail)
				line = bytes.Join(append([][]byte{line}, tail...), nil)
				tail = nil
			}
			if bytes.Contains(line, []byte("task_started")) || bytes.Contains(line, []byte("task_complete")) || bytes.Contains(line, []byte("turn_aborted")) {
				busy, found, err := turnState(line, started)
				if err != nil || found {
					return busy, err
				}
			}
			if idx < 0 {
				break
			}
			part = part[:idx]
		}
	}
	return false, nil
}
func turnState(line []byte, started time.Time) (bool, bool, error) {
	var event struct {
		Type      string    `json:"type"`
		Timestamp time.Time `json:"timestamp"`
		Payload   struct {
			Type string `json:"type"`
			Turn string `json:"turn_id"`
			Root string `json:"root_turn_id"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(line, &event); err != nil {
		return false, false, err
	}
	if event.Type != "event_msg" || (event.Payload.Root != "" && event.Payload.Root != event.Payload.Turn) {
		return false, false, nil
	}

	switch event.Payload.Type {
	case "task_started":
		return event.Timestamp.IsZero() || !event.Timestamp.Before(started.Add(-2*time.Second)), true, nil
	case "task_complete", "turn_aborted":
		return false, true, nil
	}
	return false, false, nil
}
