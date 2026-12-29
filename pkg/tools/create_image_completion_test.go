package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	fixture "github.com/elicify-ai/omnipus/tests/l1_red/protectedfixture"
)

// FR-22, T-25, Created picture #3 and #6: exercise the tool after the Caller
// has returned successfully, so a transport error cannot satisfy this test.
func TestA1CreateImageChecksOutputPixelProductBeforeSaving(t *testing.T) {
	for _, tc := range []struct {
		w, h    int
		allowed bool
	}{
		{4095, 4096, true}, {4096, 4096, true}, {4097, 4096, false}, {8192, 2048, true},
	} {
		t.Run(fmt.Sprintf("%dx%d", tc.w, tc.h), func(t *testing.T) {
			a := a1NewRig(t)
			a.output = a1PNG(t, tc.w, tc.h)
			res := a.run(a.args())
			a.request(a1WantRequest("square", "medium"))
			if !tc.allowed {
				a1Failure(t, res, "other", a1NotUsable, a1After)
				a.noSavedFile()
				if len(a.records) != 0 {
					t.Fatal("over-cap answer was counted")
				}
				return
			}
			text := "Saved as images/red-boat.png."
			if tc.w == 8192 {
				text += "\nThe picture is 8192 × 2048, not square."
			}
			a.success(res, "images/red-boat.png", "", text)
			a.record(a.usage)
		})
	}
}

func TestA1CreateImageRefusesUnusableCompleteAnswersWithoutSavingOrCounting(t *testing.T) {
	pngData := a1PNG(t, 1, 1)
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"empty", nil}, {"text", []byte("not a picture")}, {"gif", a1GIF(t)},
		{"half PNG", pngData[:len(pngData)/2]}, {"same PNG complete", pngData},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := a1NewRig(t)
			a.output = tc.data
			res := a.run(a.args())
			a.request(a1WantRequest("square", "medium"))
			if tc.name == "same PNG complete" {
				a.success(res, "images/red-boat.png", "", "Saved as images/red-boat.png.")
				a.record(a.usage)
				return
			}
			a1Failure(t, res, "other", a1NotUsable, a1After)
			a.noSavedFile()
			if len(a.records) != 0 {
				t.Fatal("unusable answer counted")
			}
		})
	}
}

// FR-13, S-48 and T-23: 5 percent of the longer side, inclusive. Use both
// orientations, a default square and samples exactly at and above the edge.
func TestA1CreateImageExplainsOnlyActualShapeMismatches(t *testing.T) {
	for _, tc := range []struct {
		w, h        int
		asked, note string
	}{
		{1536, 1024, "", "The picture is 1536 × 1024, not square."},
		{1536, 1024, "landscape", ""},
		{1536, 1024, "portrait", "The picture is 1536 × 1024, not portrait."},
		{1024, 1536, "portrait", ""},
		{1024, 1536, "landscape", "The picture is 1024 × 1536, not landscape."},
		{1000, 951, "square", ""}, {1000, 950, "square", ""},
		{950, 1000, "square", ""}, {1000, 949, "square", "The picture is 1000 × 949, not square."},
		{1000, 940, "square", "The picture is 1000 × 940, not square."},
		{950, 1000, "portrait", "The picture is 950 × 1000, not portrait."},
	} {
		t.Run(fmt.Sprintf("%dx%d asked %s", tc.w, tc.h, tc.asked), func(t *testing.T) {
			a := a1NewRig(t)
			a.output = a1PNG(t, tc.w, tc.h)
			args := a.args()
			shape := "square"
			if tc.asked != "" {
				args["shape"] = tc.asked
				shape = tc.asked
			}
			text := "Saved as images/red-boat.png."
			if tc.note != "" {
				text += "\n" + tc.note
			}
			a.success(a.run(args), "images/red-boat.png", "", text)
			a.request(a1WantRequest(shape, "medium"))
		})
	}
}

// FR-13, FR-20, FR-23: all three optional notes can apply at
// once. The agent sees the exact ordered lines, never a delivery claim.
func TestA1CreateImageOrdersTheSavedTypeShapeAndLibraryLines(t *testing.T) {
	f := fixture.New(t)
	ctx := WithTurnWorkspaceDir(WithAgentID(context.Background(), "self"), f.AgentHome)
	a := a1RigFor(t, f, ctx)
	a.output = a1JPEG(t, 1536, 1024)
	const expected = "Saved as images/red-boat.jpg.\nThe provider sent a JPEG, so the file ends in .jpg.\nThe picture is 1536 × 1024, not square.\n" + a1OutsideLibrary
	a.success(a.run(a.args()), "images/red-boat.jpg", "JPEG", expected)
	a.request(a1WantRequest("square", "medium"))
}

