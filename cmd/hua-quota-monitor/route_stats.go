//go:build (darwin && cgo) || windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type routeStats struct {
	Tokens  tokenStats `json:"tokens"`
	Count   int        `json:"count"`
	Success string     `json:"success"`
	Average string     `json:"average"`
	Warning string     `json:"warning,omitempty"`
}

// 只持久化当日汇总值，原始请求及账号明细留在进程内。
type dailyRoutes struct {
	Tokens      tokenStats    `json:"tokens"`
	Date        string        `json:"date"`
	Count       int           `json:"count"`
	Success     int           `json:"success"`
	Total       time.Duration `json:"total_ns"`
	readFailed  bool
	writeFailed bool
}

func formatRouteDuration(elapsed time.Duration) string {
	if elapsed < time.Millisecond {
		return "<1ms"
	}
	return elapsed.Round(time.Millisecond).String()
}

func (d *dailyRoutes) load(root string, now time.Time) {
	day := now.Local().Format(time.DateOnly)
	if d.Date == day {
		return
	}
	*d = dailyRoutes{Date: day}
	if root == "" {
		return
	}
	raw, err := readRegular(filepath.Join(root, "route-daily.json"))
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var saved dailyRoutes
	if err != nil || json.Unmarshal(raw, &saved) != nil || saved.Date == "" || saved.Success < 0 || saved.Success > saved.Count || saved.Total < 0 {
		d.readFailed = true
		return
	}
	if saved.Date == day {
		*d = saved
	}
}

func (d *dailyRoutes) record(root string, now time.Time, entry routeEntry) {
	d.load(root, now)
	d.Count++
	d.Total += entry.elapsed
	if !entry.interrupted && entry.Code >= 200 && entry.Code < 300 {
		d.Success++
		if entry.Tokens != nil {
			d.Tokens.add(entry.Tokens)
		}
	}
	if root == "" || d.readFailed {
		return
	}
	data, err := json.Marshal(d)
	if err == nil {
		err = writePrivate(filepath.Join(root, "route-daily.json"), data)
	}
	d.writeFailed = err != nil
}

func (c *menuController) routeStatsLocked() routeStats {
	d := &c.gateway.daily
	d.load(c.store.root, time.Now())
	stats := routeStats{Tokens: d.Tokens, Count: d.Count, Success: "—", Average: "—"}
	stats.Tokens.Speed = stats.Tokens.rate()
	if d.Count > 0 {
		stats.Success = fmt.Sprintf("%.1f%%", float64(d.Success)*100/float64(d.Count))
		stats.Average = formatRouteDuration(d.Total / time.Duration(d.Count))
	}
	if d.readFailed {
		stats.Warning = "今日统计读取失败，仅显示本次运行数据"
	} else if d.writeFailed {
		stats.Warning = "今日统计保存失败，重启后可能丢失"
	}
	return stats
}
