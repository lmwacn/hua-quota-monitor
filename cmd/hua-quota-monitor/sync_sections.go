//go:build (darwin && cgo) || windows

package main

import (
	"maps"
	"slices"
	"strings"
)

const sectionsKey = "sidebar-custom-sections-v3"
const localThread = "codex:thread:local:"
const pendingKey = "pendingDeletionHostIdsByItemKey"

func splitSection(data, section object, ids map[string]bool) (local, private []any) {
	local, private = []any{}, []any{}
	for _, raw := range projectList(section["itemKeys"]) {
		key := projectString(raw)
		thread, ok := strings.CutPrefix(key, localThread)
		host := projectMap(data["threadHostIds"])[thread]
		project, isProject := strings.CutPrefix(key, "codex:project:")
		if ok && (host == nil || host == "local") || isProject && ids[project] {
			local = append(local, key)
		} else {
			private = append(private, key)
		}
	}
	return
}
func sectionID(section object) string {
	id := projectMap(section["hostSectionIds"])["local"]
	if id == nil {
		return projectString(section["id"])
	}
	return projectString(id)
}
func sectionView(data object, ids map[string]bool) object {
	byUI := map[string]object{}
	order := []string{}
	for _, raw := range projectList(data["sections"]) {
		section := projectMap(raw)
		local, private := splitSection(data, section, ids)
		hosts := projectMap(section["hostSectionIds"])
		localHosts := object{}
		if id, ok := hosts["local"]; ok {
			localHosts["local"] = id
		} else if len(hosts) > 0 || len(local) == 0 && len(private) > 0 {
			continue
		}
		key := projectString(section["id"])
		pending := object{}
		for id, raw := range projectMap(section[pendingKey]) {
			if slices.Contains(local, any(id)) && slices.Contains(projectList(raw), any("local")) {
				pending[id] = []any{"local"}
			}
		}
		byUI[key] = object{"id": sectionID(section), "name": section["name"], "itemKeys": local, "hostSectionIds": localHosts, "collapsed": slices.Contains(projectList(data["collapsedSectionIds"]), any(key)), "pendingDeletion": pending}
		order = append(order, key)
	}
	rows := []any{}
	for _, raw := range projectList(data["sectionOrder"]) {
		if key, ok := strings.CutPrefix(projectString(raw), "custom:"); ok && byUI[key] != nil {
			rows = append(rows, byUI[key])
			delete(byUI, key)
		}
	}
	for _, key := range order {
		if byUI[key] != nil {
			rows = append(rows, byUI[key])
		}
	}
	return object{"sections": rows}
}
func shareSections(keys []string, owner string, profiles map[string]syncProfile, ids map[string]bool, identities map[string]string, previous object) map[string]object {
	targets := []string{}
	views := map[string]object{}
	result := map[string]object{}
	for _, k := range keys {
		if account, ok := identities[k]; ok {
			targets = append(targets, k)
			data := projectMap(projectMap(profiles[k].atoms[sectionsKey])[account])
			result[k] = sectionView(data, ids)
			views[k] = object{"sections": result[k]}
		}
	}
	if len(targets) == 0 {
		return result
	}
	seed := bestProfile(targets, owner, func(k string) int {
		if len(projectList(result[k]["sections"])) > 0 {
			return 1
		}
		return 0
	})
	selected := projectMap(selectEdit(targets, owner, seed, views, previous, "sections"))
	rows := projectList(selected["sections"])
	if len(rows) == 0 && len(projectList(result[seed]["sections"])) == 0 {
		return result
	}
	for _, k := range targets {
		data := ensureMap(ensureMap(profiles[k].atoms, sectionsKey), identities[k])
		applySections(data, ids, rows, result[k])
		result[k] = sectionView(data, ids)
	}
	return result
}
func applySections(data object, ids map[string]bool, rows []any, view object) {
	local := map[string]bool{}
	for _, raw := range projectList(view["sections"]) {
		local[sectionID(projectMap(raw))] = true
	}
	shared := map[string]bool{}
	items := map[string]bool{}
	for _, raw := range rows {
		s := projectMap(raw)
		shared[sectionID(s)] = true
		for _, x := range projectList(s["itemKeys"]) {
			items[projectString(x)] = true
		}
	}
	old := projectList(data["sections"])
	existing := map[string]object{}
	result, oldIDs := []any{}, []any{}
	removed, custom := map[string]bool{}, map[string]bool{}
	for _, raw := range old {
		section := projectMap(raw)
		key := sectionID(section)
		if existing[key] != nil {
			panic(projectFormatError("本机分组标识冲突"))
		}
		existing[key] = section
		ui := projectString(section["id"])
		oldIDs = append(oldIDs, ui)
		if local[key] {
			custom["custom:"+ui] = true
			if !shared[key] {
				_, private := splitSection(data, section, ids)
				hosts := projectMap(section["hostSectionIds"])
				delete(hosts, "local")
				if len(private) == 0 && len(hosts) == 0 {
					removed[ui] = true
					continue
				}
				section["itemKeys"] = private
			}
		} else if shared[key] {
			panic(projectFormatError("本地分组与私有分组标识冲突"))
		}
		if !shared[key] {
			section["itemKeys"] = slices.DeleteFunc(projectList(section["itemKeys"]), func(x any) bool { return items[projectString(x)] })
		}
		result = append(result, section)
	}
	collapsed := slices.DeleteFunc(projectList(data["collapsedSectionIds"]), func(x any) bool { return removed[projectString(x)] })
	nextOrder := []any{}
	for _, raw := range rows {
		source := projectMap(raw)
		key := sectionID(source)
		section := existing[key]
		if section == nil {
			if slices.Contains(oldIDs, any(key)) {
				panic(projectFormatError("本地分组与已有分组标识冲突"))
			}
			section = object{"id": key}
			result = append(result, section)
			if len(projectMap(source["hostSectionIds"])) == 0 {
				legacy := projectList(data["appServerLegacySectionIds"])
				if data["appServerLegacySectionIds"] == nil {
					legacy = slices.Clone(oldIDs)
				}
				if !slices.Contains(legacy, any(key)) {
					legacy = append(legacy, key)
				}
				data["appServerLegacySectionIds"] = legacy
				data["appServerMigratedHostIds"] = slices.DeleteFunc(projectList(data["appServerMigratedHostIds"]), func(x any) bool { return x == "local" })
			}
		}
		ui := projectString(section["id"])
		nextOrder = append(nextOrder, "custom:"+ui)
		section["name"] = source["name"]
		maps.Copy(ensureMap(section, "hostSectionIds"), projectMap(source["hostSectionIds"]))
		_, private := splitSection(data, section, ids)
		localItems := projectList(source["itemKeys"])
		section["itemKeys"] = append(private, localItems...)
		if section[pendingKey] != nil || len(projectMap(source["pendingDeletion"])) > 0 {
			pending := ensureMap(section, pendingKey)
			for item := range pending {
				if !slices.Contains(private, any(item)) {
					delete(pending, item)
				}
			}
			maps.Copy(pending, projectMap(source["pendingDeletion"]))
		}
		collapsed = slices.DeleteFunc(collapsed, func(x any) bool { return x == ui })
		if source["collapsed"] == true {
			collapsed = append(collapsed, ui)
		}
		for _, item := range localItems {
			if thread, ok := strings.CutPrefix(projectString(item), localThread); ok {
				ensureMap(data, "threadHostIds")[thread] = "local"
			}
		}
	}
	order := []any{}
	index := -1
	for _, item := range projectList(data["sectionOrder"]) {
		if custom[projectString(item)] {
			if index < 0 {
				index = len(order)
			}
			continue
		}
		order = append(order, item)
	}
	if index < 0 {
		index = slices.IndexFunc(order, func(x any) bool { return x == "threads" || x == "chats" })
		if index < 0 {
			index = len(order)
		}
	}
	data["sectionOrder"] = slices.Insert(order, index, nextOrder...)
	data["sections"] = result
	data["collapsedSectionIds"] = collapsed
}
