//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

type profile struct {
	Name, Label, Path, ID, Email string
	Active, Selected             bool
	Err                          error
}

type credentials struct {
	Token, ID, Email string
}

func decodeCredentials(data []byte) (credentials, error) {
	var document struct {
		Tokens struct {
			Access string `json:"access_token"`
			ID     string `json:"account_id"`
			JWT    string `json:"id_token"`
		} `json:"tokens"`
	}
	if json.Unmarshal(data, &document) != nil || strings.TrimSpace(document.Tokens.Access) == "" {
		return credentials{}, errors.New("授权文件缺少有效的 access_token")
	}
	result := credentials{Token: document.Tokens.Access, ID: strings.TrimSpace(document.Tokens.ID)}
	parts := strings.Split(document.Tokens.JWT, ".")
	if len(parts) > 1 {
		data, _ := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
		var claims struct {
			Email string
			Auth  struct {
				ID string `json:"chatgpt_account_id"`
			} `json:"https://api.openai.com/auth"`
		}
		if json.Unmarshal(data, &claims) == nil {
			result.Email = claims.Email
			if result.ID == "" {
				result.ID = claims.Auth.ID
			}
		}
	}
	return result, nil
}

var aliasPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

type savedProfile struct {
	Label string `json:"display_name"`
}

type accountState struct {
	Version  int                     `json:"version"`
	Current  *string                 `json:"current"`
	Profiles map[string]savedProfile `json:"profiles"`
}

type accountStore struct {
	root, canonical string
}

func protectDirectory(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !plainDirectory(info) {
		return fmt.Errorf("目录路径无效：%s", path)
	}
	return secureDirectory(path)
}

func readRegular(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("路径必须是普通文件：%s", path)
	}
	file, err := openNoFollow(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
		return nil, fmt.Errorf("读取期间文件已变化：%s", path)
	}
	return io.ReadAll(file)
}

func writePrivate(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if parent, err := os.Lstat(dir); err != nil {
		return err
	} else if !plainDirectory(parent) {
		return fmt.Errorf("目录路径无效：%s", dir)
	}
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("路径必须是普通文件：%s", path)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	file, err := createPrivateTemp(dir)
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return replacePrivate(file.Name(), path)
}

