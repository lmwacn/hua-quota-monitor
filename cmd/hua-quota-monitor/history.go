//go:build darwin && cgo

package main

/*
#cgo LDFLAGS: -lsqlite3
#include <sqlite3.h>
#include <stdlib.h>

static int bind_text(sqlite3_stmt *statement, int index, const char *text) {
	return sqlite3_bind_text(statement, index, text, -1, SQLITE_TRANSIENT);
}
*/
import "C"

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"
	"unsafe"
)

type quotaDatabase string
type quotaConnection struct{ db *C.sqlite3 }
type sqliteStatement = *C.sqlite3_stmt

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
	directory, err := filepath.EvalSymlinks(filepath.Dir(string(path)))
	if err != nil {
		return err
	}
	name := C.CString(filepath.Join(directory, filepath.Base(string(path))))
	defer C.free(unsafe.Pointer(name))
	var db *C.sqlite3
	status := C.sqlite3_open_v2(name, &db, C.SQLITE_OPEN_READWRITE|C.SQLITE_OPEN_CREATE|C.SQLITE_OPEN_NOFOLLOW, nil)
	if db != nil {
		defer C.sqlite3_close(db)
	}
	if status != C.SQLITE_OK {
		return fmt.Errorf("无法打开额度历史数据库（%d）", status)
	}
	C.sqlite3_busy_timeout(db, 5000)
	return run(quotaConnection{db})
}

func (q quotaConnection) failure() error {
	return fmt.Errorf("额度历史数据库：%s", C.GoString(C.sqlite3_errmsg(q.db)))
}

func (q quotaConnection) exec(query string) error {
	sql := C.CString(query)
	defer C.free(unsafe.Pointer(sql))
	if C.sqlite3_exec(q.db, sql, nil, nil, nil) != C.SQLITE_OK {
		return q.failure()
	}
	return nil
}

func (q quotaConnection) statement(query string, values []any, read func(sqliteStatement)) error {
	sql := C.CString(query)
	defer C.free(unsafe.Pointer(sql))
	var statement *C.sqlite3_stmt
	if C.sqlite3_prepare_v2(q.db, sql, -1, &statement, nil) != C.SQLITE_OK {
		return q.failure()
	}
	defer C.sqlite3_finalize(statement)
	for i, value := range values {
		var status C.int
		index := C.int(i + 1)
		switch value := value.(type) {
		case string:
			text := C.CString(value)
			status = C.bind_text(statement, index, text)
			C.free(unsafe.Pointer(text))
		case float64:
			status = C.sqlite3_bind_double(statement, index, C.double(value))
		case int:
			status = C.sqlite3_bind_int64(statement, index, C.sqlite3_int64(value))
		case nil:
			status = C.sqlite3_bind_null(statement, index)
		default:
			return fmt.Errorf("不支持的数据库参数 %T", value)
		}
		if status != C.SQLITE_OK {
			return q.failure()
		}
	}
	switch C.sqlite3_step(statement) {
	case C.SQLITE_DONE:
		return nil
	case C.SQLITE_ROW:
		if read != nil {
			read(statement)
		}
		return nil
	default:
		return q.failure()
	}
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
	err := path.connect(func(q quotaConnection) error {
		return q.statement("SELECT observed_at,payload_json FROM usage_cache WHERE account_key=? AND observed_at>=?",
			[]any{key, epoch(now.Add(-10 * time.Minute))}, func(statement *C.sqlite3_stmt) {
				observed = float64(C.sqlite3_column_double(statement, 0))
				data = C.GoString((*C.char)(unsafe.Pointer(C.sqlite3_column_text(statement, 1))))
			})
	})
	if data == "" || err != nil {
		return nil, time.Time{}, err
	}
	var usage object
	err = json.Unmarshal([]byte(data), &usage)
	return usage, time.Unix(0, int64(observed*1e9)), err
}
