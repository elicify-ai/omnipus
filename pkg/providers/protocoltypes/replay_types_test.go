package protocoltypes

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
)

// privateReplayState fills every in-process replay field with a value that is
// easy to find if it ever leaks.
func privateReplayState() (ReplayStamp, []ReplyBlock, TurnNoteKind, SystemBlockKind) {
	return ReplayStamp{Series: "LEAK-SERIES", Generation: 7731, NotReplayable: true},
		[]ReplyBlock{
			{Kind: ReplyBlockReasoning, Reasoning: "LEAK-REASONING"},
			{Kind: ReplyBlockText, Text: "LEAK-TEXT"},
			{Kind: ReplyBlockToolCall, ToolCallID: "LEAK-ID", ToolName: "LEAK-TOOL", ToolArguments: `{"leak":1}`},
		},
		TurnNoteKind("LEAK-NOTE"), SystemBlockKind("LEAK-BLOCK")
}

func mustMarshal(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %T: %v", v, err)
	}
	return string(b)
}

// Serializing a value that carries replay state gives exactly the bytes of the
// same value without it.
func TestReplayState_NeverSerialized(t *testing.T) {
	stamp, blocks, note, kind := privateReplayState()

	plain := Message{Role: "assistant", Content: "hello", SystemParts: []ContentBlock{{Type: "text", Text: "part"}}}
	for name, mark := range map[string]func(*Message){
		"stamp":       func(m *Message) { m.Replay = stamp },
		"blocks":      func(m *Message) { m.ReplyBlocks = blocks },
		"note":        func(m *Message) { m.TurnNote = note },
		"system kind": func(m *Message) { m.SystemParts = []ContentBlock{{Type: "text", Text: "part", Kind: kind}} },
	} {
		t.Run("message "+name, func(t *testing.T) {
			marked := plain
			mark(&marked)
			if reflect.DeepEqual(marked, plain) {
				t.Fatal("instrument: the marked message carries no replay state")
			}
			if got, want := mustMarshal(t, marked), mustMarshal(t, plain); got != want {
				t.Errorf("serialized message = %s, want %s", got, want)
			}
		})
	}

	t.Run("response blocks", func(t *testing.T) {
		plain := LLMResponse{Content: "hello", FinishReason: "stop"}
		marked := plain
		marked.ReplyBlocks = blocks
		if got, want := mustMarshal(t, marked), mustMarshal(t, plain); got != want {
			t.Errorf("serialized response = %s, want %s", got, want)
		}
	})
}

// Outside JSON cannot set replay state: a decoded value is always unstamped,
// not a note, unordered and unlabeled, whatever keys the document has.
func TestReplayState_NeverReadFromJSON(t *testing.T) {
	const doc = `{"role":"assistant","content":"x",
		"Replay":{"Series":"s","Generation":1},"replay":{"Series":"s","Generation":1},
		"ReplyBlocks":[{"Kind":"text"}],"replyblocks":[{"Kind":"text"}],
		"TurnNote":"clock","turnnote":"clock",
		"system_parts":[{"type":"text","text":"p","Kind":"breadcrumb","kind":"breadcrumb"}]}`
	var m Message
	if err := json.Unmarshal([]byte(doc), &m); err != nil {
		t.Fatalf("decode message: %v", err)
	}
	want := Message{Role: "assistant", Content: "x", SystemParts: []ContentBlock{{Type: "text", Text: "p"}}}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("decoded message = %+v, want %+v", m, want)
	}

	var r LLMResponse
	if err := json.Unmarshal([]byte(`{"content":"x","ReplyBlocks":[{"Kind":"text"}]}`), &r); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if r.ReplyBlocks != nil {
		t.Errorf("decoded response blocks = %+v, want nil", r.ReplyBlocks)
	}
}

// A copied message or slice of blocks shares no mutable data with its source.
func TestReplayState_CopiesAreIndependent(t *testing.T) {
	stamp, blocks, _, _ := privateReplayState()
	original := Message{Role: "assistant", Replay: stamp, ReplyBlocks: blocks}
	wantStamp, wantBlocks, _, _ := privateReplayState()

	c := original
	c.Replay.Generation++
	c.Replay.Series = "other"
	c.ReplyBlocks = slices.Clone(original.ReplyBlocks)
	for i := range c.ReplyBlocks {
		c.ReplyBlocks[i] = ReplyBlock{Kind: ReplyBlockText, Text: "changed"}
	}
	if !reflect.DeepEqual(original.Replay, wantStamp) {
		t.Errorf("stamp of the original = %+v, want %+v", original.Replay, wantStamp)
	}
	if !reflect.DeepEqual(original.ReplyBlocks, wantBlocks) {
		t.Errorf("blocks of the original = %+v, want %+v", original.ReplyBlocks, wantBlocks)
	}

	// The promise holds only while no field is a reference to shared data.
	for _, typ := range []reflect.Type{reflect.TypeOf(ReplayStamp{}), reflect.TypeOf(ReplyBlock{})} {
		for i := range typ.NumField() {
			switch f := typ.Field(i); f.Type.Kind() {
			case reflect.String, reflect.Int, reflect.Bool:
			default:
				t.Errorf("%s.%s is a %s: a plain copy would share it", typ.Name(), f.Name, f.Type)
			}
		}
	}
}

// The fixed words are part of the log-line contract (notes_<kind>) and of the
// comparison of system blocks; the empty word always means "none".
func TestReplayState_KindWords(t *testing.T) {
	for _, tc := range []struct{ got, want string }{
		{string(TurnNoteClock), "clock"},
		{string(TurnNoteScratchpad), "scratchpad"},
		{string(TurnNoteGoalRubric), "goal_rubric"},
		{string(TurnNoteManifest), "manifest"},
		{string(SystemBlockInstructions), "instructions"},
		{string(SystemBlockBreadcrumb), "breadcrumb"},
		{string(SystemBlockReliefNotice), "relief_notice"},
	} {
		if tc.got != tc.want {
			t.Errorf("kind = %q, want %q", tc.got, tc.want)
		}
	}
	kinds := []ReplyBlockKind{"", ReplyBlockText, ReplyBlockReasoning, ReplyBlockToolCall}
	slices.Sort(kinds)
	if n := len(slices.Compact(kinds)); n != 4 {
		t.Errorf("%d distinct reply block kinds, want 4 counting the empty one", n)
	}
}

type statusError struct{ status int }

func (e *statusError) Error() string { return fmt.Sprintf("provider said %d", e.status) }

func TestReasoningBindingError_KeepsTheProviderError(t *testing.T) {
	cause := &statusError{status: 400}
	err := fmt.Errorf("call: %w", &ReasoningBindingError{Err: cause})

	var refusal *ReasoningBindingError
	if !errors.As(err, &refusal) {
		t.Fatal("the refusal is not found through a wrapping error")
	}
	if refusal.Error() != cause.Error() {
		t.Errorf("text = %q, want the text of the provider error, %q", refusal.Error(), cause.Error())
	}
	var got *statusError
	if !errors.As(err, &got) || got != cause {
		t.Errorf("provider error behind the refusal = %v, want %v", got, cause)
	}
	if errors.As(error(cause), &refusal) {
		t.Error("a plain provider error is reported as a refusal")
	}
}

func TestReasoningBindingError_WithoutCause(t *testing.T) {
	for name, e := range map[string]*ReasoningBindingError{"nil": nil, "empty": {}} {
		if e.Error() == "" {
			t.Errorf("%s: empty error text", name)
		}
		if e.Unwrap() != nil {
			t.Errorf("%s: Unwrap() = %v, want nil", name, e.Unwrap())
		}
	}
}