func (s accountStore) authPath(alias string) (string, error) {
	if !aliasPattern.MatchString(alias) || !filepath.IsLocal(alias) {
		return "", errors.New("账号标识只能由 1–64 个英文字母、数字、下划线和连字号组成，且必须以字母或数字开头")
	}
	dir := filepath.Join(s.root, "accounts", alias)
	if info, err := os.Lstat(dir); err == nil && !plainDirectory(info) {
		return "", errors.New("账号目录不是普通目录")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return filepath.Join(dir, "auth.json"), nil
}

func (s accountStore) update(change func(*accountState, []profile) error, save bool) error {
	accounts := filepath.Join(s.root, "accounts")
	for _, dir := range []string{s.root, accounts, filepath.Join(s.root, "backups")} {
		if err := protectDirectory(dir); err != nil {
			return err
		}
	}
	lock, err := lockStore(filepath.Join(s.root, ".lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	var state accountState
	statePath := filepath.Join(s.root, "state.json")
	data, err := readRegular(statePath)
	switch {
	case errors.Is(err, os.ErrNotExist):
		state = accountState{Version: 2, Profiles: make(map[string]savedProfile)}
	case err != nil:
		return err
	case json.Unmarshal(data, &state) != nil || (state.Version != 1 && state.Version != 2):
		return errors.New("账号状态文件格式无效")
	}
	if state.Profiles == nil {
		state.Profiles = make(map[string]savedProfile)
	}
	folders, err := os.ReadDir(accounts)
	if err != nil {
		return err
	}
	sort.SliceStable(folders, func(i, j int) bool {
		return strings.ToLower(folders[i].Name()) < strings.ToLower(folders[j].Name())
	})
	var profiles []profile
	canonicalData, canonicalErr := readRegular(s.canonical)
	var canonical credentials
	if canonicalErr == nil {
		canonical, canonicalErr = decodeCredentials(canonicalData)
	}
	foundActive := false
	for _, folder := range folders {
		if !folder.IsDir() || !aliasPattern.MatchString(folder.Name()) {
			continue
		}
		name := folder.Name()
		path, err := s.authPath(name)
		if err != nil {
			return err
		}
		raw, err := readRegular(path)
		// 空目录可能来自一次中断的导入，只有具备授权文件才是账号。
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		label := state.Profiles[name].Label
		if label == "" {
			label = name
			state.Profiles[name] = savedProfile{Label: label}
		}
		item := profile{Name: name, Label: label, Path: path, Selected: state.Current != nil && *state.Current == name}
		auth, parseErr := decodeCredentials(raw)
		if err == nil {
			err = parseErr
		}
		item.Err, item.ID, item.Email = err, auth.ID, auth.Email
		item.Active = !foundActive && err == nil && canonicalErr == nil && sameAccount(auth, canonical)
		foundActive = foundActive || item.Active
		profiles = append(profiles, item)
	}
	if err := change(&state, profiles); err != nil {
		return err
	}
	if !save {
		return nil
	}
	state.Version = 2
	data, err = json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return writePrivate(statePath, append(data, '\n'))
}

func sameAccount(a, b credentials) bool {
	if a.ID != "" || b.ID != "" {
		return a.ID != "" && a.ID == b.ID
	}
	return a.Token != "" && a.Token == b.Token
}

func validLabel(label string) bool {
	return label != "" && utf8.ValidString(label) && utf8.RuneCountInString(label) <= 64 &&
		strings.IndexFunc(label, unicode.IsControl) < 0
}

func (s accountStore) profiles(sync bool) ([]profile, error) {
	var result []profile
	err := s.update(func(_ *accountState, profiles []profile) error {
		result = profiles
		if !sync {
			return nil
		}
		for _, item := range profiles {
			if item.Active {
				current, err := readRegular(s.canonical)
				if err != nil {
					return err
				}
				verified, err := decodeCredentials(current)
				if err != nil {
					return err
				}
				saved, err := readRegular(item.Path)
				if err != nil {
					return err
				}
				savedAuth, err := decodeCredentials(saved)
				if err != nil {
					return err
				}
				if sameAccount(verified, savedAuth) && !bytes.Equal(current, saved) {
					return writePrivate(item.Path, current)
				}
			}
		}
		return nil
	}, false)
	return result, err
}

func (s accountStore) bootstrap() error {
	if _, err := os.Lstat(filepath.Join(s.root, "state.json")); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	profiles, err := s.profiles(false)
	if err != nil || len(profiles) > 0 {
		return err
	}
	data, err := readRegular(s.canonical)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.add("current", "当前账号", data)
}

func (s accountStore) add(name, label string, data []byte) error {
	auth, err := decodeCredentials(data)
	if err != nil {
		return err
	}
	label = strings.TrimSpace(label)
	if !validLabel(label) {
		return errors.New("显示名称须为 1–64 个字符，且不能含控制字符")
	}
	return s.update(func(state *accountState, profiles []profile) error {
		path, err := s.authPath(name)
		if err != nil {
			return err
		}
		for _, item := range profiles {
			if strings.EqualFold(item.Name, name) {
				return errors.New("此账号标识已经存在")
			}
			if auth.ID != "" && item.ID == auth.ID {
				return fmt.Errorf("此登录账号已保存为「%s」", item.Label)
			}
		}
		if err := protectDirectory(filepath.Dir(path)); err != nil {
			return err
		}
		if err := writePrivate(path, data); err != nil {
			return err
		}
		state.Profiles[name] = savedProfile{Label: label}
		if state.Current == nil || len(profiles) == 0 {
			state.Current = &name
		}
		return nil
	}, true)
}

func (s accountStore) change(name, action, label string, authData []byte) error {
	return s.update(func(state *accountState, profiles []profile) error {
		for _, item := range profiles {
			if item.Name != name {
				continue
			}
			switch action {
			case "select":
				state.Current = &name
			case "rename":
				label = strings.TrimSpace(label)
				if !validLabel(label) {
					return errors.New("显示名称须为 1–64 个字符，且不能含控制字符")
				}
				state.Profiles[name] = savedProfile{Label: label}
			case "delete":
				entries, err := os.ReadDir(filepath.Dir(item.Path))
				if err != nil {
					return err
				}
				if len(entries) != 1 || entries[0].Name() != "auth.json" {
					return errors.New("账号目录含有其他文件，无法安全删除")
				}
				if err := os.Remove(item.Path); err != nil {
					return err
				}
				if err := os.Remove(filepath.Dir(item.Path)); err != nil {
					return err
				}
				delete(state.Profiles, name)
				if state.Current != nil && *state.Current == name {
					state.Current = nil
					for _, other := range profiles {
						if other.Name != name {
							state.Current = &other.Name
							break
						}
					}
				}
			case "reauthorize":
				auth, err := decodeCredentials(authData)
				if err != nil {
					return err
				}
				if item.ID == "" || item.ID != auth.ID {
					return errors.New("账号身份不一致，请使用原账号重新授权")
				}
				if item.Active {
					if err := writePrivate(s.canonical, authData); err != nil {
						return err
					}
				}
				return writePrivate(item.Path, authData)
			case "activate":
				target, err := readRegular(item.Path)
				if err != nil {
					return err
				}
				auth, err := decodeCredentials(target)
				if err != nil {
					return err
				}
				old, err := readRegular(s.canonical)
				if err == nil {
					oldAuth, err := decodeCredentials(old)
					if err != nil {
						return err
					}
					if sameAccount(oldAuth, auth) {
						target = old
					}
					if err := s.snapshot(profiles, old, oldAuth); err != nil {
						return err
					}
				} else if !errors.Is(err, os.ErrNotExist) {
					return err
				}
				if err := writePrivate(s.canonical, target); err != nil {
					return err
				}
				state.Current = &name
			default:
				return errors.New("未知账号操作")
			}
			return nil
		}
		return errors.New("账号不存在")
	}, action != "reauthorize")
}

func (s accountStore) snapshot(profiles []profile, data []byte, auth credentials) error {
	for _, item := range profiles {
		if item.Active {
			return writePrivate(item.Path, data)
		}
	}
	file, err := os.CreateTemp(filepath.Join(s.root, "backups"), "canonical-*.auth.json")
	if err != nil {
		return err
	}
	path := file.Name()
	if err := file.Close(); err != nil {
		return err
	}
	if err := writePrivate(path, data); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}