// "How CreateImageResult travels": web chat still omits the link if the
// picture is saved outside a Library.
func TestA1CreateImageOmitsLibraryLinkOutsideLibrary(t *testing.T) {
	f := fixture.New(t)
	ctx := WithTurnWorkspaceDir(WithAgentID(context.Background(), "self"), f.AgentHome)
	a := a1RigFor(t, f, WithToolContext(ctx, "webchat", "private-picture-chat"))
	res := a.run(a.args())
	a.success(res, "images/red-boat.png", "", "Saved as images/red-boat.png.\n"+a1OutsideLibrary)
	if res.CreatedPicture.LibraryRef != nil {
		t.Fatalf("a file in the agent's own folder must not have a Library address: %+v", res.CreatedPicture.LibraryRef)
	}
}

// FR-23, T-29: the active turn directory and Library win, not the agent's
// own folder or the workspace it used before the move.
func TestA1CreateImageSavesInTheActiveTurnFolderAndUsesItsLibrary(t *testing.T) {
	for _, place := range []string{"workspace", "no workspace", "moved to beta"} {
		t.Run(place, func(t *testing.T) {
			f := fixture.New(t)
			ctx := WithAgentID(context.Background(), "self")
			work := f.AgentHome
			var wantRef *generated.LibraryRef
			path := "images/red-boat.png"
			switch place {
			case "workspace":
				work = seedGrepWorkspace(t, f.Home, "alpha", "self")
				ctx = WithWorkspaceID(ctx, "alpha")
				wantRef = &generated.LibraryRef{Path: path, WorkspaceId: "alpha"}
			case "moved to beta":
				seedGrepWorkspace(t, f.Home, "alpha", "self")
				work = seedGrepWorkspace(t, f.Home, "beta", "self")
				ctx = WithWorkspaceID(ctx, "beta")
				wantRef = &generated.LibraryRef{Path: path, WorkspaceId: "beta"}
			}
			a := a1RigFor(t, f, WithTurnWorkspaceDir(ctx, work))
			text := "Saved as images/red-boat.png."
			if wantRef == nil {
				text += "\n" + a1OutsideLibrary
			}
			res := a.run(a.args())
			a.success(res, path, "", text)
			if got := res.CreatedPicture.LibraryRef; !reflect.DeepEqual(got, wantRef) {
				t.Fatalf("Library ref=%+v want %+v", got, wantRef)
			}
			if len(res.Media) != 0 {
				t.Fatalf("registered media without store or chat: %v", res.Media)
			}
			for _, other := range []string{f.AgentHome, f.Work} {
				if other != work {
					if _, err := os.Stat(filepath.Join(other, filepath.FromSlash(path))); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("picture appeared in inactive folder %s: %v", other, err)
					}
				}
			}
		})
	}
}

// FR-36–37, S-20/S-21: the Caller marks the complete-answer boundary;
// accounting and saving see a live finish context only after that boundary.
func TestA1CreateImageStopBeforeAnswerDoesNotSaveAndAfterAnswerDoes(t *testing.T) {
	for _, complete := range []bool{false, true} {
		t.Run(fmt.Sprintf("complete=%t", complete), func(t *testing.T) {
			a := a1NewRig(t)
			ctx, stop := context.WithCancel(a.ctx)
			t.Cleanup(stop)
			a.ctx = ctx
			before := a.reply
			a.reply = func(ctx context.Context) (images.Result, error) {
				if !complete {
					stop()
					return images.Result{}, fmt.Errorf("scripted stop: %w", ctx.Err())
				}
				result, err := before(ctx)
				stop()
				return result, err
			}
			a.onRecord = func(ctx context.Context, _ ImageCall) error {
				if ctx.Err() != nil {
					t.Errorf("finish context inherited Stop: %v", ctx.Err())
				}
				if ToolCallID(ctx) != a1CallID {
					t.Errorf("finish context lost call id %q", ToolCallID(ctx))
				}
				a.noSavedFile()
				return nil
			}
			res := a.run(a.args())
			a.request(a1WantRequest("square", "medium"))
			if complete {
				a.success(res, "images/red-boat.png", "", "Saved as images/red-boat.png.")
				a.record(a.usage)
				return
			}
			var failure *ImageFailure
			if !res.IsError || !errors.Is(res.Err, context.Canceled) || errors.As(res.Err, &failure) || res.CreatedPicture != nil || len(res.Media) != 0 || len(a.records) != 0 {
				t.Fatalf("Stop must be an uncounted cancellation with no picture or media: %v, error=%t", res.Err, res.IsError)
			}
			a.noSavedFile()
		})
	}
}

