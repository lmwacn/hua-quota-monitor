//go:build (darwin && cgo) || windows

package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"time"
)

const sessionLimit = 4096
const sessionLifetime = 24 * time.Hour

// session 已在准备请求时散列。磁盘只记账号摘要、最近使用时间和是否需重放明文历史。
type gatewayRoute struct {
	Account string    `json:"account"`
	Seen    time.Time `json:"seen"`
	Replay  bool      `json:"replay,omitempty"`
}

func (g *modelGateway) accountHash(id string) string {
	h := hmac.New(sha256.New, []byte(g.key))
	h.Write([]byte(id))
	return hex.EncodeToString(h.Sum(nil))
}

func (g *modelGateway) loadSessions(path string) error {
	g.sessionFile = path
	data, err := readRegular(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var entries map[string]gatewayRoute
	if json.Unmarshal(data, &entries) != nil || entries == nil || len(entries) > sessionLimit {
		return errors.New("会话路由记录损坏，请检查 gateway-sessions.json")
	}
	now := time.Now()
	for key, entry := range entries {
		digest, err := hex.DecodeString(entry.Account)
		if err != nil || len(digest) != sha256.Size || len(key) != 36 || entry.Seen.IsZero() {
			return errors.New("会话路由记录格式无效，请检查 gateway-sessions.json")
		}
		if now.Sub(entry.Seen) >= sessionLifetime || entry.Seen.After(now) {
			delete(entries, key)
		}
	}
	g.sessions = entries
	return nil
}

func (g *modelGateway) previousRoute(session string) gatewayRoute {
	g.mu.Lock()
	defer g.mu.Unlock()
	route := g.sessions[session]
	if time.Since(route.Seen) >= sessionLifetime {
		return gatewayRoute{}
	}
	return route
}

func (g *modelGateway) rememberSession(session, id string, replay bool) error {
	g.persistMu.Lock()
	defer g.persistMu.Unlock()
	now := time.Now()
	g.mu.Lock()
	var oldest string
	for key, v := range g.sessions {
		if now.Sub(v.Seen) >= sessionLifetime {
			delete(g.sessions, key)
			continue
		}
		if oldest == "" || v.Seen.Before(g.sessions[oldest].Seen) {
			oldest = key
		}
	}
	if _, ok := g.sessions[session]; !ok && len(g.sessions) >= sessionLimit {
		delete(g.sessions, oldest)
	}
	g.sessions[session] = gatewayRoute{Account: g.accountHash(id), Seen: now, Replay: replay}
	if g.sessionFile == "" {
		g.mu.Unlock()
		return nil
	}
	snapshot := maps.Clone(g.sessions)
	g.mu.Unlock()
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	return writePrivate(g.sessionFile, data)
}
