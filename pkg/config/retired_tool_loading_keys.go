// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package config

import (
	"sort"
	"strings"
)

// StripRetiredToolLoadingKeys removes tools.manifest.compressed,
// tools.manifest.preview_all_lazy and each tools.mcp.servers.<id>.deferred
// from a config.json document, from the lower-case tools section and from
// any case variant of it (encoding/json binds "Tools" to the same field, and
// detectUnknownConfigFields keeps the variant as its own key). A manifest
// object left empty is removed, and so is a case-variant section left empty.
// It returns the removed paths, sorted.
//
// Only a person's save calls it, inside its own change to the one writer
// (Chief Architect ruling 2026-12-03, retired tool-loading keys: A): the
// shared config.json writer never does, so no start removes the keys and a
// stored one stays in the file with no effect (founder Q39 A, Skills & Tools
// spec line 228).
func StripRetiredToolLoadingKeys(doc map[string]any) []string {
	var paths []string
	for key, v := range doc {
		if !strings.EqualFold(key, "tools") {
			continue
		}
		section, ok := v.(map[string]any)
		if !ok {
			continue
		}
		paths = append(paths, removeRetiredToolLoadingLeaves(key, section)...)
		if key != "tools" && len(section) == 0 {
			delete(doc, key)
		}
	}
	sort.Strings(paths)
	return paths
}

// removeRetiredToolLoadingLeaves deletes the retired leaves from one tools
// section and returns their dotted paths. A manifest object left empty is
// removed too.
func removeRetiredToolLoadingLeaves(sectionKey string, section map[string]any) []string {
	var paths []string
	for mk, mv := range section {
		obj, ok := mv.(map[string]any)
		if !ok {
			continue
		}
		switch {
		case strings.EqualFold(mk, "manifest"):
			for k := range obj {
				if strings.EqualFold(k, "compressed") || strings.EqualFold(k, "preview_all_lazy") {
					delete(obj, k)
					paths = append(paths, sectionKey+"."+mk+"."+k)
				}
			}
			if len(obj) == 0 {
				delete(section, mk)
			}
		case strings.EqualFold(mk, "mcp"):
			for sk, sv := range obj {
				servers, ok := sv.(map[string]any)
				if !ok || !strings.EqualFold(sk, "servers") {
					continue
				}
				for id, v := range servers {
					server, ok := v.(map[string]any)
					if !ok {
						continue
					}
					for k := range server {
						if strings.EqualFold(k, "deferred") {
							delete(server, k)
							paths = append(paths, sectionKey+"."+mk+"."+sk+"."+id+"."+k)
						}
					}
				}
			}
		}
	}
	return paths
}