// FR-38–39, T-28/T-45: record before saving; save can fail without undoing
// the record or touching the pre-existing files. No simulated product code.
func TestA1CreateImageCountsBeforeSavingAndKeepsCountOnSaveFailure(t *testing.T) {
	a := a1NewRig(t)
	folder := a.outputDir()
	parked := filepath.Join(a.workDir(), "saved-neighbours")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	a1Write(t, filepath.Join(folder, "red-boat.png"), []byte("original"))
	a1Write(t, filepath.Join(folder, "neighbour.png"), []byte("unchanged"))
	a.onRecord = func(_ context.Context, _ ImageCall) error {
		a1Entries(t, folder, "neighbour.png", "red-boat.png")
		if err := os.Rename(folder, parked); err != nil {
			t.Fatal(err)
		}
		a1Write(t, folder, []byte("new obstruction"))
		return nil
	}
	a1Failure(t, a.run(a.args()), "other", a1NotSaved, a1After)
	a.record(a.usage)
	a1File(t, folder, []byte("new obstruction"))
	a1Entries(t, parked, "neighbour.png", "red-boat.png")
	a1File(t, filepath.Join(parked, "red-boat.png"), []byte("original"))
	a1File(t, filepath.Join(parked, "neighbour.png"), []byte("unchanged"))
}

// FR-37, FR-39: a record error or cooperative deadline
// expiry does not prevent saving. The test watchdog is not the finish limit.
func TestA1CreateImageSavesAfterRecordErrorOrFinishDeadline(t *testing.T) {
	for _, hang := range []bool{false, true} {
		t.Run(fmt.Sprintf("hang=%t", hang), func(t *testing.T) {
			a := a1NewRig(t)
			a.deps.FinishLimit = 40 * time.Millisecond
			const marker = "a1 injected record failure"
			path := a1Log(t)
			var reachedDeadline bool
			a.onRecord = func(ctx context.Context, _ ImageCall) error {
				a.noSavedFile()
				if !hang {
					return errors.New(marker)
				}
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > a.deps.FinishLimit {
					t.Errorf("Record must receive the finish deadline; got %v exists=%t", deadline, ok)
				}
				watchdog := time.NewTimer(2 * time.Second)
				defer watchdog.Stop()
				select {
				case <-ctx.Done():
					reachedDeadline = errors.Is(ctx.Err(), context.DeadlineExceeded)
					return ctx.Err()
				case <-watchdog.C:
					t.Error("Record did not observe FinishLimit")
					return errors.New("test watchdog expired")
				}
			}
			a.success(a.run(a.args()), "images/red-boat.png", "", "Saved as images/red-boat.png.")
			a.record(a.usage)
			if hang && !reachedDeadline {
				t.Fatal("accounting did not end at its finish deadline")
			}
			if !hang {
				a1OneLogLine(t, path, a1CallID, marker)
			}
		})
	}
}

// FR-17, FR-39: absent numbers stay absent at the
// accounting seam, including when a different number was reported as zero.
func TestA1CreateImageRecordsOnlyUsageNumbersReportedByCaller(t *testing.T) {
	zero, input, output, total := 0, 7, 9, 16
	for _, tc := range []struct {
		name  string
		usage images.Usage
	}{
		{"none", images.Usage{}},
		{"reported zero with others absent", images.Usage{Input: &zero}},
		{"parts without a total", images.Usage{Input: &input, Output: &output}},
		{"only total", images.Usage{Total: &total}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := a1NewRig(t)
			a.usage = tc.usage
			a.success(a.run(a.args()), "images/red-boat.png", "", "Saved as images/red-boat.png.")
			a.record(tc.usage)
		})
	}
}

