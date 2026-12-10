//go:build darwin && cgo

package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

type panelWindow struct {
	Label     string   `json:"label"`
	Remaining string   `json:"remaining"`
	Reset     string   `json:"reset,omitempty"`
	Level     string   `json:"level,omitempty"`
	Fraction  *float64 `json:"fraction,omitempty"`
}

type panelAccount struct {
	Name        string        `json:"name"`
	Label       string        `json:"label"`
	Plan        string        `json:"plan,omitempty"`
	Active      bool          `json:"active,omitempty"`
	Selected    bool          `json:"selected,omitempty"`
	Cached      bool          `json:"cached,omitempty"`
	Unavailable bool          `json:"unavailable,omitempty"`
	FiveHour    *panelWindow  `json:"five_hour,omitempty"`
	Weekly      *panelWindow  `json:"weekly,omitempty"`
	Other       []panelWindow `json:"other,omitempty"`
	Detail      []string      `json:"detail,omitempty"`
	Actions     []menuEntry   `json:"actions"`
}

type panelModel struct {
	Active     string         `json:"active,omitempty"`
	Updating   bool           `json:"updating,omitempty"`
	Updated    string         `json:"updated,omitempty"`
	HasError   bool           `json:"has_error,omitempty"`
	Accounts   []panelAccount `json:"accounts"`
	Management []menuEntry    `json:"management"`
}

func panelWindowFor(window quotaWindow) panelWindow {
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
		cell.Reset = time.Unix(int64(*window.Reset), 0).Local().Format("01-02 15:04")
	}
	return cell
}

func panelAccountFor(item profile, result quotaResult, selected string) panelAccount {
	account := panelAccount{
		Name: item.Name, Label: item.Label, Plan: strings.ToUpper(textAt(result.Usage, "plan_type")),
		Active: item.Active, Selected: item.Name == selected, Cached: result.Cached,
		Unavailable: result.Usage == nil && result.Err != nil,
		Actions:     accountActions(item, selected),
	}
	for _, window := range result.Windows {
		cell := panelWindowFor(window)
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
	for _, entry := range accountSupplement(result) {
		if entry.Title == "" || entry.Separator {
			continue
		}
		if len(entry.Children) > 0 {
			expiry := make([]string, 0, len(entry.Children))
			for _, children := range entry.Children {
				expiry = append(expiry, children.Title)
			}
			account.Detail = append(account.Detail, entry.Title+" · "+strings.Join(expiry, "、"))
		} else {
			account.Detail = append(account.Detail, entry.Title)
		}
	}
	for _, window := range account.Other {
		value := window.Label + "：" + window.Remaining
		if window.Reset != "" {
			value += " · " + window.Reset + " 重置"
		}
		account.Detail = append(account.Detail, value)
	}
	return account
}

func (c *menuController) panelModelLocked(selected string, management []menuEntry) panelModel {
	panel := panelModel{
		Updating: c.refreshing || c.mutating, HasError: c.refreshError != nil,
		Management: management, Accounts: make([]panelAccount, 0, len(c.profiles)),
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
		panel.Accounts = append(panel.Accounts, panelAccountFor(item, result, selected))
	}
	if !newest.IsZero() {
		panel.Updated = newest.Local().Format("15:04")
	}
	sort.SliceStable(panel.Accounts, func(i, j int) bool {
		return panel.Accounts[i].Active && !panel.Accounts[j].Active
	})
	return panel
}
