//go:build (darwin && cgo) || windows

package main

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

const deltaLine = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"foo\"}\n\n"
const usageLine = "data: " + `{"type":"response.completed","response":{"id":"resp","status":"completed","usage":{"input_tokens":123,"output_tokens":80,"output_tokens_details":{"reasoning_tokens":20}}}}` + "\n\n"

func TestRouteTokenSamples(t *testing.T) {
	var s responseEvents
	s.feed([]byte(deltaLine[:12]))
	s.feed([]byte(deltaLine[12:] + usageLine))
	if !s.completed() {
		t.Fatal("流不完整")
	}
	one := s.tokens()
	if one == nil || one.Speed != "—" || one.Input != 123 || one.Output != 80 {
		t.Fatal(one)
	}
	s.last = s.first.Add(2 * time.Second)
	measured := s.tokens()
	if measured.Speed != "30.0" || measured.Timed != 60 {
		t.Fatal(measured)
	}
	root := t.TempDir()
	now := time.Now()
	var daily dailyRoutes
	for _, u := range []*tokenStats{one, measured, {Input: 1, Output: 40, Timed: 40, Duration: 3 * time.Second, Samples: 1}} {
		daily.record(root, now, routeEntry{Code: 200, Tokens: u})
	}
	daily.record(root, now, routeEntry{Code: 200, Tokens: one, interrupted: true})
	c := menuController{store: accountStore{root: root}}
	got := c.routeStatsLocked().Tokens
	if got.Input != 247 || got.Output != 200 || got.Speed != "20.0" || got.Samples != 3 {
		t.Fatal(got)
	}
	daily.load(root, now.AddDate(0, 0, 1))
	if daily.Tokens.Samples != 0 {
		t.Fatal("跨日未清空")
	}
}

func TestOrdinaryRouteTokens(t *testing.T) {
	g := testGateway(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, deltaLine)
		w.(http.Flusher).Flush()
		time.Sleep(25 * time.Millisecond)
		fmt.Fprint(w, deltaLine+usageLine)
	})
	var final routeEntry
	g.publish = func(r routeEntry) { final = r }
	res := callGateway(g, `{"model":"demo","input":"hello"}`, nil)
	if res.Body.String() != deltaLine+deltaLine+usageLine || final.Tokens == nil || final.Tokens.Input != 123 || final.Tokens.Output != 80 || final.Tokens.Timed != 60 {
		t.Fatal(final.Tokens, res.Body.String())
	}
}
