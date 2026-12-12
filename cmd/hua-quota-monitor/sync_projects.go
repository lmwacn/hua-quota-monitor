//go:build (darwin && cgo) || windows

package main

import (
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
)

const (
	contentOwner  = "electron-renderer-content-owner"
	ownerAtoms    = "electron-owner-atoms:"
	projectSort   = "flat-project-sidebar-preferences-v1"
	sidebarPins   = "unified-sidebar-pinned-order-v1"
	localProjects = "local-projects"
	mappingsKey   = "app-server-project-id-by-legacy-project-id-by-host"
	pinnedVisible = "sidebar-priority-show-pinned-v1"
	collapsedKey  = "sidebar-collapsed-sections-v1"
	threadOrder   = "app-server-pinned-thread-order-v1"
)

type syncProfile struct{ global, atoms object }
type projectFormatError string

// 客户端文件含大量未知字段，仅校验会读写的路径；遇到不兼容结构直接放弃整次合并。
func projectMap(v any) object {
	if v == nil {
		return object{}
	}
	m, ok := v.(object)
	if !ok {
		panic(projectFormatError("项目状态应为对象"))
	}
	return m
}
func ensureMap(m object, k string) object { v := projectMap(m[k]); m[k] = v; return v }
func projectList(v any) []any {
	if v == nil {
		return []any{}
	}
	a, ok := v.([]any)
	if !ok {
		panic(projectFormatError("项目状态应为列表"))
	}
	return a
}
func projectString(v any) string {
	s, ok := v.(string)
	if !ok || s == "" {
		panic(projectFormatError("项目标识无效"))
	}
	return s
}
func filterIDs(v any, keys map[string]bool) []any {
	out := []any{}
	for _, x := range projectList(v) {
		if keys[projectString(x)] {
			out = append(out, x)
		}
	}
	return out
}
func replaceIDs(m object, k string, selected any, keys map[string]bool) {
	values := filterIDs(selected, keys)
	out := []any{}
	for _, x := range projectList(m[k]) {
		if keys[projectString(x)] {
			if len(values) == 0 {
				continue
			}
			x, values = values[0], values[1:]
		}
		out = append(out, x)
	}
	out = append(out, values...)
	if len(out) > 0 || m[k] != nil {
		m[k] = out
	}
}

