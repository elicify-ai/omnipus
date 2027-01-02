package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// FR-19, T-22: starting pictures leave the workspace under send_file's
// rules. A mount admitted for local reads is not an allowed send target
// in a read-confined turn.
func TestA1CreateImageRefusesMountedStartInReadConfinedTurn(t *testing.T) {
	base := a1NewRig(t)
	mount := t.TempDir()
	if _, _, err := workspace.CreateMount(base.layout.Home, "alpha", "review-inputs", mount); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(mount, "starting.png")
	a1Write(t, path, base.output)

	t.Run("confined", func(t *testing.T) {
		a := a1RigFor(t, base.layout, WithReadConfined(base.ctx, true))
		args := a.args()
		args["images"] = []any{path}
		res := a.run(args)
		a.noSend(0, 0)
		a1Permission(t, res, "")
		if !errors.Is(res.Err, ErrOutsideScope) || !strings.Contains(res.ForLLM, "read-confined turn") {
			t.Fatalf("mounted starting picture must be refused for read confinement; got %v, %q", res.Err, res.ForLLM)
		}
		a.noSavedFile()
	})
	t.Run("normal", func(t *testing.T) {
		a := a1RigFor(t, base.layout, base.ctx)
		args := a.args()
		args["images"] = []any{path}
		// Use a separate output name so a confined call that wrongly saves
		// cannot affect the normal control's filename.
		args["name"] = "normal.png"
		a.success(a.run(args), "images/normal.png", "", "Saved as images/normal.png.")
		a.request(a1WantRequest("square", "medium", images.Input{Data: base.output, MIMEType: "image/png"}))
	})
}

// FR-19, T-22: an in-place, same-size rewrite must fail the recheck.
func TestA1CreateImageRefusesInPlaceRewriteWithNewModTime(t *testing.T) {
	a := a1NewRig(t)
	const name = "starting.png"
	path := filepath.Join(a.workDir(), name)
	a1Write(t, path, append(a1PNG(t, 1, 1), 'a'))
	stamp := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	tool := NewCreateImageTool(a.deps)
	checked, refusal := tool.checkStartingPictures(a.ctx, []string{name})
	if refusal != nil || len(checked) != 1 {
		t.Fatalf("initial check must accept one picture; got %d inputs, refusal %v", len(checked), refusal)
	}

	a1Write(t, path, append(a1PNG(t, 1, 1), 'b'))
	changed := stamp.Add(time.Hour)
	if err := os.Chtimes(path, changed, changed); err != nil {
		t.Fatal(err)
	}
	now, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	before := checked[0].info
	if !os.SameFile(before, now) || before.Size() != now.Size() || !before.ModTime().Equal(stamp) || !now.ModTime().Equal(changed) {
		t.Fatal("fixture must keep identity and size but change modification time")
	}

	got, refusal := tool.readStartingPictures(a.ctx, checked)
	if got != nil || refusal == nil {
		t.Fatalf("same-size rewrite with different mtime: got %d provider-bound inputs, refusal %v; want no inputs and a refusal", len(got), refusal)
	}
	a1Failure(t, refusal, "other", a1Open, a1Before)
	a.noSend(0, 0)
	a.noSavedFile()
}

// FR-21, Names: do not keep the hyphen when character 40 is a word break.
func TestA1CreateImageTrimsHyphenAtDescriptionCut(t *testing.T) {
	a := a1NewRig(t)
	stem := strings.Repeat("a", 39)
	prompt := stem + " boat"
	path := "images/" + stem + ".png"
	res := a.run(map[string]any{"prompt": prompt})
	a.success(res, path, "", "Saved as "+path+".")
	want := a1WantRequest("square", "medium")
	want.Prompt = prompt
	a.request(want)
}

