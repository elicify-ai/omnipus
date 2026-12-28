package session

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/stretchr/testify/require"
)

// The B2 writer is not on the step-0 base. Bind to the agreed public signature
// without a substitute writer, so a missing method fails loudly, not at compile
// time and not by silently skipping the cases.
func imageCallRecorderForTest(t *testing.T, s *UnifiedStore, agent, provider, model string, usage images.Usage) func(context.Context, string) error {
	t.Helper()
	method := reflect.ValueOf(s).MethodByName("AppendImageCall")
	if !method.IsValid() {
		t.Fatal("BLOCKED: UnifiedStore.AppendImageCall not implemented — required by #2310 T-45 / FR-39")
	}
	sig := method.Type()
	require.Equal(t, 3, sig.NumIn())
	require.Equal(t, 1, sig.NumOut())
	require.Equal(t, reflect.TypeFor[context.Context](), sig.In(0))
	require.Equal(t, reflect.TypeFor[string](), sig.In(1))
	require.Equal(t, reflect.TypeFor[error](), sig.Out(0))
	require.Equal(t, reflect.Struct, sig.In(2).Kind())
	require.Equal(t, "ImageCall", sig.In(2).Name())
	call := reflect.New(sig.In(2)).Elem()
	for name, value := range map[string]any{"AgentID": agent, "Provider": provider, "Model": model, "Usage": usage} {
		field := call.FieldByName(name)
		require.True(t, field.CanSet(), "ImageCall.%s", name)
		require.Equal(t, reflect.TypeOf(value), field.Type(), "ImageCall.%s", name)
		field.Set(reflect.ValueOf(value))
	}
	return func(ctx context.Context, id string) error {
		res := method.Call([]reflect.Value{reflect.ValueOf(ctx), reflect.ValueOf(id), call})
		err, _ := res[0].Interface().(error) // signature above enforces the type; nil is success
		return err
	}
}

func imageCallNum(n int) *int { return &n }

func imageCallDiskRows(t *testing.T, root, sid string) []ArchiveRecord {
	t.Helper()
	archive, err := NewArchiveDayStore(root, sid)
	require.NoError(t, err)
	var rows []ArchiveRecord
	require.NoError(t, archive.ScanAll(func(_ ArchiveAddress, row ArchiveRecord) bool {
		rows = append(rows, row)
		return true
	}))
	return rows
}

func imageCallPictures(t *testing.T, row any, want int) {
	t.Helper()
	field := reflect.ValueOf(row).FieldByName("Pictures")
	if !field.IsValid() {
		t.Fatal("BLOCKED: Pictures count not implemented — required by #2310 T-45/T-48")
	}
	require.Equal(t, reflect.Int, field.Kind())
	require.Equal(t, int64(want), field.Int())
}

