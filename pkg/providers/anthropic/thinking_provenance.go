package anthropicprovider

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// Issue #2181 B1: never send a thinking block whose signature was not minted
// for this request's conversation. A block signed in conversation A and
// replayed into conversation B (or into a new helper's first request) is
// refused by the API ("The block is bound to a different conversation");
// block_binding drop_block only makes the API drop it after it was sent.
//
// This process remembers, per block it received, the conversation it was
// minted in: a fingerprint of the system prompt and every non-volatile
// message up to and including the current loop's user message (the part of
// the prefix a tool loop never changes). A current-loop block remembered
// for a different fingerprint is left out before the call. A block this
// process does not remember (minted before a restart, or evicted) is kept
// and the existing drop_block rule applies, exactly as before.

// thinkingOriginLimit bounds how many minted blocks are remembered; the
// oldest are forgotten first.
const thinkingOriginLimit = 4096

type thinkingOrigins struct {
	mu    sync.Mutex
	byKey map[string]string // block key -> conversation fingerprint
	order []string          // keys, oldest first
}

var mintedThinking = &thinkingOrigins{byKey: map[string]string{}} //nolint:gochecknoglobals // process-wide provenance of received thinking blocks

func (o *thinkingOrigins) remember(key, conversation string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, known := o.byKey[key]; !known {
		o.order = append(o.order, key)
	}
	o.byKey[key] = conversation
	for len(o.order) > thinkingOriginLimit {
		delete(o.byKey, o.order[0])
		o.order = o.order[1:]
	}
}

func (o *thinkingOrigins) origin(key string) (string, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	conversation, ok := o.byKey[key]
	return conversation, ok
}

// thinkingBlockKey identifies a stored block by its signature (thinking) or
// its data (redacted_thinking), hashed; "" when the block is unreadable or
// carries neither.
func thinkingBlockKey(raw string) string {
	var block struct {
		Type      string `json:"type"`
		Signature string `json:"signature"`
		Data      string `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &block); err != nil {
		return ""
	}
	id := ""
	switch block.Type {
	case "thinking":
		id = block.Signature
	case "redacted_thinking":
		id = block.Data
	}
	if id == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(block.Type + "\x00" + id))
	return hex.EncodeToString(sum[:])
}

// conversationFingerprint hashes the system prompt and every non-volatile
// message before the current tool loop (currentLoopStart), as buildParams
// sends their text.
func conversationFingerprint(messages []Message) string {
	h := sha256.New()
	for _, m := range messages[:currentLoopStart(messages)] {
		if m.Volatile {
			continue
		}
		writeField(h, m.Role)
		if m.Role == "system" && len(m.SystemParts) > 0 {
			for _, part := range m.SystemParts {
				writeField(h, part.Text)
			}
		} else {
			writeField(h, m.Content)
		}
		writeField(h, m.ToolCallID)
		for _, tc := range m.ToolCalls {
			writeField(h, tc.ID)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// writeField writes s length-prefixed, so field boundaries cannot shift.
func writeField(h hash.Hash, s string) {
	_, _ = fmt.Fprintf(h, "%d:%s;", len(s), s)
}

// rememberMintedThinking records the conversation each block of resp was
// minted in.
func rememberMintedThinking(conversation string, resp *LLMResponse) {
	if resp == nil {
		return
	}
	for _, raw := range resp.ThinkingBlocks {
		if key := thinkingBlockKey(raw); key != "" {
			mintedThinking.remember(key, conversation)
		}
	}
}

// withoutForeignThinking returns messages with every current-loop thinking
// block that this process remembers minting for a different conversation
// removed, and how many it removed. An assistant message left with nothing to
// send is dropped. The input is never mutated.
func withoutForeignThinking(messages []Message, conversation string) ([]Message, int) {
	start := currentLoopStart(messages)
	removed := 0
	out := make([]Message, 0, len(messages))
	for i, m := range messages {
		if i < start || m.Role != "assistant" || len(m.ThinkingBlocks) == 0 {
			out = append(out, m)
			continue
		}
		kept := make([]string, 0, len(m.ThinkingBlocks))
		for _, raw := range m.ThinkingBlocks {
			if origin, known := mintedThinking.origin(thinkingBlockKey(raw)); known && origin != conversation {
				removed++
				continue
			}
			kept = append(kept, raw)
		}
		if len(kept) == len(m.ThinkingBlocks) {
			out = append(out, m)
			continue
		}
		if len(kept) == 0 && m.Content == "" && len(m.ToolCalls) == 0 {
			continue
		}
		m.ThinkingBlocks = kept
		if len(kept) == 0 {
			m.ThinkingBlocks = nil
		}
		out = append(out, m)
	}
	if removed == 0 {
		return messages, 0
	}
	return out, removed
}

// logForeignThinking makes the omission visible: counts and the model only,
// never content or a signature.
func logForeignThinking(model string, foreign int) {
	if foreign == 0 {
		return
	}
	logger.WarnCF("anthropic", "thinking blocks from another conversation left out of the request", map[string]any{
		"model": model,
		"count": foreign,
	})
}
