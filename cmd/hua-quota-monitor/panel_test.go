//go:build (darwin && cgo) || windows

package main

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestStatusPrefersFiveHours(t *testing.T) {
	week, five := 10.0, 65.0
	result := quotaResult{Windows: []quotaWindow{
		{Key: "main:604800", Seconds: 604800, Used: &week},
		{Key: "main:18000", Seconds: 18000, Used: &five},
	}}
	if got := statusText(result, false); got != "35%" {
		t.Fatal(got)
	}
	row := panelAccountFor(profile{Name: "p"}, result, "p")
	if row.FiveHour == nil || row.Weekly == nil || row.FiveHour.Remaining != "35%" || row.Weekly.Remaining != "90%" || row.Summary != row.Weekly {
		t.Fatalf("双列额度重复或错位: %+v", row)
	}
	five = 100
	if got := statusText(result, false); got != "0%" {
		t.Fatal(got)
	}
	result.Windows[1].Used = nil
	if got := statusText(result, false); got != "90%" {
		t.Fatal(got)
	}
}

func TestPanelSeparatesQuotaWindowsAndMarksMissingData(t *testing.T) {
	at := time.Date(2027, time.January, 7, 18, 49, 0, 0, time.Local)
	usage := object{
		"plan_type": "plus",
		"rate_limit": object{
			"primary_window":   object{"limit_window_seconds": float64(604800), "used_percent": float64(89)},
			"secondary_window": object{"limit_window_seconds": float64(18000), "reset_at": float64(at.Unix())},
		},
		"additional_rate_limits": []any{object{
			"limit_name": "审查",
			"rate_limit": object{"primary_window": object{"limit_window_seconds": float64(604800), "used_percent": float64(4)}},
		}},
	}
	result := quotaResult{Usage: usage, Windows: quotaWindows(usage), Observed: at, Cached: true}
	row := panelAccountFor(profile{Name: "main", Label: "工作", Active: true}, result, "main")
	if !row.Active || !row.Selected || !row.Cached || row.Plan != "PLUS" {
		t.Fatalf("账号标记不符：%+v", row)
	}
	if row.FiveHour == nil || row.FiveHour.Remaining != "暂无" || row.FiveHour.Reset != "01-07 18:49" {
		t.Fatalf("五小时额度的空值和重置时间有误：%+v", row.FiveHour)
	}
	if row.Weekly == nil || row.Weekly.Remaining != "11%" || row.Weekly.Level != "caution" ||
		row.Weekly.Fraction == nil || *row.Weekly.Fraction != 0.11 {
		t.Fatalf("周额度有误：%+v", row.Weekly)
	}
	if len(row.Other) != 1 || row.Other[0].Label != "审查 · 周额度" || row.Other[0].Remaining != "96%" {
		t.Fatalf("附加窗口混入了主周额度：%+v", row.Other)
	}
	if !slices.ContainsFunc(row.Detail, func(entry menuEntry) bool { return entry.Title == "缓存：18:49:00" }) {
		t.Fatalf("详情缺少缓存时间：%v", row.Detail)
	}
}

func TestPanelLabelsLoginSeparatelyFromTopBarAccount(t *testing.T) {
	usage := object{"rate_limit": object{"primary_window": object{
		"limit_window_seconds": float64(30 * 86400), "used_percent": float64(21),
	}}}
	controller := menuController{
		profiles: []profile{
			{Name: "first", Label: "同名", Active: true},
			{Name: "second", Label: "同名", Selected: true},
		},
		results: map[string]quotaResult{
			"second": {Usage: usage, Windows: quotaWindows(usage)},
		},
	}
	panel := controller.panelModelLocked("second", nil, nil)
	if panel.Active != "同名" || len(panel.Accounts) != 2 || !panel.Accounts[1].Active ||
		panel.Accounts[1].Selected || !panel.Accounts[0].Selected {
		t.Fatalf("同名账号使登录身份与展示设置混淆：%+v", panel)
	}
	monthly := panel.Accounts[0]
	if statusText(controller.results["second"], false) != "79%" || monthly.FiveHour != nil || monthly.Weekly != nil || len(monthly.Other) != 1 ||
		monthly.Other[0].Label != "月额度" || monthly.Other[0].Remaining != "79%" {
		t.Fatalf("只有月额度时错误展示了周或五小时额度：%+v", monthly)
	}
}

func TestPanelAccountWarningsAndCards(t *testing.T) {
	result := quotaResult{Err: errors.Join(errors.New("重置卡查询失败"), errLoginExpired), Reset: object{"credits": []any{object{}}}}
	row := panelAccountFor(profile{}, result, "")
	if !row.AuthRequired || row.CardHint != "重置卡 1 张" {
		t.Fatal(row)
	}
	result.Err = errors.New("网络异常")
	result.Usage = object{"rate_limit_reset_credits": object{"available_count": float64(0)}}
	row = panelAccountFor(profile{}, result, "")
	if row.AuthRequired || row.CardHint != "" {
		t.Fatal(row)
	}
}