// T-45 / FR-39, Tokens dataset. A real disk entry and aggregates are
// separate observations. Zero and absent inputs are distinct fixtures.
func TestLaneB22310ImageCallWritesOneEntryAndExactTokenFacts(t *testing.T) {
	n := imageCallNum
	const agent, provider, model = "mia", "openrouter", "picture-accounting"
	for _, tc := range []struct {
		name           string
		usage          images.Usage
		in, out, total int
		providerCell   bool
	}{
		{"all", images.Usage{Input: n(10), Output: n(20), Total: n(30)}, 10, 20, 30, true},
		{"sum_missing_total", images.Usage{Input: n(10), Output: n(20)}, 10, 20, 30, true},
		{"preserve_inconsistent_total", images.Usage{Input: n(10), Output: n(20), Total: n(25)}, 10, 20, 25, true},
		{"input_only", images.Usage{Input: n(10)}, 10, 0, 0, true},
		{"output_only", images.Usage{Output: n(20)}, 0, 20, 0, true},
		{"no_report", images.Usage{}, 0, 0, 0, false},
		{"total_only", images.Usage{Total: n(500)}, 0, 0, 500, true},
		{"explicit_zeros", images.Usage{Input: n(0), Output: n(0), Total: n(0)}, 0, 0, 0, true},
		{"below_maximum", images.Usage{Total: n(999_999_999)}, 0, 0, 999_999_999, true},
		{"maximum", images.Usage{Total: n(1_000_000_000)}, 0, 0, 1_000_000_000, true},
		{"above_maximum", images.Usage{Total: n(1_000_000_001)}, 0, 0, 0, false},
		{"negative", images.Usage{Total: n(-1)}, 0, 0, 0, false},
		{"bad_total_only_is_absent", images.Usage{Input: n(10), Output: n(20), Total: n(-1)}, 10, 20, 30, true},
		{"bad_split_only_is_absent", images.Usage{Input: n(-1), Output: n(1_000_000_001), Total: n(44)}, 0, 0, 44, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestStore(t)
			record := imageCallRecorderForTest(t, s, agent, provider, model, tc.usage)
			meta, err := s.NewSession(SessionTypeChat, "webchat", agent)
			require.NoError(t, err)
			require.NoError(t, s.AppendTranscriptStrict(meta.ID, TranscriptEntry{ID: "chat-before-picture", Role: "assistant",
				Content: "ordinary chat", AgentID: agent, Model: "chat-control", ProviderID: "chat-provider",
				PromptTokens: 7, CompletionTokens: 12, Tokens: 19, Cost: 0.125, UnpricedTokens: 4,
				ToolCalls: []ToolCall{{ID: "ordinary-tool", Tool: "read_file"}}, Timestamp: time.Now().UTC()}))
			before, err := s.GetMeta(meta.ID)
			require.NoError(t, err)
			old := before.Stats
			require.Equal(t, 19, old.TokensTotal)
			require.Equal(t, 1, old.MessageCount)
			require.Equal(t, 1, old.ToolCalls)
			require.Equal(t, 0.125, old.Cost)
			require.Equal(t, 4, old.UnpricedTokens)
			oldRows := imageCallDiskRows(t, s.BaseDir(), meta.ID)

			require.NoError(t, record(t.Context(), meta.ID))
			rows := imageCallDiskRows(t, s.BaseDir(), meta.ID)
			require.Len(t, rows, len(oldRows)+1, "exactly one new disk entry per picture")
			require.Equal(t, oldRows, rows[:len(oldRows)])
			row := rows[len(oldRows)]
			require.Equal(t, EntryType("image_call"), row.Type)
			require.Equal(t, agent, row.AgentID)
			require.Equal(t, provider, row.ProviderID)
			if row.ModelID != "" {
				require.Equal(t, model, row.ModelID)
			}
			if row.Model != "" || row.ModelID == "" {
				require.Equal(t, model, row.Model)
			}
			require.False(t, row.Timestamp.IsZero())
			require.Equal(t, []int{tc.in, tc.out, tc.total}, []int{row.PromptTokens, row.CompletionTokens, row.Tokens})
			require.Empty(t, row.Content)
			require.Empty(t, row.Summary)
			require.Empty(t, row.ToolCalls)
			require.Nil(t, row.ModelMessage)
			require.Zero(t, row.Cost)
			require.Empty(t, row.BillingClass)

			after, err := s.GetMeta(meta.ID)
			require.NoError(t, err)
			stats := after.Stats
			require.Equal(t, []int{old.TokensIn + tc.in, old.TokensOut + tc.out, old.TokensTotal + tc.total},
				[]int{stats.TokensIn, stats.TokensOut, stats.TokensTotal})
			require.Equal(t, old.MessageCount, stats.MessageCount)
			require.Equal(t, old.ToolCalls, stats.ToolCalls)
			require.Equal(t, old.Cost, stats.Cost)
			require.Equal(t, old.UnpricedTokens, stats.UnpricedTokens)
			require.Equal(t, old.SubscriptionTokens, stats.SubscriptionTokens)
			require.Equal(t, old.ByModel["chat-control"], stats.ByModel["chat-control"])
			require.Equal(t, old.ByProvider["chat-provider"], stats.ByProvider["chat-provider"])
			modelCell, found := stats.ByModel[model]
			require.True(t, found, "a picture-only model must have a row")
			require.Equal(t, []int{tc.in, tc.out, tc.total}, []int{modelCell.In, modelCell.Out, modelCell.Total})
			imageCallPictures(t, modelCell, 1)
			providerCell, found := stats.ByProvider[provider]
			require.Equal(t, tc.providerCell, found, "only reported numbers produce a provider row")
			if found {
				require.Equal(t, []int{tc.in, tc.out, tc.total}, []int{providerCell.In, providerCell.Out, providerCell.Total})
				imageCallPictures(t, providerCell, 0)
				raw, marshalErr := json.Marshal(providerCell)
				require.NoError(t, marshalErr)
				require.NotContains(t, string(raw), `"pictures"`, "even a provider with reported tokens never shows pictures")
			}
		})
	}
}

func TestLaneB22310ImageCallRefusalsNeitherWriteNorCreateSession(t *testing.T) {
	const agent, provider, model = "mia", "openrouter", "picture-accounting"
	s := newTestStore(t)
	valid := imageCallRecorderForTest(t, s, agent, provider, model, images.Usage{})
	noModel := imageCallRecorderForTest(t, s, agent, provider, "", images.Usage{})
	meta, err := s.NewSession(SessionTypeChat, "webchat", agent)
	require.NoError(t, err)
	before, err := s.GetMeta(meta.ID)
	require.NoError(t, err)
	oldRows := imageCallDiskRows(t, s.BaseDir(), meta.ID)
	const missing = "image-accounting-unknown-session"
	require.NoDirExists(t, filepath.Join(s.BaseDir(), missing))
	require.Error(t, valid(t.Context(), missing), "unknown session is refused")
	require.NoDirExists(t, filepath.Join(s.BaseDir(), missing), "writer may not create a session")
	require.Error(t, noModel(t.Context(), meta.ID), "empty model is refused")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, valid(ctx, meta.ID), context.Canceled)
	expired, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Minute))
	defer stop()
	require.ErrorIs(t, valid(expired, meta.ID), context.DeadlineExceeded)
	require.Equal(t, oldRows, imageCallDiskRows(t, s.BaseDir(), meta.ID))
	after, err := s.GetMeta(meta.ID)
	require.NoError(t, err)
	require.Equal(t, before.Stats, after.Stats)
	// Same request without cancel must append. This catches a no-op fixture.
	require.NoError(t, valid(t.Context(), meta.ID))
	require.Len(t, imageCallDiskRows(t, s.BaseDir(), meta.ID), len(oldRows)+1)
}
