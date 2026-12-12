//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"unsafe"

	"golang.org/x/sys/windows"
)

type quotaConnection struct{ db uintptr }
type sqliteStatement struct {
	handle uintptr
	err    *error
}

var (
	sqliteDLL         = windows.NewLazySystemDLL("winsqlite3.dll")
	sqliteOpen        = sqliteDLL.NewProc("sqlite3_open_v2")
	sqliteClose       = sqliteDLL.NewProc("sqlite3_close")
	sqliteBusyTimeout = sqliteDLL.NewProc("sqlite3_busy_timeout")
	sqliteExec        = sqliteDLL.NewProc("sqlite3_exec")
	sqlitePrepare     = sqliteDLL.NewProc("sqlite3_prepare_v2")
	sqliteFinalize    = sqliteDLL.NewProc("sqlite3_finalize")
	sqliteBindText    = sqliteDLL.NewProc("sqlite3_bind_text")
	sqliteBindNull    = sqliteDLL.NewProc("sqlite3_bind_null")
	sqliteStep        = sqliteDLL.NewProc("sqlite3_step")
	sqliteColumnText  = sqliteDLL.NewProc("sqlite3_column_text")
	sqliteColumnBytes = sqliteDLL.NewProc("sqlite3_column_bytes")
	sqliteCopy        = windows.NewLazySystemDLL("kernel32.dll").NewProc("RtlMoveMemory")
)

func sqliteError(status uintptr) error {
	if status == 0 {
		return nil
	}
	return fmt.Errorf("额度历史数据库操作失败（SQLite %d）", status)
}

func (path quotaDatabase) openDB(readOnly bool, run func(quotaConnection) error) error {
	if err := sqliteDLL.Load(); err != nil {
		return fmt.Errorf("无法加载 Windows 系统 SQLite：%w", err)
	}
	if info, err := os.Lstat(string(path)); err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("额度历史数据库必须是普通文件")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	name, err := windows.BytePtrFromString(string(path))
	if err != nil {
		return err
	}
	flags := uintptr(0x2 | 0x4)
	if readOnly {
		flags = 0x1
	}
	var db uintptr
	status, _, _ := sqliteOpen.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&db)), flags|0x01000000, 0)
	if db != 0 {
		defer sqliteClose.Call(db)
	}
	if status != 0 {
		return sqliteError(status)
	}
	status, _, _ = sqliteBusyTimeout.Call(db, 5000)
	if status != 0 {
		return sqliteError(status)
	}
	return run(quotaConnection{db})
}

func (q quotaConnection) exec(query string) error {
	sql, err := windows.BytePtrFromString(query)
	if err != nil {
		return err
	}
	status, _, _ := sqliteExec.Call(q.db, uintptr(unsafe.Pointer(sql)), 0, 0, 0)
	return sqliteError(status)
}

func (q quotaConnection) statement(query string, values []any, read func(sqliteStatement)) error {
	sql, err := windows.BytePtrFromString(query)
	if err != nil {
		return err
	}
	var stmt uintptr
	status, _, _ := sqlitePrepare.Call(q.db, uintptr(unsafe.Pointer(sql)), uintptr(len(query)), uintptr(unsafe.Pointer(&stmt)), 0)
	if status != 0 {
		return sqliteError(status)
	}
	defer sqliteFinalize.Call(stmt)
	for i, v := range values {
		index := uintptr(i + 1)
		if v == nil {
			status, _, _ = sqliteBindNull.Call(stmt, index)
		} else {
			// 避免平台浮点调用约定差异。参数均对应有明确数值或文本亲和性的 SQLite 列。
			var value string
			switch x := v.(type) {
			case float64:
				value = strconv.FormatFloat(x, 'g', -1, 64)
			case int:
				value = strconv.Itoa(x)
			case string:
				value = x
			default:
				return fmt.Errorf("不支持的数据库参数 %T", v)
			}
			ptr, err := windows.BytePtrFromString(value)
			if err != nil {
				return err
			}
			status, _, _ = sqliteBindText.Call(stmt, index, uintptr(unsafe.Pointer(ptr)), uintptr(len(value)), ^uintptr(0))
		}
		if status != 0 {
			return sqliteError(status)
		}
	}
	for {
		status, _, _ = sqliteStep.Call(stmt)
		switch status {
		case 101:
			return nil
		case 100:
			if read != nil {
				read(sqliteStatement{stmt, &err})
				if err != nil {
					return err
				}
			}
		default:
			return sqliteError(status)
		}
	}
}

func columnText(row sqliteStatement, col int) string {
	ptr, _, _ := sqliteColumnText.Call(row.handle, uintptr(col))
	if ptr == 0 {
		*row.err = errors.New("历史数据库缺少字段值")
		return ""
	}
	n, _, _ := sqliteColumnBytes.Call(row.handle, uintptr(col))
	if n == 0 {
		return ""
	}
	data := make([]byte, n)
	sqliteCopy.Call(uintptr(unsafe.Pointer(&data[0])), ptr, n)
	return string(data)
}

func columnNumber(row sqliteStatement, col int) float64 {
	v, err := strconv.ParseFloat(columnText(row, col), 64)
	if err != nil {
		*row.err = errors.New("历史数据库数值无效")
	}
	return v
}