func mergeProjects(state, previous object, identities map[string]string, pinned map[string]bool) (err error) {
	defer func() {
		if r := recover(); r != nil {
			if msg, ok := r.(projectFormatError); ok {
				err = errors.New(string(msg))
			} else {
				panic(r)
			}
		}
	}()
	owner, _ := state[contentOwner].(string)
	modern := owner != ""
	profiles := map[string]syncProfile{}
	if modern {
		for key := range identities {
			if atoms, ok := state[ownerAtoms+key].(object); ok {
				profiles[key] = syncProfile{state, atoms}
			}
		}
	} else {
		saved := projectMap(state["electron-account-renderer-state-v1"])
		owner, _ = saved["owner"].(string)
		for key, raw := range projectMap(saved["inactive"]) {
			entry := projectMap(raw)
			if entry["globals"] == nil || entry["atoms"] == nil {
				return errors.New("账号项目状态缺失")
			}
			profiles[key] = syncProfile{projectMap(entry["globals"]), projectMap(entry["atoms"])}
		}
		if owner != "" && len(profiles) > 0 {
			profiles[owner] = syncProfile{state, ensureMap(state, "electron-persisted-atom-state")}
		}
	}
	if _, ok := profiles[owner]; !ok || len(profiles) < 2 {
		return nil
	}
	keys := slices.Sorted(maps.Keys(profiles))
	globals := []object{state}
	if !modern {
		for _, k := range keys {
			if k != owner {
				globals = append(globals, profiles[k].global)
			}
		}
	}
	ids := shareLocalProjects(globals)
	views := map[string]object{}
	for _, k := range keys {
		views[k] = projectView(profiles[k], ids, pinned, modern)
	}
	if len(ids) > 0 {
		seed := bestProfile(keys, owner, func(k string) int {
			p := projectMap(views[k]["pins"])
			score := 0
			if len(projectList(p["sidebar"]))+len(projectList(p["ids"])) > 0 {
				score += 2
			}
			if len(projectList(projectMap(views[k]["order"])["sidebar"])) > 0 {
				score++
			}
			return score
		})
		for _, kind := range []string{"order", "pins"} {
			value := projectMap(selectEdit(keys, owner, seed, views, previous, kind))
			fields := layoutFields[kind]
			for _, p := range profiles {
				replaceIDs(p.global, fields[0], value["ids"], ids)
				replaceIDs(p.atoms, fields[1], value["sidebar"], prefixedIDs(ids, "codex:project:"))
				if kind == "order" {
					pref := ensureMap(p.atoms, projectSort)
					pref["projectSortMode"] = projectString(value["mode"])
					if value["mode"] == "manual" {
						if pref["chatSortMode"] == "manual" && pref["manualSortVersion"] != json.Number("1") {
							return errors.New("项目手动排序与旧版聊天排序设置冲突")
						}
						pref["manualSortVersion"] = json.Number("1")
					}
				}
			}
		}
		for _, g := range globals {
			order := projectList(g["project-order"])
			for _, id := range slices.Sorted(maps.Keys(ids)) {
				if !slices.Contains(order, any(id)) {
					order = append(order, id)
				}
			}
			g["project-order"] = order
		}
	}
	sections := shareSections(keys, owner, profiles, ids, identities, previous)
	if modern {
		shareActivity(keys, owner, profiles, pinned, views, previous)
	}
	for _, k := range keys {
		view := projectView(profiles[k], ids, pinned, modern)
		if sec, ok := sections[k]; ok {
			view["sections"] = sec
		} else if sec, ok := projectMap(previous[k])["sections"]; ok {
			view["sections"] = sec
		}
		previous[k] = view
	}
	return nil
}
func projectUpdated(p object) float64 {
	if p["updatedAt"] == nil {
		return 0
	}
	n, ok := p["updatedAt"].(json.Number)
	if ok {
		if v, err := n.Float64(); err == nil {
			return v
		}
	}
	panic(projectFormatError("项目更新时间格式异常"))
}
func cloudProject(p object) bool {
	for _, key := range []string{"chatGptBacking", "retiredChatGptBacking", "chatGptBackingCreation", "chatGptBackingRecoveryPending"} {
		if x := p[key]; x != nil && x != false && x != "" {
			return true
		}
	}
	return false
}
func shareLocalProjects(globals []object) map[string]bool {
	shared := map[string]object{}
	ids := map[string]bool{}
	for _, g := range globals {
		for id, raw := range projectMap(g[localProjects]) {
			p := projectMap(raw)
			if cloudProject(p) {
				continue
			}
			roots := projectList(p["rootPaths"])
			if p["id"] != id || len(roots) == 0 {
				panic(projectFormatError("本地项目记录格式异常"))
			}
			for _, x := range roots {
				if !filepath.IsAbs(projectString(x)) {
					panic(projectFormatError("本地项目路径非绝对路径"))
				}
			}
			candidate := object{}
			for _, k := range []string{"id", "name", "rootPaths", "createdAt", "updatedAt"} {
				if x, ok := p[k]; ok {
					candidate[k] = x
				}
			}
			old := shared[id]
			if old == nil || projectUpdated(candidate) > projectUpdated(old) {
				shared[id] = candidate
			} else if projectUpdated(candidate) == projectUpdated(old) && !reflect.DeepEqual(candidate, old) {
				panic(projectFormatError("同一项目有冲突且更新时间相同"))
			}
			ids[id] = true
		}
	}
	mappings := object{}
	for _, g := range globals {
		for host, raw := range projectMap(g[mappingsKey]) {
			for id, value := range projectMap(raw) {
				if ids[id] {
					byHost := ensureMap(mappings, host)
					if prior, ok := byHost[id]; ok && !reflect.DeepEqual(prior, value) {
						panic(projectFormatError("项目后端映射冲突"))
					}
					byHost[id] = value
				}
			}
		}
	}
	for _, g := range globals {
		for id, candidate := range shared {
			dest := ensureMap(ensureMap(g, localProjects), id)
			if cloudProject(dest) {
				panic(projectFormatError("本地项目标识与云端项目冲突"))
			}
			maps.Copy(dest, candidate)
		}
		for host, raw := range mappings {
			maps.Copy(ensureMap(ensureMap(g, mappingsKey), host), projectMap(raw))
		}
	}
	return ids
}

