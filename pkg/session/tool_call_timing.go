// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package session

import "encoding/json"

// MarshalJSON keeps an explicitly measured zero without changing the default
// encoding of other durations or inferring a measurement during decoding.
func (tc ToolCall) MarshalJSON() ([]byte, error) {
	type plainToolCall ToolCall
	if !tc.DurationMeasured || tc.DurationMS != 0 {
		return json.Marshal(plainToolCall(tc))
	}

	// The outer field shadows only duration_ms and has no omitempty tag.
	return json.Marshal(struct {
		plainToolCall
		DurationMS int64 `json:"duration_ms"`
	}{plainToolCall: plainToolCall(tc), DurationMS: tc.DurationMS})
}
