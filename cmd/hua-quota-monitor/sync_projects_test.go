//go:build (darwin && cgo) || windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
)

func TestDesktopSyncPreservesCloudAndConcurrentChanges(t *testing.T) {
	root := t.TempDir()
	s := menuServices{auth: filepath.Join(root, "auth.json"), store: filepath.Join(root, "store")}
	const accounts = "electron-account-renderer-state-v1"
	source := object{localProjects: object{"local": object{"id": "local", "rootPaths": []string{root}, "name": "项目", "private": "owner"}, "cloud": object{"chatGptBacking": true}}, accounts: object{"owner": "a", "inactive": object{"b": object{"globals": object{}, "atoms": object{}}}}}
	raw, err := json.Marshal(source)
	if err != nil {
		t.Fatal(err)
	}
	if err = writePrivate(s.stateFile(), raw); err != nil {
		t.Fatal(err)
	}
	checks := 0
	changed, err := s.syncProjects(func() (bool, error) { checks++; return checks == 3, nil })
	if changed || !errors.Is(err, errDesktopBusy) {
		t.Fatal(changed, err)
	}
	if after, err := readRegular(s.stateFile()); err != nil || !bytes.Equal(raw, after) {
		t.Fatal("客户端重新打开后状态被覆盖", err)
	}
	idle := func() (bool, error) { return false, nil }
	if changed, err = s.syncProjects(idle); err != nil || !changed {
		t.Fatal(changed, err)
	}
	after, err := readRegular(s.stateFile())
	if err != nil {
		t.Fatal(err)
	}
	data, err := projectJSON(after)
	if err != nil {
		t.Fatal(err)
	}
	target := data[accounts].(object)["inactive"].(object)["b"].(object)["globals"].(object)[localProjects].(object)
	if target["cloud"] != nil || target["local"].(object)["private"] != nil || target["local"].(object)["name"] != "项目" {
		t.Fatal(target)
	}
	if changed, err = s.syncProjects(idle); err != nil || changed {
		t.Fatal("重复同步发生变化", err)
	}
}
