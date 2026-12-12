//go:build (darwin && cgo) || windows

package main

import (
	"encoding/json"
	"math"
	"os"
	"time"
)

type quotaDatabase string

const schema = `
CREATE TABLE IF NOT EXISTS usage_cache (
    account_key TEXT PRIMARY KEY, observed_at REAL NOT NULL, payload_json TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS usage_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT, account_key TEXT NOT NULL, observed_at REAL NOT NULL,
    window_key TEXT NOT NULL, label TEXT NOT NULL, duration_seconds INTEGER, reset_at REAL,
    used_percent REAL NOT NULL
);
CREATE INDEX IF NOT EXISTS usage_history_lookup
ON usage_history(account_key, window_key, observed_at);`

func (path quotaDatabase) connect(run func(quotaConnection) error) error {
	return path.openDB(false, run)
}
func (path quotaDatabase) readOnly(run func(quotaConnection) error) error {
	return path.openDB(true, run)
}

func (path quotaDatabase) initialize() error {
	if err := path.connect(func(q quotaConnection) error { return q.exec(schema) }); err != nil {
		return err
	}
	return os.Chmod(string(path), 0600)
}

func epoch(at time.Time) float64 { return float64(at.UnixNano()) / 1e9 }

func (path quotaDatabase) record(key string, result quotaResult) error {
	payload, err := json.Marshal(result.Usage)
	if err != nil {
		return err
	}
	observed := epoch(result.Observed)
	return path.connect(func(q quotaConnection) error {
		if err := q.exec("BEGIN IMMEDIATE"); err != nil {
			return err
		}
		defer q.exec("ROLLBACK")
		if err := q.statement(`INSERT INTO usage_cache(account_key, observed_at, payload_json)
VALUES(?, ?, ?) ON CONFLICT(account_key) DO UPDATE SET observed_at=excluded.observed_at,
payload_json=excluded.payload_json WHERE excluded.observed_at >= usage_cache.observed_at`,
			[]any{key, observed, string(payload)}, nil); err != nil {
			return err
		}
		for _, window := range result.Windows {
			if window.Used == nil {
				continue
			}
			var duration, reset any
			if window.Seconds != 0 {
				duration = window.Seconds
			}
			if window.Reset != nil {
				reset = *window.Reset
			}
			if err := q.statement(`INSERT INTO usage_history
(account_key, observed_at, window_key, label, duration_seconds, reset_at, used_percent)
VALUES (?, ?, ?, ?, ?, ?, ?)`, []any{key, observed, window.Key, window.Label, duration, reset,
				math.Max(0, math.Min(100, *window.Used))}, nil); err != nil {
				return err
			}
		}
		if err := q.statement("DELETE FROM usage_history WHERE observed_at < ?",
			[]any{epoch(result.Observed.Add(-30 * 24 * time.Hour))}, nil); err != nil {
			return err
		}
		return q.exec("COMMIT")
	})
}

func (path quotaDatabase) recent(key string, now time.Time) (object, time.Time, error) {
	var data string
	var observed float64
	err := path.readOnly(func(q quotaConnection) error {
		return q.statement("SELECT observed_at,payload_json FROM usage_cache WHERE account_key=? AND observed_at>=?",
			[]any{key, epoch(now.Add(-10 * time.Minute))}, func(statement sqliteStatement) {
				observed = columnNumber(statement, 0)
				data = columnText(statement, 1)
			})
	})
	if data == "" || err != nil {
		return nil, time.Time{}, err
	}
	var usage object
	err = json.Unmarshal([]byte(data), &usage)
	return usage, time.Unix(0, int64(observed*1e9)), err
}
