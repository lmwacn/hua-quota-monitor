//go:build (darwin && cgo) || windows

package main

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

type panelWindow struct {
	Label          string   `json:"label"`
	Remaining      string   `json:"remaining"`
	Reset          string   `json:"reset,omitempty"`
	ResetCountdown string   `json:"reset_countdown,omitempty"`
	Level          string   `json:"level,omitempty"`
	Fraction       *float64 `json:"fraction,omitempty"`
}

type panelAccount struct {
	Weight       int           `json:"weight,omitempty"`
	RouteEnabled *bool         `json:"route_enabled,omitempty"`
	Name         string        `json:"name"`
	Label        string        `json:"label"`
	Plan         string        `json:"plan,omitempty"`
	Active       bool          `json:"active,omitempty"`
	Selected     bool          `json:"selected,omitempty"`
	Cached       bool          `json:"cached,omitempty"`
	Unavailable  bool          `json:"unavailable,omitempty"`
	Summary      *panelWindow  `json:"summary,omitempty"`
	FiveHour     *panelWindow  `json:"five_hour,omitempty"`
	Weekly       *panelWindow  `json:"weekly,omitempty"`
	Other        []panelWindow `json:"other,omitempty"`
	ResumeAuth   bool          `json:"resume_auth,omitempty"`
	AuthRequired bool          `json:"auth_required,omitempty"`
	CardTooltip  string        `json:"card_tooltip,omitempty"`
	CardHint     string        `json:"card_hint,omitempty"`
	Detail       []menuEntry   `json:"detail,omitempty"`
	Actions      []menuEntry   `json:"actions"`
}

type panelModel struct {
	Takeover      connectionState `json:"takeover"`
	GatewayError  string          `json:"gateway_error,omitempty"`
	Address       string          `json:"address"`
	Available     int             `json:"available"`
	Participating int             `json:"participating"`
	RoundRobin    bool            `json:"round_robin"`
	Stats         routeStats      `json:"stats"`
	Preferences   preferences     `json:"preferences"`
	Notice        string          `json:"notice,omitempty"`
	Installing    bool            `json:"installing"`

	CompressionMode  string         `json:"compression_mode"`
	CompressionModel string         `json:"compression_model"`
	GatewayRunning   bool           `json:"gateway_running"`
	Weighted         bool           `json:"weighted"`
	Routes           []routeEntry   `json:"routes,omitempty"`
	SwitchMessage    string         `json:"switch_message"`
	AccountBusy      bool           `json:"account_busy,omitempty"`
	Active           string         `json:"active,omitempty"`
	Updating         bool           `json:"updating,omitempty"`
	Updated          string         `json:"updated,omitempty"`
	HasError         bool           `json:"has_error,omitempty"`
	Accounts         []panelAccount `json:"accounts"`
	Additions        []menuEntry    `json:"additions"`
	Settings         []menuEntry    `json:"settings"`
}

func panelWindowFor(window quotaWindow, now time.Time) panelWindow {
	cell := panelWindow{Label: window.Label, Remaining: "暂无"}
	if window.Used != nil {
		remaining := 100 - int(math.Round(math.Max(0, math.Min(100, *window.Used))))
		cell.Remaining = fmt.Sprintf("%d%%", remaining)
		fraction := float64(remaining) / 100
		cell.Fraction = &fraction
		switch {
		case remaining <= 10:
			cell.Level = "low"
		case remaining <= 25:
			cell.Level = "caution"
		}
	}
	if window.Reset != nil && *window.Reset > 0 {
		reset := time.Unix(int64(*window.Reset), 0).Local()
		cell.Reset = reset.Format("01-02 15:04")
		if reset.After(now) {
			cell.ResetCountdown = countdown(reset.Sub(now)) + "重置"
		} else {
			cell.ResetCountdown = "已到重置时间"
		}
	}
	return cell
}

func statusWindow(windows []quotaWindow, now time.Time) *panelWindow {
	if len(windows) == 0 {
		return nil
	}
	for _, seconds := range []int{18000, 604800} {
		for _, window := range windows {
			if window.Seconds == seconds && window.Used != nil && strings.HasPrefix(window.Key, "main:") {
				summary := panelWindowFor(window, now)
				return &summary
			}
		}
	}
	summary := panelWindowFor(windows[0], now)
	return &summary
}

