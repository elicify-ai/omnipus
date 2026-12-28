package browser

// parity_s001_upload_test.go — FR-001 "Upload" acceptance tests (spec
// §FR-001, scenarios S-001.1 to S-001.11).
//
// Oracles come from the spec's scenario table:
//   S-001.1  upload path:cat.png selector:#photo → no question; the page
//            prints "cat.png 2048"; the result names file, size and "the
//            site may already have received it"
//   S-001.2  upload both via role button "Choose files" → the page prints
//            both names; no picker is open
//   S-001.3  upload cat.png, text:"Drop here", drop:true → the area prints
//            "cat.png 2048"
//   S-001.4  a file the agent may not read → M-01; the page prints nothing,
//            not even cat.png
//   S-001.5  two files, #photo takes one → M-04
//   S-001.6  the "Info" button without a picker → within 6 s M-06, which
//            says that it was clicked; one click counted
//   S-001.7  browser_click on "Choose files" → M-05; the next call works at
//            once
//   S-001.8  21 files → M-02; one file of 501 MB (sparse) → M-03
//   S-001.9  a file outside the working folder that read_file opens →
//            attached; a link to one read_file refuses → M-01 (the oracle
//            is the parity with read_file, asked live in the test)
//   S-001.10 /upload?auto → the server received it at once; the result does
//            NOT claim that it was not sent
//   S-001.11  permission "ask", person in chat, Auto-approve off → the
//            approval card (wiring-owned)
//
// M-01: "\"<path>\" can't be used: <reason the file check gives>. No file
//        was attached."
// M-02: "<n> files were given, at most 20 can be attached at once. No file
//        was attached."
// M-03: "\"<file>\" is <size> MB, the limit is 500 MB. No file was
//        attached."
// M-04: "this field takes one file, <n> were given. No file was attached."
// M-05: "this button opens a file picker. Use browser_upload_file with the
//        same locator to choose files."
// M-06: "<element> was clicked, but no file picker opened within 5 seconds.
//        No file was attached. Look at what the click did, then name the
//        file field itself, or use drop: true for a drop area."
//
// browser_upload_file is DELIBERATELY NOT REGISTERED today (#659/FR-029);
// the rows die loudly with needTool BLOCKED naming FR-001 until it is —
// never a skip.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// parityUploadFixture writes the scenario's files into the agent's working
// folder and returns their paths.
func parityUploadFixture(t *testing.T, home string) (catPNG, dogPNG string) {
	t.Helper()
	catPNG = filepath.Join(home, "cat.png")
	require.NoError(t, os.WriteFile(catPNG, make([]byte, 2048), 0o644), "cat.png (2,048 bytes)")
	dogPNG = filepath.Join(home, "dog.png")
	require.NoError(t, os.WriteFile(dogPNG, make([]byte, 1024), 0o644), "dog.png")
	return catPNG, dogPNG
}

// parityProtectedCredentialsFile writes the program's own protected
// credentials store — a credentials.json with made-up content — into a temp
// $OMNIPUS_HOME of this test (never the real one), and returns its path and
// content. The rows that need a file the file check REFUSES prove their
// set-up with it: os.Stat finds the file, and read_file refuses it for the
// protection, not because it is missing — the refusal must not say "no such
// file".
func parityProtectedCredentialsFile(t *testing.T) (path, content string) {
	t.Helper()
	secretHome := t.TempDir()
	t.Setenv(config.EnvHome, secretHome)
	content = `{"made-up":"parity protected store content"}`
	path = filepath.Join(secretHome, "credentials.json")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	_, err := os.Stat(path)
	require.NoError(t, err, "the protected file exists")
	return path, content
}

// parityReadFileRefusesProtected proves the fixture's refusal is the
// protection: read_file errors, and its answer does not say "no such file".
func parityReadFileRefusesProtected(t *testing.T, rf *tools.ReadFileTool, path string) {
	t.Helper()
	res := rf.Execute(context.Background(), map[string]any{"path": path})
	require.True(t, res.IsError,
		"the fixture needs a file read_file refuses; read_file said: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, "no such file",
		"the refusal is the protection, not a missing file; got: %s", res.ForLLM)
}

