package gateway

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
)

// The original generated frame and resolved physical paths are prepared once.
// Each ascending candidate filters only these cached facts; selection itself
// proceeds newest-first, so sharing a replay state's seenPaths would give the
// newest alias ownership instead of the earliest selected source occurrence.
// Encoded subsets are memoized too, so final output never resolves or replays.
type historyPreparedMedia struct {
	frame    generated.MediaFrame
	paths    []string
	original []byte
	variants map[string]historyMediaVariant
	// callID is the tool call that ToolCall.media lists the parts on. Empty for
	// page previews, which are never listed there.
	callID string
}

// historyMediaVariant is the frame with the parts that one page keeps.
type historyMediaVariant struct {
	parts []generated.MediaPart
	raw   []byte
}

func newHistoryPreparedMedia(frame generated.MediaFrame, raw []byte, callID string, store *historyReadOnlyMedia) *historyPreparedMedia {
	prepared := &historyPreparedMedia{frame: frame, original: raw, paths: make([]string, len(frame.Parts))}
	// A preview thumbnail group is keyed by its tool call, never by file
	// path, and does not claim its paths (as replay.go::buildMediaFrame):
	// two groups, or a group and a screenshot, over one stored file all stay
	// (office-preview spec §5.2, T-62).
	isPreviewGroup := frame.ToolCallId != nil && frame.Presentation != nil && *frame.Presentation == previewPresentationPageThumbnails
	if !isPreviewGroup {
		prepared.callID = callID
	}
	if store != nil && !isPreviewGroup {
		for i, part := range frame.Parts {
			prepared.paths[i] = store.urls[part.Url]
		}
	}
	return prepared
}

// filtered returns the frame without the files in seen; no raw frame when
// nothing is left. key names the parts it keeps.
func (m *historyPreparedMedia) filtered(seen map[string]struct{}) (variant historyMediaVariant, key string, err error) {
	mask := make([]byte, len(m.paths))
	kept := 0
	for i, path := range m.paths {
		if path != "" {
			if _, duplicate := seen[path]; duplicate {
				continue
			}
			seen[path] = struct{}{}
		}
		mask[i] = 1
		kept++
	}
	key = string(mask)
	if kept == len(m.paths) {
		return historyMediaVariant{parts: m.frame.Parts, raw: m.original}, key, nil
	}
	if kept == 0 {
		return historyMediaVariant{}, key, nil
	}
	if known, ok := m.variants[key]; ok {
		return known, key, nil
	}
	frame := m.frame
	frame.Parts = make([]generated.MediaPart, 0, kept)
	for i, part := range m.frame.Parts {
		if mask[i] != 0 {
			frame.Parts = append(frame.Parts, part)
		}
	}
	raw, err := json.Marshal(frame)
	if err != nil {
		return historyMediaVariant{}, "", err
	}
	if m.variants == nil {
		m.variants = make(map[string]historyMediaVariant)
	}
	variant = historyMediaVariant{parts: frame.Parts, raw: raw}
	m.variants[key] = variant
	return variant, key, nil
}

// placeOnPage appends the frames of the group to out and lists the same media
// on the tool calls of its message. Both leave out the files in seen, which
// earlier groups of this page already show.
func (g *historyPreparedGroup) placeOnPage(out [][]byte, seen map[string]struct{}) ([][]byte, error) {
	callParts := map[string][]generated.MediaPart{}
	pageKey := ""
	for i, raw := range g.frames {
		if media := g.media[i]; media != nil {
			variant, key, err := media.filtered(seen)
			if err != nil {
				return nil, err
			}
			raw = variant.raw
			pageKey += key + "|"
			if media.callID != "" && len(variant.parts) > 0 {
				callParts[media.callID] = append(callParts[media.callID], variant.parts...)
			}
		}
		if raw != nil {
			out = append(out, raw)
		}
	}
	return out, g.useMessageWith(callParts, pageKey)
}

// historyMessageVariant is the message with the media that one page lists.
type historyMessageVariant struct {
	message generated.Message
	encoded []byte
}

// useMessageWith makes message and encoded the ones whose calls list callParts.
// The prepared message without media stays unchanged in plain.
func (g *historyPreparedGroup) useMessageWith(callParts map[string][]generated.MediaPart, pageKey string) error {
	if g.media == nil || g.plain.message.ToolCalls == nil {
		return nil
	}
	if known, ok := g.variants[pageKey]; ok {
		g.message, g.encoded = known.message, known.encoded
		return nil
	}
	message, changed, err := historyMessageWithMedia(g.plain.message, callParts)
	if err != nil {
		return err
	}
	variant := g.plain
	if changed {
		variant.message = message
		if variant.encoded, err = json.Marshal(message); err != nil {
			return err
		}
	}
	g.variants[pageKey] = variant
	g.message, g.encoded = variant.message, variant.encoded
	return nil
}

// historyMessageWithMedia returns message with callParts on its tool calls.
// message itself stays as it is.
func historyMessageWithMedia(message generated.Message, callParts map[string][]generated.MediaPart) (generated.Message, bool, error) {
	calls := slices.Clone(*message.ToolCalls)
	changed := false
	// The replay shows the last call that carries an id, so the media goes there.
	for i := len(calls) - 1; i >= 0; i-- {
		parts, ok := callParts[calls[i].Id]
		if !ok {
			continue
		}
		delete(callParts, calls[i].Id)
		valid, err := historyValidMediaParts(parts)
		if err != nil {
			return message, false, err
		}
		if len(valid) == 0 {
			continue
		}
		raw, err := json.Marshal(valid)
		if err != nil {
			return message, false, err
		}
		if err = json.Unmarshal(raw, &calls[i].Media); err != nil {
			return message, false, err
		}
		changed = true
	}
	message.ToolCalls = &calls
	return message, changed, nil
}

// historyValidMediaParts leaves out a saved part that does not fit MediaPart.
// With it the page would fail its own format check and not load at all.
func historyValidMediaParts(parts []generated.MediaPart) ([]generated.MediaPart, error) {
	valid := make([]generated.MediaPart, 0, len(parts))
	for _, part := range parts {
		raw, err := json.Marshal(part)
		if err != nil {
			return nil, err
		}
		msg, serverErr := validateBodyAgainstSchema("MediaPart", raw)
		if serverErr {
			return nil, errors.New("media part schema unavailable")
		}
		if msg != "" {
			logsafeWarn("history: saved file left out of the page", "event", "history_media_left_out", "reason", "invalid_media_part")
			continue
		}
		valid = append(valid, part)
	}
	return valid, nil
}
