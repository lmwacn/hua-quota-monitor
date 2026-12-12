//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type serviceReply struct {
	URL     string
	Changed bool
}
type menuServices struct {
	project, auth, store, base string
	watch                      bool
	once                       sync.Once
	dash                       dashboardHost
}

func sourceProject() string {
	_, file, _, _ := runtime.Caller(0)
	if !filepath.IsAbs(file) {
		return ""
	}
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}
func (s *menuServices) request(op string) (r serviceReply, err error) {
	switch op {
	case "ready":
		if s.watch {
			s.once.Do(func() { go s.watchProjects() })
		}
	case "sync":
		r.Changed, err = s.syncProjects(syncDesktopRunning)
	case "dashboard":
		r.URL, err = s.dashboard()
	default:
		err = errors.New("未知的菜单操作")
	}
	return
}
func (s *menuServices) stateFile() string {
	return filepath.Join(filepath.Dir(s.auth), ".codex-global-state.json")
}
func (s *menuServices) watchProjects() {
	var last os.FileInfo
	for {
		time.Sleep(time.Second)
		running, err := syncDesktopRunning()
		if running {
			last = nil
			continue
		}
		if err == nil {
			info, e := os.Stat(s.stateFile())
			if os.IsNotExist(e) {
				continue
			}
			err = e
			if err == nil {
				if last != nil && os.SameFile(last, info) && last.Size() == info.Size() && last.ModTime() == info.ModTime() {
					continue
				}
				time.Sleep(2 * time.Second)
				if _, err = s.syncProjects(syncDesktopRunning); err == nil {
					last = info
					continue
				}
			}
		}
		if !errors.Is(err, errDesktopBusy) {
			fmt.Fprintln(os.Stderr, "本地项目同步失败", err)
			time.Sleep(30 * time.Second)
		}
	}
}

var errDesktopBusy = errors.New("桌面客户端正在运行或本地状态发生变化，请正常退出后重试。")

func syncCheckIdle(check func() (bool, error)) error {
	running, err := check()
	if err != nil {
		return err
	}
	if running {
		return errDesktopBusy
	}
	return nil
}
func (s *menuServices) syncProjects(check func() (bool, error)) (bool, error) {
	if err := syncCheckIdle(check); err != nil {
		return false, err
	}
	path := s.stateFile()
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return false, nil
	}
	dir := filepath.Join(s.store, "local-project-sync")
	if err := protectDirectory(dir); err != nil {
		return false, err
	}
	lock, err := lockStore(filepath.Join(dir, "sync.lock"))
	if err != nil {
		return false, err
	}
	defer lock.Close()
	if err = syncCheckIdle(check); err != nil {
		return false, err
	}
	original, err := readRegular(path)
	if err != nil {
		return false, err
	}
	state, err := projectJSON(original)
	if err != nil {
		return false, err
	}
	baseline := filepath.Join(dir, "layout.json")
	previous := object{}
	if raw, e := readRegular(baseline); e == nil {
		previous, err = projectJSON(raw)
		if err != nil {
			return false, err
		}
	} else if !os.IsNotExist(e) {
		return false, e
	}
	var pins map[string]bool
	if owner, _ := state[contentOwner].(string); owner != "" {
		pins, err = localPins(filepath.Join(filepath.Dir(path), "state_5.sqlite"))
		if err != nil {
			return false, err
		}
	}
	before, _ := json.Marshal(state)
	old, _ := json.Marshal(previous)
	if err = mergeProjects(state, previous, s.identities(), pins); err != nil {
		return false, err
	}
	payload, err := json.Marshal(state)
	if err != nil {
		return false, err
	}
	current, err := json.Marshal(previous)
	if err != nil {
		return false, err
	}
	changed := !bytes.Equal(before, payload)
	if changed {
		if err = writePrivate(filepath.Join(dir, "last-backup.json"), original); err != nil {
			return false, err
		}
	}
	// 写入前再次检查，避免覆盖客户端重启或其他编辑产生的新状态。
	verify := func() error {
		if err := syncCheckIdle(check); err != nil {
			return err
		}
		now, err := readRegular(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(now, original) {
			return errDesktopBusy
		}
		return nil
	}
	if changed {
		f, err := createPrivateTemp(filepath.Dir(path))
		if err != nil {
			return false, err
		}
		defer os.Remove(f.Name())
		if _, err = f.Write(payload); err == nil {
			err = f.Sync()
		}
		if e := f.Close(); err == nil {
			err = e
		}
		if err == nil {
			err = verify()
		}
		if err == nil {
			err = replacePrivate(f.Name(), path)
		}
		if err != nil {
			return false, err
		}
	} else if err = verify(); err != nil {
		return false, err
	}
	if !bytes.Equal(current, old) {
		err = writePrivate(baseline, current)
	}
	return changed, err
}
func projectJSON(raw []byte) (object, error) {
	var state object
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if !json.Valid(raw) || dec.Decode(&state) != nil || state == nil {
		return nil, errors.New("项目状态文件格式错误")
	}
	return state, nil
}

func (s *menuServices) identities() map[string]string {
	ids := map[string]string{}
	paths := []string{s.auth}
	entries, _ := os.ReadDir(filepath.Join(s.store, "accounts"))
	for _, entry := range entries {
		if entry.IsDir() {
			paths = append(paths, filepath.Join(s.store, "accounts", entry.Name(), "auth.json"))
		}
	}
	for _, path := range paths {
		raw, err := readRegular(path)
		if err != nil {
			continue
		}
		var v struct{ Tokens map[string]any }
		if json.Unmarshal(raw, &v) != nil {
			continue
		}
		for _, k := range []string{"id_token", "access_token"} {
			token, _ := v.Tokens[k].(string)
			parts := strings.Split(token, ".")
			if len(parts) < 2 {
				continue
			}
			data, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
			if err != nil {
				continue
			}
			var claims object
			if json.Unmarshal(data, &claims) != nil {
				continue
			}
			auth, _ := claims["https://api.openai.com/auth"].(object)
			user, _ := auth["chatgpt_user_id"].(string)
			if user == "" {
				user, _ = auth["user_id"].(string)
			}
			id, _ := v.Tokens["account_id"].(string)
			if id == "" {
				id, _ = auth["chatgpt_account_id"].(string)
			}
			if user != "" && id != "" {
				key, _ := json.Marshal([]string{user, id})
				ids[fmt.Sprintf("%x", sha256.Sum256(key))] = id
				break
			}
		}
	}
	return ids
}
func localPins(path string) (map[string]bool, error) {
	ids := map[string]bool{}
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return ids, nil
	}
	err := quotaDatabase(path).readOnly(func(q quotaConnection) error {
		columns := map[string]bool{}
		if err := q.statement("PRAGMA table_info(threads)", nil, func(row sqliteStatement) { columns[columnText(row, 1)] = true }); err != nil {
			return err
		}
		if !columns["thread_section_id"] {
			return nil
		}
		return q.statement("SELECT id FROM threads WHERE thread_section_id=? AND archived=0", []any{"01984de2-8f74-7c91-a3b2-5c5e937cf318"}, func(row sqliteStatement) { ids[columnText(row, 0)] = true })
	})
	return ids, err
}
