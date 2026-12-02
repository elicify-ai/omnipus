// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package config

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// stripRetiredToolLoadingKeys is the tool-loading part of the C-19
// config.json conversion (skills-tools-redesign-spec.md lines 206 and 209,
// Dataset D7 row 17, C-19 step B at line 471): it removes
// tools.manifest.compressed, tools.manifest.preview_all_lazy and each
// tools.mcp.servers.<id>.deferred from a config.json document, from the
// lower-case tools section and from any case variant of it (encoding/json
// binds "Tools" to the same field, and detectUnknownConfigFields keeps the
// variant as its own key). A manifest object left empty is removed, and so
// is a case-variant section left empty. It returns the removed paths,
// sorted. updateConfigLocked runs it on every write, the load included, so
// the keys leave config.json in the same write that stores the levels.
func stripRetiredToolLoadingKeys(doc map[string]any) []string {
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

// dropRetiredToolLoadingKeys removes the retired tool-loading keys
// (tools.manifest.compressed, tools.manifest.preview_all_lazy and
// tools.mcp.servers.<id>.deferred, Skills & Tools C-22) from a case variant
// of the tools section held in cfg.UnknownFields, and logs one WARN naming
// what it dropped.
//
// Why: encoding/json binds a key such as "Tools" to Config.Tools, but
// detectUnknownConfigFields also keeps it as its own top-level key, and
// Config.MarshalJSON writes it back out. GET /api/v1/config would then return
// the retired key, and PUT /api/v1/config refuses any body that names one, so
// a whole-config round trip would fail (Chief Architect ruling 2026-12-02,
// decisions/2026-12-02-ca-1963-retired-keys-and-skills-field.md). The keys
// are dropped here, on load, never in the PUT check. A file load normally
// finds nothing to drop, because the writer already removed the keys from
// config.json (stripRetiredToolLoadingKeys); this covers bytes that did not
// pass through the writer. The lower-case tools section needs nothing here:
// its retired fields left Config, so they are never served.
func dropRetiredToolLoadingKeys(cfg *Config) {
	var dropped []string
	for key, raw := range cfg.UnknownFields {
		if !strings.EqualFold(key, "tools") {
			continue
		}
		section, ok := decodeRetiredKeyObject(raw)
		if !ok {
			continue
		}
		paths := removeRetiredToolLoadingLeaves(key, section)
		if len(paths) == 0 {
			continue
		}
		dropped = append(dropped, paths...)
		if len(section) == 0 {
			delete(cfg.UnknownFields, key)
			continue
		}
		out, err := json.Marshal(section)
		if err != nil {
			// A map decoded from JSON always marshals; keep the load going
			// with the key removed rather than re-serving the retired value.
			logger.ErrorCF("config", "could not re-encode a tools section after dropping retired keys; the section is dropped",
				map[string]any{"key": key, "error": err.Error()})
			delete(cfg.UnknownFields, key)
			continue
		}
		cfg.UnknownFields[key] = out
	}
	if len(dropped) == 0 {
		return
	}
	sort.Strings(dropped)
	logger.WarnCF("config",
		"retired tool-loading settings ignored and dropped on load: they were replaced by levels in Skills & Tools",
		map[string]any{"keys": strings.Join(dropped, ", ")})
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

// decodeRetiredKeyObject decodes raw as a JSON object, keeping numbers as
// written. Anything else is left alone.
func decodeRetiredKeyObject(raw json.RawMessage) (map[string]any, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		return nil, false
	}
	return m, true
}