func bestProfile(keys []string, owner string, score func(string) int) string {
	best := keys[0]
	for _, k := range keys {
		if score(k) > score(best) || score(k) == score(best) && k == owner {
			best = k
		}
	}
	return best
}
func selectEdit(keys []string, owner, seed string, views map[string]object, previous object, field string) any {
	var edit, known string
	for _, k := range keys {
		old, ok := projectMap(previous[k])[field]
		if !ok {
			continue
		}
		if known == "" || k == owner {
			known = k
		}
		if !reflect.DeepEqual(views[k][field], old) && (edit == "" || k == owner) {
			edit = k
		}
	}
	if edit != "" {
		return views[edit][field]
	}
	if known != "" {
		return projectMap(previous[known])[field]
	}
	return views[seed][field]
}

var layoutFields = map[string][2]string{"order": {"project-order", "unified-sidebar-project-order-v1"}, "pins": {"pinned-project-ids", sidebarPins}}
var activityDefaults = map[string]bool{"sidebar-priority-show-priority-v1": true, pinnedVisible: false, "sidebar-priority-show-scheduled-v1": false}

func prefixedIDs(ids map[string]bool, prefix string) map[string]bool {
	out := map[string]bool{}
	for id := range ids {
		out[prefix+id] = true
	}
	return out
}
func projectView(p syncProfile, ids, pinned map[string]bool, modern bool) object {
	out := object{}
	for kind, f := range layoutFields {
		out[kind] = object{"ids": filterIDs(p.global[f[0]], ids), "sidebar": filterIDs(p.atoms[f[1]], prefixedIDs(ids, "codex:project:"))}
	}
	pref := projectMap(p.atoms[projectSort])
	mode := "updated_at"
	if pref["projectSortMode"] == "manual" && pref["manualSortVersion"] == json.Number("1") {
		mode = "manual"
	}
	projectMap(out["order"])["mode"] = mode
	if modern {
		a := object{"sidebar": filterIDs(p.atoms[sidebarPins], prefixedIDs(pinned, "codex:thread:local:")), "order": filterIDs(p.atoms[threadOrder], pinned), "collapsed": projectMap(p.atoms[collapsedKey])["pinned"] == true}
		for k, v := range activityDefaults {
			if x, ok := p.atoms[k]; ok {
				a[k] = x
			} else {
				a[k] = v
			}
		}
		out["activity"] = a
	}
	return out
}
func shareActivity(keys []string, owner string, profiles map[string]syncProfile, pinned map[string]bool, views map[string]object, previous object) {
	old := object{}
	current := map[string]object{}
	for _, k := range keys {
		old[k] = projectMap(previous[k])["activity"]
		current[k] = projectMap(views[k]["activity"])
	}
	seed := bestProfile(keys, owner, func(k string) int {
		a := current[k]
		if a[pinnedVisible] == true || len(projectList(a["sidebar"]))+len(projectList(a["order"])) > 0 {
			return 1
		}
		return 0
	})
	selected := object{}
	for field := range current[owner] {
		selected[field] = selectEdit(keys, owner, seed, current, old, field)
	}
	for _, p := range profiles {
		for k, v := range activityDefaults {
			if p.atoms[k] != nil || selected[k] != v {
				p.atoms[k] = selected[k]
			}
		}
		if p.atoms[collapsedKey] != nil || selected["collapsed"] == true {
			ensureMap(p.atoms, collapsedKey)["pinned"] = selected["collapsed"]
		}
		replaceIDs(p.atoms, sidebarPins, selected["sidebar"], prefixedIDs(pinned, "codex:thread:local:"))
		replaceIDs(p.atoms, threadOrder, selected["order"], pinned)
	}
}