func panelAccountFor(item profile, result quotaResult, selected string) panelAccount {
	now := time.Now()
	needsAuth := errors.Is(result.Err, errLoginExpired)
	account := panelAccount{
		Name: item.Name, Label: item.Label, Plan: strings.ToUpper(textAt(result.Usage, "plan_type")),
		Active: item.Active, Selected: item.Name == selected, Cached: result.Cached,
		Unavailable:  result.Usage == nil && result.Err != nil,
		AuthRequired: needsAuth,
		Actions:      accountActions(item, selected, needsAuth),
	}
	for _, window := range result.Windows {
		cell := panelWindowFor(window, now)
		primary := strings.HasPrefix(window.Key, "main:")
		switch {
		case primary && window.Seconds == 18000 && account.FiveHour == nil:
			account.FiveHour = &cell
		case primary && window.Seconds == 604800 && account.Weekly == nil:
			account.Weekly = &cell
		default:
			account.Other = append(account.Other, cell)
		}
	}
	account.Summary = account.Weekly
	if account.Summary == nil {
		account.Summary = account.FiveHour
	}
	if account.Summary == nil && len(account.Other) > 0 {
		account.Summary = &account.Other[0]
	}
	account.Detail = accountSupplement(result)
	count := numeric(mapAt(result.Usage, "rate_limit_reset_credits")["available_count"])
	if count != nil && *count > 0 {
		account.CardHint = fmt.Sprintf("重置卡 %.0f 张", *count)
	} else if count == nil && len(listAt(result.Reset, "credits")) > 0 {
		account.CardHint = fmt.Sprintf("重置卡 %d 张", len(listAt(result.Reset, "credits")))
	}
	if account.CardHint != "" {
		if expiry := nextResetCardExpiry(result.Reset, now); !expiry.IsZero() {
			account.CardHint += " · " + countdown(expiry.Sub(now)) + "到期"
			account.CardTooltip = "最近一张到期时间：" + expiry.Local().Format("2006-01-02 15:04")
		}
	}
	return account
}

func countdown(remaining time.Duration) string {
	hours := int(remaining / time.Hour)
	minutes := int(remaining/time.Minute) % 60
	switch {
	case hours >= 24:
		return fmt.Sprintf("还有 %d 天 %d 小时", hours/24, hours%24)
	case hours > 0:
		return fmt.Sprintf("还有 %d 小时 %d 分钟", hours, minutes)
	case minutes > 0:
		return fmt.Sprintf("还有 %d 分钟", minutes)
	default:
		return "不足 1 分钟"
	}
}

func nextResetCardExpiry(reset object, now time.Time) time.Time {
	var next time.Time
	for _, value := range listAt(reset, "credits") {
		credit, _ := value.(object)
		at, err := time.Parse(time.RFC3339Nano, textAt(credit, "expires_at"))
		if err == nil && at.After(now) && (next.IsZero() || at.Before(next)) {
			next = at
		}
	}
	return next
}

func (c *menuController) panelModelLocked(selected string, additions, settings []menuEntry) panelModel {
	panel := panelModel{
		Takeover: c.takeover, Stats: c.routeStatsLocked(), Preferences: c.preferences, Notice: c.notice, Installing: c.gateway.installing,
		Address: "http://" + gatewayAddress + "/v1", RoundRobin: c.gateway.settings.RoundRobin,
		Weighted:         c.gateway.settings.Weighted,
		CompressionMode:  c.gateway.settings.compressionMode(),
		CompressionModel: c.gateway.settings.CompressionModel,
		GatewayRunning:   c.gateway.server != nil,
		Routes:           c.gateway.routes, SwitchMessage: c.switchMessage(),
		AccountBusy: c.mutating || c.loginCancel != nil, Updating: c.refreshing || c.mutating, HasError: c.refreshError != nil,
		Additions: additions, Settings: settings, Accounts: make([]panelAccount, 0, len(c.profiles)),
	}
	if c.gateway.problem != nil {
		panel.GatewayError = c.gateway.problem.Error()
	} else if c.portQueue != nil && c.portQueue.warning.Load() {
		panel.GatewayError = "部分会话尚未转换，请保持 Tide 接管，关闭相关会话后将自动重试"
	}
	if c.gateway.server != nil {
		if gateway, ok := c.gateway.server.Handler.(*modelGateway); ok {
			panel.Available = gateway.availableCount(c.gatewayAccountsLocked())
			if panel.CompressionMode != "native" && gateway.historyWarning.Load() && panel.GatewayError == "" {
				panel.GatewayError = "本地历史索引更新失败，恢复时将重新查找"
			}
		}
	}
	var newest time.Time
	for _, item := range c.profiles {
		result := c.results[item.Name]
		if item.Active {
			panel.Active = item.Label
		}
		if result.Usage != nil && result.Observed.After(newest) {
			newest = result.Observed
		}
		panel.HasError = panel.HasError || result.Err != nil
		account := panelAccountFor(item, result, selected)
		if item.ID != "" {
			enabled := slices.Contains(c.gateway.settings.Accounts, item.ID)
			account.RouteEnabled = &enabled
			if enabled {
				panel.Participating++
				account.Weight = c.gateway.settings.weight(item.ID)
			}
		}
		account.ResumeAuth = c.loginTarget != "" && c.loginTarget == item.Name && c.loginURL != ""
		panel.Accounts = append(panel.Accounts, account)
	}
	if !newest.IsZero() {
		panel.Updated = newest.Local().Format("15:04")
	}
	rank := map[string]int{}
	for i, name := range c.gateway.settings.DisplayOrder {
		rank[name] = i + 1
	}
	sort.SliceStable(panel.Accounts, func(i, j int) bool {
		if panel.Accounts[i].Selected != panel.Accounts[j].Selected {
			return panel.Accounts[i].Selected
		}
		a, b := rank[panel.Accounts[i].Name], rank[panel.Accounts[j].Name]
		if a != b {
			return a != 0 && (b == 0 || a < b)
		}
		return panel.Accounts[i].Active && !panel.Accounts[j].Active
	})
	return panel
}
