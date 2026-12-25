package session

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/memory"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/protocoltypes"
)

func withReplayState(m providers.Message) providers.Message {
	m.Replay = protocoltypes.ReplayStamp{Series: "LEAK-SERIES", Generation: 7731, NotReplayable: true}
	m.ReplyBlocks = []protocoltypes.ReplyBlock{{Kind: protocoltypes.ReplyBlockReasoning, Reasoning: "LEAK-REASONING"}}
	m.TurnNote = "LEAK-NOTE"
	parts := append([]providers.ContentBlock(nil), m.SystemParts...)
	for i := range parts {
		parts[i].Kind = "LEAK-BLOCK"
	}
	m.SystemParts = parts
	return m
}

// A message that carries replay state is saved with exactly the bytes of the
// same message without it, and comes back without any.
func TestSavedHistory_NeverHoldsReplayState(t *testing.T) {
	plain := populatedMessage()
	marked := withReplayState(plain)
	if len(marked.SystemParts) == 0 || marked.SystemParts[0].Kind == "" {
		t.Fatal("instrument: the marked message has no labeled system block")
	}

	save := func(m providers.Message) string {
		t.Helper()
		payload, err := EncodeModelPayload(m)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		b, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		return string(b)
	}
	load := func(saved string) providers.Message {
		t.Helper()
		var payload ModelPayload
		if err := json.Unmarshal([]byte(saved), &payload); err != nil {
			t.Fatalf("read back: %v", err)
		}
		m, err := DecodeModelPayload(payload)
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		return m
	}

	saved, want := save(marked), save(plain)
	if saved != want {
		t.Errorf("saved message = %s, want %s", saved, want)
	}
	loaded := load(saved)
	if !reflect.DeepEqual(loaded, load(want)) {
		t.Errorf("loaded message = %+v, want %+v", loaded, load(want))
	}
	if loaded.Replay != (protocoltypes.ReplayStamp{}) || loaded.ReplyBlocks != nil || loaded.TurnNote != "" || loaded.SystemParts[0].Kind != "" {
		t.Errorf("loaded message carries replay state: %+v", loaded)
	}

	line := func(m providers.Message) string {
		t.Helper()
		b, err := json.Marshal(memory.ArchivedMessage{Message: m, TS: 1})
		if err != nil {
			t.Fatalf("marshal archive line: %v", err)
		}
		return string(b)
	}
	if got, want := line(marked), line(plain); got != want {
		t.Errorf("archive line = %s, want %s", got, want)
	}
}
