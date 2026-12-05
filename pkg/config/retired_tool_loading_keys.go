// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package config

import (
	"bytes"
	"encoding/json"
	"fmt"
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

// dropToolLoadingKeysFromVariantSections removes the same tool-loading keys
// StripRetiredToolLoadingKeys removes, case-insensitively, from each
// case-variant tools section the decode kept in cfg.UnknownFields ("Tools",
// "TOOLS", ...), so the RUNNING config never carries them in any spelling.
// The lower-case section needs no help: ToolsConfig has no field for the
// keys, so the decode already drops them. A variant section left empty is
// removed, as StripRetiredToolLoadingKeys does for the document. It changes
// only the decoded config, never config.json: one start leaves the stored
// keys in the file (Chief Architect ruling 2026-12-03, A; founder Q39 A,
// Skills & Tools spec line 228), and the round trip of an old instance
// (Chief Architect 2026-12-02 §1, kept at 21:15Z) holds for every spelling.
// No load warning is written (spec line 206).
func dropToolLoadingKeysFromVariantSections(cfg *Config) error {
	paths := make([]string, 0, len(cfg.UnknownFields))
	for key, raw := range cfg.UnknownFields {
		if !strings.EqualFold(key, "tools") {
			continue
		}
		var section map[string]any
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&section); err != nil {
			return fmt.Errorf("config: decode the %q section: %w", key, err)
		}
		if section == nil {
			continue
		}
		before := len(paths)
		paths = append(paths, removeRetiredToolLoadingLeaves(key, section)...)
		if len(paths) == before {
			continue
		}
		if len(section) == 0 {
			delete(cfg.UnknownFields, key)
			continue
		}
		out, err := json.Marshal(section)
		if err != nil {
			return fmt.Errorf("config: encode the %q section: %w", key, err)
		}
		cfg.UnknownFields[key] = out
	}
	return nil
}