// FR-37: the default finishing budget reaches Record without waiting for it.
func TestA1CreateImageUsesTenSecondDefaultFinishLimit(t *testing.T) {
	a := a1NewRig(t)
	reply := a.reply
	var answeredAt time.Time
	a.reply = func(ctx context.Context) (images.Result, error) {
		answer, err := reply(ctx)
		answeredAt = time.Now()
		return answer, err
	}
	a.onRecord = func(ctx context.Context, _ ImageCall) error {
		recordAt := time.Now()
		deadline, ok := ctx.Deadline()
		const limit = 10 * time.Second
		const tolerance = 250 * time.Millisecond
		if !ok || answeredAt.IsZero() || deadline.Before(answeredAt.Add(limit-tolerance)) || deadline.After(recordAt.Add(limit+tolerance)) {
			t.Errorf("Record deadline exists=%t, started from answer at +%v; want a 10 s budget between provider return and Record (tolerance %s)", ok, deadline.Sub(answeredAt), tolerance)
		}
		return nil
	}
	a.success(a.run(a.args()), "images/red-boat.png", "", "Saved as images/red-boat.png.")
	a.record(a.usage)
}

// FR-21, T-24: 1000 is the last usable collision number, not the first refusal.
func TestA1WriteNewTriesNumberOneThousandBeforeExhaustion(t *testing.T) {
	dir := t.TempDir()
	h := a1FolderHandle(t, dir, ".")
	const base = "boat.png"
	const last = "boat (1000).png"
	occupied := []byte("occupied")
	newBody := []byte("last new picture")
	a1Write(t, filepath.Join(dir, base), occupied)
	for n := 1; n < 1000; n++ {
		a1Write(t, filepath.Join(dir, fmt.Sprintf("boat (%d).png", n)), occupied)
	}
	a1SaveName(t, h, base, last, newBody)
	if name, err := h.WriteNew(base, []byte("must not save")); name != "" || !errors.Is(err, os.ErrExist) {
		t.Fatalf("after (1000) is taken, WriteNew = %q, %v; want an empty name and an exhaustion error", name, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1001 {
		t.Fatalf("exhaustion left %d entries, error %v; want the same 1001 files", len(entries), err)
	}
	a1File(t, filepath.Join(dir, base), occupied)
	a1File(t, filepath.Join(dir, last), newBody)
	for n := 1; n < 1000; n++ {
		a1File(t, filepath.Join(dir, fmt.Sprintf("boat (%d).png", n)), occupied)
	}
}

// FR-21: a long dot-suffix is part of the name, so the number goes last.
func TestA1WriteNewNumbersAfterShorteningLongDotSuffix(t *testing.T) {
	dir := t.TempDir()
	h := a1FolderHandle(t, dir, ".")
	asked := "name." + strings.Repeat("x", 94)
	// The 100-character cap leaves 96 before the four-character number.
	want := "name." + strings.Repeat("x", 91) + " (1)"
	original := []byte("original")
	a1Write(t, filepath.Join(dir, asked), original)
	a1SaveName(t, h, asked, want, []byte("new"))
	a1File(t, filepath.Join(dir, asked), original)
}

// FR-21: when shortening the numbered name exposes a dot or space at
// the end of the stem, that character must not precede the number.
func TestA1WriteNewTrimsDotAndSpaceAtNumberedCut(t *testing.T) {
	for _, tc := range []struct{ label, separator string }{{"space", " "}, {"dot", "."}} {
		t.Run(tc.label, func(t *testing.T) {
			dir := t.TempDir()
			h := a1FolderHandle(t, dir, ".")
			stem := strings.Repeat("a", 91)
			asked := stem + tc.separator + "tail.png"
			original := []byte("original")
			a1Write(t, filepath.Join(dir, asked), original)
			// With eight characters reserved, truncation exposes the separator.
			a1SaveName(t, h, asked, stem+" (1).png", []byte("new"))
			a1File(t, filepath.Join(dir, asked), original)
		})
	}
}

// FR-19, FR-21: an audited project-skill write handle is not an ordinary
// destination, even though it has a root and no registry skill writer.
func TestA1NewFileOperationsRefuseAuditOnlySkillHandle(t *testing.T) {
	mount := realTempDir(t)
	file := writeGateTestSkillFile(t, filepath.Join(mount, ".claude", "skills"), "deploy", "Use when deploying")
	folder := filepath.Dir(file)
	policy := confinedPolicy(t, realTempDir(t))
	policy.AllowedRoots = []string{mount}
	h, err := ResolvePath(context.Background(), policy, "create_image", a1CallID, FSOpWrite, folder)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := h.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if h.root == nil || h.readOnly || h.skillWrite != nil || h.skillsWriteAudit == nil {
		t.Fatal("fixture must provide a rooted, audit-only project-skill write handle")
	}
	if err := h.CheckWritable(); !errors.Is(err, ErrCarveOut) {
		t.Errorf("CheckWritable on an audit-only skill handle returned %v; want ErrCarveOut", err)
	}
	if name, err := h.WriteNew("boat.png", []byte("new")); name != "" || !errors.Is(err, ErrCarveOut) {
		t.Errorf("WriteNew on an audit-only skill handle returned %q, %v; want an empty name and ErrCarveOut", name, err)
	}
	a1Entries(t, folder, filepath.Base(file))
}

// FR-29–30: create_image registers under send_file's exact channel/chat
// scope. Releasing another chat's scope must not remove this chat's ref.
func TestA1CreateImageRegistersMediaInSendFileScopePerChat(t *testing.T) {
	a := a1NewRig(t)
	store := media.NewFileMediaStore()
	t.Cleanup(store.Stop)
	a.deps.MediaStore = store
	const channel, first, second = "webchat", "first-chat", "second-chat"
	save := func(chat, name string) string {
		t.Helper()
		a.ctx = WithToolContext(a.ctx, channel, chat)
		args := a.args()
		args["name"] = name
		res := a.run(args)
		a.success(res, "images/"+name, "", "Saved as images/"+name+".\nlink: omnipus://file/alpha/images/"+name)
		if len(res.Media) != 1 {
			t.Fatalf("chat %q has %d media refs; want one", chat, len(res.Media))
		}
		return res.Media[0]
	}
	firstRef := save(first, "first.png")
	secondRef := save(second, "second.png")
	firstPath := filepath.Join(a.outputDir(), "first.png")
	secondPath := filepath.Join(a.outputDir(), "second.png")
	if got, err := store.Resolve(secondRef); err != nil || got != secondPath {
		t.Fatalf("second chat ref resolves to %q, %v; want %q", got, err, secondPath)
	}
	if err := store.ReleaseAll(media.SentFileScopePrefix + channel + ":" + second); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Resolve(secondRef); !errors.Is(err, media.ErrNotFound) {
		t.Errorf("second chat ref must belong to its own channel:chat scope; still resolves or returned a different error: %v", err)
	}
	if got, err := store.Resolve(firstRef); err != nil || got != firstPath {
		t.Fatalf("second chat scope removed or changed the first chat ref: got %q, %v; want %q", got, err, firstPath)
	}
	if err := store.ReleaseAll(media.SentFileScopePrefix + channel + ":" + first); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Resolve(firstRef); !errors.Is(err, media.ErrNotFound) {
		t.Errorf("first chat ref must belong to its own channel:chat scope; still resolves or returned a different error: %v", err)
	}
	a1File(t, firstPath, a.output)
	a1File(t, secondPath, a.output)
}

// FR-01, FR-19: a blank starting-picture path is not a file preflight error.
func TestA1CreateImageRefusesBlankImagePathBeforeSettings(t *testing.T) {
	a := a1NewRig(t)
	args := a.args()
	args["images"] = []any{"   "}
	res := a.run(args)
	const want = "images must not contain an empty path"
	if !res.IsError || res.ForLLM != want {
		t.Errorf("blank image path must produce the parameter error %q; got error=%t, text=%q", want, res.IsError, res.ForLLM)
	}
	a1OrdinaryRefusal(t, res)
	if a.settingReads != 0 || len(a.factReads) != 0 || len(a.changeReads) != 0 {
		t.Fatalf("blank path reached preflight: settings=%d facts=%d model=%d, want all zero", a.settingReads, len(a.factReads), len(a.changeReads))
	}
	a.noSend(0, 0)
	a.noSavedFile()
}