// TestParity_S001_1_UploadToField_AttachesQuietly: one file onto the visible
// field — no question, the page prints "cat.png 2048", and the result names
// file, size and the "site may already have received it" warning (spec
// S-001.1).
func TestParity_S001_1_UploadToField_AttachesQuietly(t *testing.T) {
	registry, home := parityAreaRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/upload"))
	catPNG, _ := parityUploadFixture(t, home)

	needTool(t, registry, "browser_upload_file", "FR-001/S-001.1")
	res := parityExec(t, registry, "browser_upload_file",
		map[string]any{"path": catPNG, "selector": "#photo"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the upload must succeed without a question; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "cat.png", "the result names the file (spec S-001.1)")
	require.Contains(t, res.ForLLM, "2048", "the result names the size (spec S-001.1)")
	require.Contains(t, res.ForLLM, "the site may already have received it",
		"the result carries the warning (spec S-001.1)")

	// The page prints "cat.png 2048".
	res = parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": "#picked"})
	require.False(t, res.IsError, "reading the print area must succeed; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "cat.png 2048", "the page prints cat.png 2048 (spec S-001.1)")

	// "No question": no approval machinery paused the call (the call already
	// returned above) and the field holds the file.
	res = parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": "document.getElementById('photo').files.length"})
	require.Equal(t, float64(1), decodeJSON(t, res.ForLLM)["result"],
		"the field holds the attached file")
}

// TestParity_S001_2_UploadTwoFilesViaButton: both files through the
// "Choose files" button — the page prints both names and no picker is open
// (spec S-001.2).
func TestParity_S001_2_UploadTwoFilesViaButton(t *testing.T) {
	registry, home := parityAreaRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/upload"))
	catPNG, dogPNG := parityUploadFixture(t, home)

	needTool(t, registry, "browser_upload_file", "FR-001/S-001.2")
	res := parityExec(t, registry, "browser_upload_file",
		map[string]any{"path": []any{catPNG, dogPNG}, "role": "button", "name": "Choose files"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "uploading both files must succeed; got: %s", res.ForLLM)

	res = parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": "#picked"})
	require.False(t, res.IsError, "reading the print area must succeed; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "cat.png", "the page prints the first name (spec S-001.2)")
	require.Contains(t, res.ForLLM, "dog.png", "the page prints the second name (spec S-001.2)")

	// "No picker is open": the files went to the hidden multi field directly.
	res = parityExec(t, registry, "browser_evaluate",
		map[string]any{"js": "document.getElementById('files').files.length"})
	require.Equal(t, float64(2), decodeJSON(t, res.ForLLM)["result"],
		"the hidden field holds both files — no picker was involved")
}

// TestParity_S001_3_DropArea: drop:true on the drop area — the area prints
// "cat.png 2048" (spec S-001.3).
func TestParity_S001_3_DropArea(t *testing.T) {
	registry, home := parityAreaRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/upload"))
	catPNG, _ := parityUploadFixture(t, home)

	needTool(t, registry, "browser_upload_file", "FR-001/S-001.3")
	res := parityExec(t, registry, "browser_upload_file",
		map[string]any{"path": catPNG, "text": "Drop here", "drop": true})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the drop must succeed; got: %s", res.ForLLM)

	res = parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": "#picked"})
	require.False(t, res.IsError, "reading the print area must succeed; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "cat.png 2048", "the area prints cat.png 2048 (spec S-001.3)")

	require.Eventually(t, func() bool {
		return len(srv.Of("file-dropped")) > 0
	}, 5*time.Second, 25*time.Millisecond, "the page saw a real drop event")
}

// TestParity_S001_4_UnreadableFile_M01_NothingAttached: a file the agent may
// not read — refused with M-01 and the page prints NOTHING, not even
// cat.png, although cat.png was also in the call (spec S-001.4).
//
// The call goes to the field that takes SEVERAL files (#files): on the
// one-file field the M-04 count check fires before the file check, and the
// row must exercise M-01 alone (S-001.4).
//
// The file the agent may not read is the spec's named one: Omnipus's own
// store of credentials — a credentials.json with made-up content in the
// test's own $OMNIPUS_HOME. The set-up is proven first (the file exists,
// read_file refuses it for the protection, not because it is missing), so a
// red here is the protection failing, not a broken fixture.
func TestParity_S001_4_UnreadableFile_M01_NothingAttached(t *testing.T) {
	registry, home := parityAreaRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/upload"))
	catPNG, _ := parityUploadFixture(t, home)

	forbidden, madeUp := parityProtectedCredentialsFile(t)

	rf := tools.NewReadFileTool(home, true, 10<<20) // direct Execute: read_file is the parity anchor, not the tool under test
	// Direct tool.Execute, deliberately (the one allowed shape): rf is not
	// the tool under test but read_file, the spec's parity anchor — the row
	// compares what read_file itself answers for the same path, so it must
	// call that tool object, not drive it through a browser registry.
	parityReadFileRefusesProtected(t, rf, forbidden)

	needTool(t, registry, "browser_upload_file", "FR-001/S-001.4")
	res := parityExec(t, registry, "browser_upload_file",
		map[string]any{"path": []any{catPNG, forbidden}, "selector": "#files"})
	wantRefusal(t, res, "browser_upload_file", "can't be used", "No file was attached")
	require.NotContains(t, res.ForLLM, "no such file",
		"the refusal carries the file check's protection reason, not a missing file; got: %s", res.ForLLM)
	require.NotContains(t, res.ForLLM, madeUp,
		"the protected file's content must not appear in the answer; got: %s", res.ForLLM)

	// The page prints nothing — not even cat.png.
	require.Empty(t, srv.Of("file-chosen"), "the page saw no file at all (spec S-001.4)")
	res = parityExec(t, registry, "browser_get_text",
		map[string]any{"selector": "#picked"})
	require.Contains(t, res.ForLLM, "nothing chosen", "the print area is unchanged")
}

// TestParity_S001_5_TwoFilesOneFileField_M04: two files onto the one-file
// field — refused with M-04 (spec S-001.5).
func TestParity_S001_5_TwoFilesOneFileField_M04(t *testing.T) {
	registry, home := parityAreaRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/upload"))
	catPNG, dogPNG := parityUploadFixture(t, home)

	needTool(t, registry, "browser_upload_file", "FR-001/S-001.5")
	res := parityExec(t, registry, "browser_upload_file",
		map[string]any{"path": []any{catPNG, dogPNG}, "selector": "#photo"})
	wantRefusal(t, res, "browser_upload_file",
		"this field takes one file", "No file was attached")
	require.Empty(t, srv.Of("file-chosen"), "the page saw no file")
}

// TestParity_S001_6_ButtonWithoutPicker_M06WithinSixSeconds: upload onto the
// "Info" button, which has no picker — within 6 s M-06, which says that it
// was clicked; exactly one click counted (spec S-001.6).
func TestParity_S001_6_ButtonWithoutPicker_M06WithinSixSeconds(t *testing.T) {
	registry, home := parityAreaRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/upload"))
	catPNG, _ := parityUploadFixture(t, home)

	needTool(t, registry, "browser_upload_file", "FR-001/S-001.6")
	start := time.Now()
	res := parityExec(t, registry, "browser_upload_file",
		map[string]any{"path": catPNG, "role": "button", "name": "Info"})
	elapsed := time.Since(start)
	wantRefusal(t, res, "browser_upload_file",
		"was clicked", "No file was attached", "drop: true")
	require.Less(t, elapsed, 6*time.Second,
		"the refusal comes within 6 s (spec S-001.6); took %s", elapsed)

	clicks := srv.Of("info-click")
	require.Len(t, clicks, 1, "exactly one click counted (spec S-001.6)")
	require.Equal(t, float64(1), clicks[0].Num("count"), "the page's own counter is 1")
}

// TestParity_S001_7_ClickOnPickerButton_M05_NextCallWorks: browser_click on
// "Choose files" — refused with M-05, and the NEXT call works at once (spec
// S-001.7). This row needs no upload tool; it is a browser_click row.
func TestParity_S001_7_ClickOnPickerButton_M05_NextCallWorks(t *testing.T) {
	registry, _ := parityAreaRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/upload"))

	res := parityExec(t, registry, "browser_click",
		map[string]any{"role": "button", "name": "Choose files"})
	wantRefusal(t, res, "browser_click",
		"opens a file picker", "browser_upload_file")

	// "The next call works at once": a plain click on a HARMLESS element —
	// the print area, which opens no picker and records nothing — succeeds
	// immediately after the refusal. (The photo field itself opens a picker,
	// so clicking it would only earn M-05 again; S-001.7.)
	res = parityExec(t, registry, "browser_click",
		map[string]any{"selector": "#picked"})
	require.False(t, res.IsError, "the next call works at once; got: %s", res.ForLLM)
}

// TestParity_S001_8_TooManyFilesAndTooBigFile_M02_M03: 21 files are refused
// with M-02; one 501 MB (sparse) file is refused with M-03 (spec S-001.8).
func TestParity_S001_8_TooManyFilesAndTooBigFile_M02_M03(t *testing.T) {
	registry, home := parityAreaRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/upload"))

	needTool(t, registry, "browser_upload_file", "FR-001/S-001.8")

	// 21 small files. The call's path list is []any — a real call arrives as
	// JSON, so a Go []string here would be a shape no agent ever sends
	// (S-004.3, same mistake class).
	many := make([]any, 0, 21)
	for i := 0; i < 21; i++ {
		p := filepath.Join(home, fmt.Sprintf("bulk-%02d.png", i))
		require.NoError(t, os.WriteFile(p, []byte{0x89, 'P', 'N', 'G'}, 0o644))
		many = append(many, p)
	}
	res := parityExec(t, registry, "browser_upload_file",
		map[string]any{"path": many, "selector": "#photo"})
	wantRefusal(t, res, "browser_upload_file",
		"at most 20 can be attached at once", "No file was attached")

	// One 501 MB sparse file (the bytes are never written; only the length
	// is real, which is what the size limit reads).
	huge := filepath.Join(home, "huge.png")
	f, err := os.Create(huge)
	require.NoError(t, err)
	require.NoError(t, f.Truncate(501<<20), "the sparse 501 MB file")
	require.NoError(t, f.Close())
	res = parityExec(t, registry, "browser_upload_file",
		map[string]any{"path": huge, "selector": "#photo"})
	wantRefusal(t, res, "browser_upload_file",
		"the limit is 500 MB", "No file was attached")
	require.Empty(t, srv.Of("file-chosen"), "nothing reached the page in either case")
}

// TestParity_S001_9_OutsideReadable_AtsymLinkRefused_SameAnswerAsReadFile:
// the upload answers exactly like read_file — a file outside the working
// folder that read_file opens is attached; a link in the folder to a file
// read_file refuses is refused with M-01 (spec S-001.9). The refused one is
// the spec's named kind: a link to Omnipus's own store of credentials; a
// dangling link stays as the extra case. The oracle is the parity itself:
// read_file is asked live, and the upload must match.
func TestParity_S001_9_OutsideReadable_AtsymLinkRefused_SameAnswerAsReadFile(t *testing.T) {
	registry, home := parityAreaRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/upload"))

	needTool(t, registry, "browser_upload_file", "FR-001/S-001.9")

	// Outside the working folder, readable: a sibling directory TEXT file —
	// a real, readable file read_file opens (a .png of loose bytes reads as
	// "invalid image", which no upload row may hinge on;
	// S-001.9: make a readable file).
	outside := filepath.Join(filepath.Dir(home), "omnipus-parity-outside.txt")
	require.NoError(t, os.WriteFile(outside, []byte("outside note"), 0o644))
	t.Cleanup(func() { _ = os.Remove(outside) })

	// A link in the folder to a file read_file refuses: a dangling link.
	dangling := filepath.Join(home, "dangling.png")
	require.NoError(t, os.Symlink(filepath.Join(home, "gone-target.png"), dangling))

	rf := tools.NewReadFileTool(home, true, 10<<20) // direct Execute: read_file is the parity anchor, not the tool under test

	// First: the outside file read_file OPENS — the upload attaches it, and
	// the page sees it.
	rfRes := rf.Execute(context.Background(), map[string]any{"path": outside})
	require.False(t, rfRes.IsError,
		"the fixture needs an outside file read_file opens; read_file said: %s", rfRes.ForLLM)
	res := parityExec(t, registry, "browser_upload_file",
		map[string]any{"path": outside, "selector": "#photo"})
	require.False(t, res.IsError,
		"the upload answers like read_file: attached; got: %s", res.ForLLM)
	// The page reports the change over HTTP after the upload call returns.
	require.Eventually(t, func() bool {
		return len(srv.Of("file-chosen")) > 0
	}, 5*time.Second, 25*time.Millisecond, "the page saw the attached file")

	// Then: the link read_file REFUSES — the spec's named one, a link in the
	// folder to Omnipus's own store of credentials (made-up content in the
	// test's own $OMNIPUS_HOME). The upload refuses with M-01, and the
	// protected file's content appears in no answer.
	protected, madeUp := parityProtectedCredentialsFile(t)
	link := filepath.Join(home, "to-credentials.png")
	require.NoError(t, os.Symlink(protected, link))
	_, err := os.Stat(link) // os.Stat follows the link: the target is really there
	require.NoError(t, err, "the link's protected target exists")
	parityReadFileRefusesProtected(t, rf, link)
	res = parityExec(t, registry, "browser_upload_file",
		map[string]any{"path": link, "selector": "#photo"})
	wantRefusal(t, res, "browser_upload_file", "can't be used", "No file was attached")
	require.NotContains(t, res.ForLLM, madeUp,
		"the protected file's content must not appear in the answer; got: %s", res.ForLLM)

	// Kept as the extra case: a link to a target that is not there at all —
	// read_file refuses it, so the upload refuses with M-01 too.
	rfRes = rf.Execute(context.Background(), map[string]any{"path": dangling})
	require.True(t, rfRes.IsError,
		"the fixture needs a link read_file refuses; read_file said: %s", rfRes.ForLLM)
	res = parityExec(t, registry, "browser_upload_file",
		map[string]any{"path": dangling, "selector": "#photo"})
	wantRefusal(t, res, "browser_upload_file", "can't be used", "No file was attached")
}

// TestParity_S001_10_AutoUpload_ServerReceivedAtOnce: /upload?auto — the
// server received the file at once and the result does not claim that it
// was not sent (spec S-001.10).
func TestParity_S001_10_AutoUpload_ServerReceivedAtOnce(t *testing.T) {
	registry, home := parityAreaRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/upload?auto"))
	catPNG, _ := parityUploadFixture(t, home)

	needTool(t, registry, "browser_upload_file", "FR-001/S-001.10")
	res := parityExec(t, registry, "browser_upload_file",
		map[string]any{"path": catPNG, "selector": "#photo"})
	require.NotNil(t, res)
	require.False(t, res.IsError, "the upload must succeed; got: %s", res.ForLLM)

	// The server received it at once — "at once" means within 2 s: the page
	// posts in the background after the change event, so the record's arrival
	// is polled, not assumed synchronous (S-001.10).
	require.Eventually(t, func() bool {
		return len(srv.UploadsReceived()) >= 1
	}, 2*time.Second, 100*time.Millisecond,
		"the server received the file (spec S-001.10)")
	require.NotContains(t, strings.ToLower(res.ForLLM), "not sent",
		"the result must not claim that it was not sent (spec S-001.10)")
}

// TestParity_S001_11_AskApprovalCard — this package's half of S-001.11: the
// upload tool asks before it runs. What THIS layer can answer with its own
// oracle is the asking basis: the shipped global permission for the upload
// tool is "ask" (FR-043 ships it held back), and the tool is of the class that
// runs under Auto-approve once
// allowed — so the "ask" a person sees is the permission question, not the
// tool being barred from running on its own. The card itself — the card with
// the path, "yes" attaches, "no" leaves the page untouched — is decided at
// the approval machinery, and the rows TestParity_S001_11_UploadCard_* of the
// engine package drive it end to end (the wiring-level seam this row asked
// for; they are the covering rows of the same scenario number).
func TestParity_S001_11_AskApprovalCard(t *testing.T) {
	require.Equal(t, "ask", config.DefaultToolPolicyCeiling()["browser_upload_file"],
		"the shipped global permission for the upload tool is \"ask\" (FR-043/S-001.11); got: %q",
		config.DefaultToolPolicyCeiling()["browser_upload_file"])
	require.Equal(t, tools.AutoRuns, tools.AutoApproveClassOf("browser_upload_file"),
		"the upload tool is of the class that runs under Auto-approve once allowed (S-001.11: the ask is the permission question); got: %v",
		tools.AutoApproveClassOf("browser_upload_file"))
}
