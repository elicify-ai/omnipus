//go:build s1seams

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"image/color"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestA2CreateImageRecordsReportedTokensBeforeMediaRegistration(t *testing.T) {
	rows := []struct {
		name, usage string
		want        [3]int
	}{
		{"reported", `{"prompt_tokens":10,"completion_tokens":20,"total_tokens":30}`, [3]int{10, 20, 30}},
		{"sum only when both reported", `{"prompt_tokens":10,"completion_tokens":20}`, [3]int{10, 20, 30}},
		{"reported total wins", `{"prompt_tokens":10,"completion_tokens":20,"total_tokens":25}`, [3]int{10, 20, 25}},
		{"input only", `{"prompt_tokens":10}`, [3]int{10, 0, 0}},
		{"none", `{}`, [3]int{}},
		{"total only", `{"total_tokens":500}`, [3]int{0, 0, 500}},
		{"reported zero", `{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}`, [3]int{}},
		{"at max", `{"total_tokens":1000000000}`, [3]int{0, 0, 1_000_000_000}},
		{"over max", `{"total_tokens":1000000001}`, [3]int{}},
		{"negative", `{"total_tokens":-1}`, [3]int{}},
		{"non-integer", `{"total_tokens":1.5}`, [3]int{}},
		{"text", `{"total_tokens":"12"}`, [3]int{}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			picture := imagefixture.Picture(t, color.NRGBA{R: 80, A: 255})
			server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply {
				return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(picture, row.usage)}
			})
			f := newLoopImageFixture(t, loopImageStep(loopImageCall("record", "record", "record.png")), loopImageTerminal())
			// Use a synchronous real turn so its session id is known at the
			// media registration boundary; the only intercepted operation is
			// delegated unchanged to the original media store.
			meta := imageRecordingSession(t, f)
			observed := make(chan imageRecordingSnapshot, 1)
			f.loop.SetMediaStore(&imageRecordingMediaStore{FileMediaStore: f.media, atStore: func() {
				archive, err := session.NewArchiveDayStore(f.store.BaseDir(), meta.ID)
				var records []session.TranscriptEntry
				if err == nil {
					err = archive.ScanAll(func(_ session.ArchiveAddress, record session.ArchiveRecord) bool {
						if record.Type == "image_call" {
							records = append(records, record.TranscriptEntry)
						}
						return true
					})
				}
				observed <- imageRecordingSnapshot{records: records, err: err}
			}})
			imageRecordingRunTurn(t, f, meta.ID, nil)
			assertLoopImageRequests(t, server, "record")
			atRegistration := loopImageAwait(t, observed, "real media registration reads the archive")
			require.NoError(t, atRegistration.err)
			require.Len(t, atRegistration.records, 1, "T-45: already durable before registration and before the successful tool result")
			entry := atRegistration.records[0]
			assert.Equal(t, [3]string{loopImageAgent, imagefixture.Provider, imagefixture.Model}, [3]string{entry.AgentID, entry.ProviderID, entry.ModelID})
			assert.Equal(t, row.want, [3]int{entry.PromptTokens, entry.CompletionTokens, entry.Tokens})
			assert.Equal(t, atRegistration.records, f.imageRecords(t, meta.ID), "no second image_call after saving returns")
			f.assertDisk(t, "record.png", picture)
			loopImageAssertResult(t, f, meta.ID, "record", "record.png", true)
		})
	}
}

type imageRecordingSnapshot struct {
	records []session.TranscriptEntry
	err     error
}

type imageRecordingMediaStore struct {
	*media.FileMediaStore
	atStore func()
}

func (s *imageRecordingMediaStore) Store(path string, meta media.MediaMeta, scope string) (string, error) {
	if filepath.Base(path) == "record.png" {
		s.atStore()
	}
	return s.FileMediaStore.Store(path, meta, scope)
}

func imageRecordingSession(t *testing.T, f *loopImageFixture) *session.UnifiedMeta {
	t.Helper()
	meta, err := f.store.NewSession(session.SessionTypeChat, loopImageChat, loopImageAgent)
	require.NoError(t, err)
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, f.store.SetMeta(meta.ID, session.MetaPatch{WorkspaceID: &ws}))
	return meta
}

func imageRecordingRunTurn(t *testing.T, f *loopImageFixture, sid string, meter *roomCostMeter) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), loopImageWait)
	defer cancel()
	_, err := f.loop.runAgentLoop(ctx, f.tool, processOptions{
		SessionKey: sid, Channel: loopImageChat, ChatID: sid, UserMessage: "Make the requested picture.",
		DefaultResponse: defaultResponse, TranscriptSessionID: sid, TranscriptStore: f.store, roomCost: meter,
	})
	require.NoError(t, err)
}