// FR-29: the tool keeps the live result in process. The agent loop owns the
// wire result, so the tool does not append another JSON line.
func TestA1CreateImageDoesNotSerializeTheInternalCreatedPictureField(t *testing.T) {
	a := a1NewRig(t)
	res := a.run(a.args())
	const text = "Saved as images/red-boat.png."
	a.success(res, "images/red-boat.png", "", text)
	data, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	for name := range fields {
		switch strings.ToLower(strings.ReplaceAll(name, "_", "")) {
		case "createdpicture", "path", "shown", "libraryref", "savedas":
			t.Errorf("internal field leaked as %q", name)
		}
	}
	var got string
	if err := json.Unmarshal(fields["for_llm"], &got); err != nil || got != text {
		t.Fatalf("ForLLM serialized as %q, %v; want %q", got, err, text)
	}
}

func a1Log(t *testing.T) string {
	t.Helper()
	old := logger.GetLevel()
	logger.SetLevel(logger.DEBUG)
	t.Cleanup(func() { logger.SetLevel(old) })
	path := filepath.Join(t.TempDir(), "picture.log")
	if err := logger.EnableFileLogging(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(logger.DisableFileLogging)
	return path
}

func a1OneLogLine(t *testing.T, path string, markers ...string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n := 0
	s := bufio.NewScanner(f)
	for s.Scan() {
		found := true
		for _, marker := range markers {
			found = found && strings.Contains(s.Text(), marker)
		}
		if found {
			n++
		}
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("%d log lines for %q, want one", n, markers)
	}
}

type a1FailMedia struct {
	*media.FileMediaStore
	stores   int
	pins     int
	pinFails bool
	err      error
}

func (s *a1FailMedia) Store(_ string, _ media.MediaMeta, _ string) (string, error) {
	s.stores++
	return "", s.err
}
func (s *a1FailMedia) RefByPath(path string) (string, bool) {
	if s.pinFails {
		return "media://fixture-pinned", true
	}
	return s.FileMediaStore.RefByPath(path)
}
func (s *a1FailMedia) PinRef(_ string, _ string) error { s.pins++; return s.err }

// FR-29–30, S-22: the common registration helper must preserve
// the creator's source, and register/pin errors must not become save errors.
func TestA1CreateImageRegistersItsOwnMediaAndKeepsSuccessOnMediaFailure(t *testing.T) {
	for _, outcome := range []string{"registered", "register failed", "pin failed", "no channel", "no chat"} {
		t.Run(outcome, func(t *testing.T) {
			a := a1NewRig(t)
			store := media.NewFileMediaStore()
			t.Cleanup(store.Stop)
			a.deps.MediaStore = store
			channel, chat := "webchat", "a1-chat"
			if outcome == "no channel" {
				channel = ""
			}
			if outcome == "no chat" {
				chat = ""
			}
			a.ctx = WithToolContext(a.ctx, channel, chat)
			const marker = "fixture-media-operation-failed"
			var failed *a1FailMedia
			var logPath string
			if outcome == "register failed" || outcome == "pin failed" {
				failed = &a1FailMedia{FileMediaStore: store, pinFails: outcome == "pin failed", err: errors.New(marker)}
				a.deps.MediaStore = failed
				logPath = a1Log(t)
			}
			res := a.run(a.args())
			wantText := "Saved as images/red-boat.png."
			if channel == "webchat" {
				// The save is in alpha's Library even if there is no chat ID
				// or media registration fails.
				wantText += "\nlink: omnipus://file/alpha/images/red-boat.png"
			}
			a.success(res, "images/red-boat.png", "", wantText)
			a.record(a.usage)
			if outcome != "registered" {
				if len(res.Media) != 0 {
					t.Fatalf("unexpected attached media: %v", res.Media)
				}
				if failed != nil {
					if (failed.pinFails && (failed.pins != 1 || failed.stores != 0)) || (!failed.pinFails && (failed.pins != 0 || failed.stores != 1)) {
						t.Fatalf("failed media operation counts: stores=%d pins=%d", failed.stores, failed.pins)
					}
					a1OneLogLine(t, logPath, marker)
				}
				return
			}
			if len(res.Media) != 1 {
				t.Fatalf("Media=%v, want one reference", res.Media)
			}
			path, meta, err := store.ResolveWithMeta(res.Media[0])
			if err != nil || path != filepath.Join(a.outputDir(), "red-boat.png") || meta.Source != "tool:create_image" || meta.ContentType != "image/png" || meta.Filename != "red-boat.png" {
				t.Fatalf("media resolves to %q, %+v, %v; want saved PNG with source tool:create_image", path, meta, err)
			}
			a1File(t, path, a.output)
		})
	}
}
