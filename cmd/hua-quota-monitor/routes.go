//go:build (darwin && cgo) || windows

package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

const routeLimit = 100

var routeSequence atomic.Uint64

type routeEntry struct {
	RequestSize  string      `json:"request_size,omitempty"`
	Failure      string      `json:"failure,omitempty"`
	Tokens       *tokenStats `json:"tokens,omitempty"`
	Strategy     string      `json:"strategy"`
	Privacy      string      `json:"privacy"`
	Code         int         `json:"code"`
	Duration     string      `json:"duration"`
	elapsed      time.Duration
	interrupted  bool
	localHistory bool

	compactStatus int // 模型摘要的结果，独立于本地摘录返回的 HTTP 状态。

	ID       uint64   `json:"id"`
	Time     string   `json:"time"`
	Model    string   `json:"model"`
	Accounts []string `json:"accounts,omitempty"`
	Status   string   `json:"status"`
}

func routeMenu(rows []routeEntry) menuEntry {
	entries := []menuEntry{action("查看全部路由…", "show-routes"), divider()}
	if len(rows) == 0 {
		entries = append(entries, line("暂无网关请求"))
	}
	for _, row := range rows[:min(5, len(rows))] {
		path := strings.Join(row.Accounts, " → ")
		if path == "" {
			path = "尚未转发"
		}
		entry := line(fmt.Sprintf("#%d  %s  ·  %s", row.ID, row.Time, path))
		entry.Tooltip = strings.TrimSpace(row.Model + "  " + row.Status)
		entries = append(entries, entry)
	}
	return menuEntry{Title: "路由", Symbol: "arrow.triangle.branch", Children: entries}
}

func (c *menuController) publishRoute(entry routeEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if entry.Duration != "" {
		c.gateway.daily.record(c.store.root, time.Now(), entry)
	}
	rows := c.gateway.routes
	i, exists := slices.BinarySearchFunc(rows, entry.ID, func(row routeEntry, id uint64) int {
		if row.ID > id {
			return -1
		}
		if row.ID < id {
			return 1
		}
		return 0
	})
	if i >= routeLimit {
		if entry.Duration != "" {
			c.renderLocked()
		}
		return
	}
	entry.Accounts = slices.Clone(entry.Accounts)
	if exists {
		rows[i] = entry
	} else {
		rows = slices.Insert(rows, i, entry)
		if len(rows) > routeLimit {
			rows = rows[:routeLimit]
		}
	}
	c.gateway.routes = rows
	c.renderLocked()
}

type routeWriter struct {
	http.ResponseWriter
	status  int
	failure string
}

func (w *routeWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *routeWriter) WriteHeader(code int)        { w.status = code; w.ResponseWriter.WriteHeader(code) }

func (g *modelGateway) notifyRoute(entry routeEntry) {
	if g.publish != nil {
		g.publish(entry)
	}
}

func routeModel(name string) string {
	if len(name) > 96 || strings.IndexFunc(name, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./:", r))
	}) >= 0 {
		return ""
	}
	return name
}