func TestA2CreateImageRecordingWriteFailureStillSavesAndShowsPicture(t *testing.T) {
	picture := imagefixture.Picture(t, color.NRGBA{G: 165, A: 255})
	hold := newLoopImageHeldAnswer()
	defer hold.gate.unblock()
	server := loopImageProvider(t, func(req imagefixture.Request) imagefixture.Reply {
		if req.Fields["prompt"] == "archive-fault" {
			return hold.reply(picture)
		}
		return loopImageReply(picture)
	})
	f := newLoopImageFixture(t, loopImageStep(loopImageCall("control", "control", "control.png")), loopImageTerminal(),
		loopImageStep(loopImageCall("archive-fault", "archive-fault", "archive-fault.png")), loopImageTerminal())
	loopImageControl(t, f, server, picture)
	readLog := captureLogFile(t, logger.INFO)
	var archive, moved, obstruction string
	restored := make(chan error, 1)
	require.NoError(t, f.loop.MountHook(NamedHook("fixture-restore-real-archive", loopImageToolGate{
		after: func(_ context.Context, call *ToolResultHookResponse) {
			if call.Tool != "create_image" {
				return
			}
			if err := os.Rename(archive, obstruction); err != nil {
				restored <- err
				return
			}
			restored <- os.Rename(moved, archive)
		},
	})))
	sid, turn := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, hold.flushed, "provider answer held before recording"))
	archive = filepath.Join(f.store.BaseDir(), sid, "transcript.jsonl")
	moved, obstruction = archive+".fixture-preserved", archive+".fixture-obstruction"
	require.FileExists(t, archive, "premise: this fixture uses the real live archive")
	// The recorder alone must meet the obstruction, not an earlier write that
	// is still waiting for its confirmation.
	savedCtx, savedCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer savedCancel()
	require.NoError(t, f.store.WaitSaved(savedCtx, sid), "premise: the earlier writes are confirmed")
	require.NoError(t, os.Rename(archive, moved))
	require.NoError(t, os.Mkdir(archive, 0o700), "the recorder alone encounters a directory at its append target")
	hold.gate.unblock()
	require.False(t, loopImageAwait(t, hold.exited, "full valid answer"))
	require.NoError(t, loopImageAwait(t, restored, "archive restored before result persistence"))
	require.NoError(t, loopImageAwait(t, turn, "picture survives recorder write failure"))
	assertLoopImageRequests(t, server, "control", "archive-fault")
	var warnings []string
	for line := range strings.SplitSeq(strings.TrimSpace(readLog()), "\n") {
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record), "read the structured warning log")
		if record["message"] == "the picture was not counted" {
			assert.Equal(t, "warn", record["level"], "the count failure is a warning")
			assert.Equal(t, "create_image", record["component"], "the picture tool reports the failure")
			id, ok := record["call_id"].(string)
			require.True(t, ok, "the warning carries a call ID")
			warnings = append(warnings, id)
		}
	}
	assert.Equal(t, []string{"archive-fault"}, warnings, "exactly one warning for the failed count")
	f.assertCount(t, sid, 0)
	f.assertDisk(t, "archive-fault.png", picture)
	loopImageAssertResult(t, f, sid, "archive-fault", "archive-fault.png", true)
	published := f.mediaFor(t, sid)
	require.Len(t, published, 1)
	f.assertHandedOver(t, published[0], "archive-fault", "archive-fault.png", picture)
}

func TestA2CreateImageRecordsOnlyOneInvisiblePictureAndIgnoresEightMegabyteField(t *testing.T) {
	const marker = "picture-provider-extra-must-be-discarded"
	picture := imagefixture.Picture(t, color.NRGBA{B: 149, A: 255})
	allowed := imagefixture.Answer(picture, loopImageUsage)
	// S-25 / T-19: 8 MiB of syntactically valid text in an unrelated top-level field.
	const extraSize = 8 << 20
	large := marker + strings.Repeat("q", extraSize-len(marker))
	envelope := fmt.Appendf(append([]byte(nil), allowed[:len(allowed)-1]...), `,"ignored_provider_field":%q}`, large)
	server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply {
		return imagefixture.Reply{Status: http.StatusOK, Body: envelope}
	})
	readLog := captureLogFile(t, logger.INFO)
	f := newLoopImageFixture(t, loopImageStep(loopImageCall("large-extra", "large-extra", "extra.png")), loopImageTerminal())
	sid, turn := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, turn, "valid picture beside large unrelated field"))
	assertLoopImageRequests(t, server, "large-extra")
	f.assertDisk(t, "extra.png", picture)
	f.assertCount(t, sid, 1)
	loopImageAssertResult(t, f, sid, "large-extra", "extra.png", true)
	contents, err := f.store.ReadTranscript(sid)
	require.NoError(t, err)
	visible, err := json.Marshal(contents)
	require.NoError(t, err)
	chatRequests, err := json.Marshal(f.provider.Requests())
	require.NoError(t, err)
	archive, err := os.ReadFile(filepath.Join(f.store.BaseDir(), sid, "transcript.jsonl"))
	require.NoError(t, err)
	logs := readLog()
	for _, carrier := range []struct{ name, text, control string }{
		{"raw archive", string(archive), `"type":"image_call"`},
		{"visible transcript", string(visible), "Saved as images/extra.png."},
		{"chat model", string(chatRequests), "Saved as images/extra.png."},
		{"log", logs, "picture request written out"},
		{"live", f.liveEnd(t, sid, "large-extra").Result, "Saved as images/extra.png."},
	} {
		assert.Contains(t, carrier.text, carrier.control, "%s contains a positive control from the same real call", carrier.name)
		assert.NotContains(t, carrier.text, marker, carrier.name)
		assert.NotContains(t, carrier.text, "ignored_provider_field", carrier.name)
	}
	assert.NotContains(t, string(visible), `"type":"image_call"`, "ordinary chat reading omits recorder entries, even though the archive stored one")
	assert.NotContains(t, string(chatRequests), `"type":"image_call"`, "the recorder does not create a model message")
}