func TestRemainingQuotaColorThresholds(t *testing.T) {
	for _, tc := range []struct {
		remaining float64
		level     string
	}{
		{0, "low"}, {10, "low"}, {11, "caution"}, {25, "caution"}, {26, ""}, {100, ""},
	} {
		used := 100 - tc.remaining
		window := panelWindowFor(quotaWindow{Used: &used}, time.Now())
		if window.Level != tc.level || window.Fraction == nil || *window.Fraction != tc.remaining/100 {
			t.Errorf("剩余 %.0f%% 的状态有误：%+v", tc.remaining, window)
		}
	}
}

func TestNextResetCardExpiry(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	reset := object{"credits": []any{
		object{"expires_at": "2026-12-11T02:30:00+08:00"},
		object{"expires_at": "invalid"},
		object{"expires_at": "2026-12-10T12:00:00Z"},
		object{"expires_at": "2026-12-11T03:00:00+10:00"},
		object{"expires_at": "2026-12-09T00:00:00Z"},
	}}
	want := now.Add(5 * time.Hour)
	if got := nextResetCardExpiry(reset, now); !got.Equal(want) {
		t.Fatalf("最近到期时间为 %v，期望 %v", got, want)
	}
	at := time.Now().Add(77*time.Hour + 30*time.Minute)
	result := quotaResult{Reset: object{"credits": []any{object{"expires_at": at.Format(time.RFC3339)}}}}
	row := panelAccountFor(profile{}, result, "")
	if row.CardHint != "重置卡 1 张 · 还有 3 天 5 小时到期" || row.CardTooltip != "最近一张到期时间："+at.Local().Format("2006-01-02 15:04") {
		t.Fatal(row.CardHint, row.CardTooltip)
	}
}

func TestCountdownBoundaries(t *testing.T) {
	for remaining, want := range map[time.Duration]string{
		24 * time.Hour:             "还有 1 天 0 小时",
		24*time.Hour - time.Second: "还有 23 小时 59 分钟",
		time.Hour:                  "还有 1 小时 0 分钟",
		time.Hour - time.Second:    "还有 59 分钟",
		time.Minute:                "还有 1 分钟",
		time.Second:                "不足 1 分钟",
	} {
		if got := countdown(remaining); got != want {
			t.Errorf("%v: %q, want %q", remaining, got, want)
		}
	}
}

func TestSwitchActionAfterReauthorization(t *testing.T) {
	for _, active := range []bool{false, true} {
		item := profile{Name: "work", Active: active}
		for _, err := range []error{errLoginExpired, nil} {
			row := panelAccountFor(item, quotaResult{Err: err}, "")
			actions := map[string]int{}
			for _, entry := range row.Actions {
				actions[entry.Action]++
			}
			if actions["reauthorize:work"] != 1 || (actions["activate:work"] == 1) != (!active && err == nil) {
				t.Fatalf("active=%v err=%v actions=%v", active, err, actions)
			}
		}
	}
}

func TestAuthorizationRecovery(t *testing.T) {
	expired := errors.Join(errLoginExpired, errLoginExpired)
	c := menuController{loginTarget: "first", loginURL: "https://example.test/", profiles: []profile{{Name: "first"}, {Name: "second"}}, results: map[string]quotaResult{"first": {Err: expired}}}
	rows := c.panelModelLocked("", nil, nil).Accounts
	if !rows[0].ResumeAuth || rows[1].ResumeAuth {
		t.Fatal("继续授权入口未绑定到发起授权的账号")
	}
	last := rows[0].Detail[len(rows[0].Detail)-1]
	if last.Title != "需要重新授权" || last.Tooltip != expired.Error() {
		t.Fatal(last)
	}
	c.loginURL = ""
	if c.panelModelLocked("", nil, nil).Accounts[0].ResumeAuth {
		t.Fatal("没有授权链接时不应显示继续入口")
	}
}

func TestQuotaWindowResetCountdown(t *testing.T) {
	now := time.Date(2026, time.December, 11, 20, 0, 0, 0, time.Local)
	for remaining, want := range map[time.Duration]string{
		49 * time.Hour:               "还有 2 天 1 小时重置",
		4*time.Hour + 22*time.Minute: "还有 4 小时 22 分钟重置",
		30 * time.Second:             "不足 1 分钟重置",
		-time.Second:                 "已到重置时间",
	} {
		reset := now.Add(remaining)
		timestamp := float64(reset.Unix())
		got := panelWindowFor(quotaWindow{Reset: &timestamp}, now)
		if got.ResetCountdown != want || got.Reset != reset.Format("01-02 15:04") {
			t.Errorf("%v: %+v", remaining, got)
		}
	}
	if got := panelWindowFor(quotaWindow{}, now); got.ResetCountdown != "" || got.Reset != "" {
		t.Errorf("无重置时间时不应显示倒计时：%+v", got)
	}
}
