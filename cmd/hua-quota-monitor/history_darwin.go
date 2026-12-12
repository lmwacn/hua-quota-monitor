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
	"fmt"
	"path/filepath"
	"unsafe"
)

type quotaConnection struct{ db *C.sqlite3 }
type sqliteStatement = *C.sqlite3_stmt

func (path quotaDatabase) openDB(readOnly bool, run func(quotaConnection) error) error {
	directory, err := filepath.EvalSymlinks(filepath.Dir(string(path)))
	if err != nil {
		return err
	}
	name := C.CString(filepath.Join(directory, filepath.Base(string(path))))
	defer C.free(unsafe.Pointer(name))
	var db *C.sqlite3
	flags := C.int(C.SQLITE_OPEN_READWRITE | C.SQLITE_OPEN_CREATE)
	if readOnly {
		flags = C.SQLITE_OPEN_READONLY
	}
	status := C.sqlite3_open_v2(name, &db, flags|C.SQLITE_OPEN_NOFOLLOW, nil)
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
	for {
		switch C.sqlite3_step(statement) {
		case C.SQLITE_DONE:
			return nil
		case C.SQLITE_ROW:
			if read != nil {
				read(statement)
				continue
			}
			return nil
		default:
			return q.failure()
		}
	}
}

func columnText(statement sqliteStatement, column int) string {
	return C.GoString((*C.char)(unsafe.Pointer(C.sqlite3_column_text(statement, C.int(column)))))
}

func columnNumber(statement sqliteStatement, column int) float64 {
	return float64(C.sqlite3_column_double(statement, C.int(column)))
}
