//go:build (darwin && cgo) || windows

package main

import (
	"encoding/json"
	"fmt"
	"time"
)

type tokenStats struct {
	Input     int64         `json:"input"`
	Output    int64         `json:"output"`
	Reasoning int64         `json:"reasoning"`
	Samples   int           `json:"samples"`
	Timed     int64         `json:"timed"`
	Duration  time.Duration `json:"generation_ns"`
	Speed     string        `json:"speed,omitempty"`
}

func (t *tokenStats) rate() string {
	if t.Duration <= 0 || t.Timed <= 0 {
		return "—"
	}
	return fmt.Sprintf("%.1f", float64(t.Timed)/t.Duration.Seconds())
}

func (s *responseEvents) tokens() *tokenStats {
	var result struct {
		Usage struct {
			Input   *int64 `json:"input_tokens"`
			Output  *int64 `json:"output_tokens"`
			Details struct {
				Reasoning int64 `json:"reasoning_tokens"`
			} `json:"output_tokens_details"`
		}
	}
	if json.Unmarshal(s.response, &result) != nil {
		return nil
	}
	u := result.Usage
	if u.Input == nil || u.Output == nil || *u.Input < 0 || *u.Output < 0 || u.Details.Reasoning < 0 || u.Details.Reasoning > *u.Output {
		return nil
	}
	t := &tokenStats{Samples: 1, Input: *u.Input, Output: *u.Output, Reasoning: u.Details.Reasoning}
	// 首块前的等待和尾部事件不计入生成时长。合并到一次读取的输出无法测速。
	if elapsed := s.last.Sub(s.first); elapsed > 0 && t.Output > t.Reasoning {
		t.Duration = elapsed
		t.Timed = t.Output - t.Reasoning
	}
	t.Speed = t.rate()
	return t
}

func (t *tokenStats) add(v *tokenStats) {
	t.Input += v.Input
	t.Output += v.Output
	t.Reasoning += v.Reasoning
	t.Samples += v.Samples
	t.Timed += v.Timed
	t.Duration += v.Duration
}
