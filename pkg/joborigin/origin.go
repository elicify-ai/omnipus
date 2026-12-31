// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Package joborigin carries the server-derived origin of one job.
package joborigin

import (
	"encoding/json"
	"strings"
)

// Value is web or a connector. Empty is absence, not damaged storage.
type Value string

const (
	Web     Value = "web"
	Damaged Value = "!damaged"
	prefix        = "connector:"
)

func Connector(id string) Value {
	if id == "" {
		return Damaged
	}
	return Value(prefix + id)
}

func (v Value) ConnectorID() (string, bool) {
	id, ok := strings.CutPrefix(string(v), prefix)
	return id, ok && id != ""
}

// OrWeb is for a notice without a last job.
func (v Value) OrWeb() Value {
	if v == "" {
		return Web
	}
	return v
}

// FromList reads the old on-disk format: prefer web (including independent),
// otherwise the first connection. Invalid data is never a missing value.
func FromList(ids []string) Value {
	var first Value
	for _, id := range ids {
		v := Value(id)
		switch v {
		case Web, "independent":
			first = Web
		default:
			if _, ok := v.ConnectorID(); !ok {
				return Damaged
			}
			if first == "" {
				first = v
			}
		}
	}
	return first
}

// UnmarshalJSON keeps an origin error separate from the rest of the record.
// This lets a readable job run without logins even if this field is damaged.
func (v *Value) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*v = ""
		return nil
	}
	var one string
	if json.Unmarshal(data, &one) == nil {
		origin := Value(one)
		if _, ok := origin.ConnectorID(); origin == Web || ok {
			*v = origin
		} else {
			*v = Damaged
		}
		return nil
	}
	var old []string
	if json.Unmarshal(data, &old) == nil {
		*v = FromList(old)
	} else {
		*v = Damaged
	}
	return nil
}
