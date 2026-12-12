//go:build (darwin && cgo) || windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

type object = map[string]any

type quotaWindow struct {
	Key, Label string
	Seconds    int
	Used       *float64
	Reset      *float64
}

type quotaResult struct {
	Usage, Reset object
	Windows      []quotaWindow
	Observed     time.Time
	Cached       bool
	Err          error
}

var errLoginExpired = errors.New("登录态无效或已过期，请重新授权")

type quotaClient struct {
	base  string
	http  *http.Client
	cache quotaDatabase
}

func mapAt(data object, key string) object {
	result, _ := data[key].(map[string]any)
	return result
}

func listAt(data object, key string) []any {
	result, _ := data[key].([]any)
	return result
}

func textAt(data object, key string) string {
	result, _ := data[key].(string)
	return result
}

func numeric(value any) *float64 {
	var result float64
	switch value := value.(type) {
	case float64:
		result = value
	case string:
		number, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil {
			return nil
		}
		result = number
	default:
		return nil
	}
	if math.IsNaN(result) || math.IsInf(result, 0) {
		return nil
	}
	return &result
}

func windowLabel(seconds int) string {
	switch {
	case seconds <= 0:
		return "额度"
	case seconds == 18000:
		return "5 小时"
	case seconds == 604800:
		return "周额度"
	case seconds >= 28*86400 && seconds <= 31*86400:
		return "月额度"
	case seconds%86400 == 0:
		return fmt.Sprintf("%d 天", seconds/86400)
	case seconds%3600 == 0:
		return fmt.Sprintf("%d 小时", seconds/3600)
	case seconds%60 == 0:
		return fmt.Sprintf("%d 分钟", seconds/60)
	default:
		return fmt.Sprintf("%d 秒", seconds)
	}
}

func quotaWindows(usage object) []quotaWindow {
	windows := limitWindows("main", "", mapAt(usage, "rate_limit"))
	for index, value := range listAt(usage, "additional_rate_limits") {
		section, ok := value.(map[string]any)
		if !ok {
			continue
		}
		label := textAt(section, "limit_name")
		if label == "" {
			label = textAt(section, "metered_feature")
		}
		if label == "" {
			label = "附加额度"
		}
		key := fmt.Sprintf("additional:%d:%s", index, label)
		windows = append(windows, limitWindows(key, label+" · ", mapAt(section, "rate_limit"))...)
	}
	return windows
}

func limitWindows(section, prefix string, limit object) []quotaWindow {
	var windows []quotaWindow
	for _, key := range []string{"primary_window", "secondary_window"} {
		window := mapAt(limit, key)
		if len(window) == 0 {
			continue
		}
		seconds := 0
		if value := numeric(window["limit_window_seconds"]); value != nil && *value > 0 &&
			*value == math.Trunc(*value) && *value <= math.MaxInt32 {
			seconds = int(*value)
		}
		windows = append(windows, quotaWindow{
			Label: prefix + windowLabel(seconds), Seconds: seconds,
			Used: numeric(window["used_percent"]), Reset: numeric(window["reset_at"]),
		})
	}
	sort.SliceStable(windows, func(i, j int) bool {
		return windows[i].Seconds > 0 && (windows[j].Seconds == 0 || windows[i].Seconds < windows[j].Seconds)
	})
	for index := range windows {
		window := &windows[index]
		if window.Seconds == 0 {
			window.Key = fmt.Sprintf("%s:unknown-%d", section, index)
		} else {
			window.Key = fmt.Sprintf("%s:%d", section, window.Seconds)
		}
	}
	return windows
}

func (q quotaClient) get(ctx context.Context, endpoint string, auth credentials) (object, error) {
	for attempt := 0; attempt < 3; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, q.base+endpoint, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+auth.Token)
		if auth.ID != "" {
			req.Header.Set("ChatGPT-Account-Id", auth.ID)
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "hua-quota-monitor/1.0")
		response, err := q.http.Do(req)
		if err == nil {
			defer response.Body.Close()
			switch {
			case response.StatusCode == 401 || response.StatusCode == 403:
				return nil, fmt.Errorf("HTTP %d：%w", response.StatusCode, errLoginExpired)
			case response.StatusCode != 200:
				return nil, fmt.Errorf("额度接口返回 HTTP %d", response.StatusCode)
			}
			var data object
			decoder := json.NewDecoder(io.LimitReader(response.Body, 4<<20))
			if err := decoder.Decode(&data); err != nil || data == nil {
				return nil, errors.New("无法解析额度接口返回的数据")
			}
			return data, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if attempt < 2 {
			timer := time.NewTimer(time.Duration(attempt+1) * 400 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return nil, errors.New("网络连接暂时异常，已重试 3 次")
}

func (q quotaClient) fetch(ctx context.Context, item profile, path string) quotaResult {
	if item.Err != nil {
		return quotaResult{Err: item.Err}
	}
	raw, err := readRegular(path)
	if err != nil {
		return quotaResult{Err: err}
	}
	auth, err := decodeCredentials(raw)
	if err != nil {
		return quotaResult{Err: err}
	}
	key := auth.ID
	if key == "" {
		key = item.Name
	}
	type resetResult struct {
		value object
		err   error
	}
	reset := make(chan resetResult, 1)
	go func() {
		value, err := q.get(ctx, "/backend-api/wham/rate-limit-reset-credits", auth)
		reset <- resetResult{value, err}
	}()
	usage, usageErr := q.get(ctx, "/backend-api/wham/usage", auth)
	result := quotaResult{Usage: usage, Observed: time.Now()}
	if usageErr == nil {
		result.Windows = quotaWindows(usage)
		result.Err = q.cache.record(key, result)
	} else {
		result.Err = usageErr
		cached, at, cacheErr := q.cache.recent(key, result.Observed)
		if cached != nil {
			result.Usage, result.Observed, result.Cached = cached, at, true
			result.Windows = quotaWindows(cached)
		}
		result.Err = errors.Join(result.Err, cacheErr)
	}
	credits := <-reset
	result.Reset = credits.value
	if credits.err != nil {
		result.Err = errors.Join(result.Err, fmt.Errorf("重置卡：%w", credits.err))
	}
	return result
}
