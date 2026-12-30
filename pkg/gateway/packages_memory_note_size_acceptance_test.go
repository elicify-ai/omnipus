package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #1094: the note limit is inclusive and covers the whole serialized note.
// Upload checks the limit before presenting an import; offline verify agrees.
func TestMemoryRestoreChecksTheWholeNoteAtTheOneMiBBoundary(t *testing.T) {
	const limit = 1_048_576 // 1 MiB, including the front matter.
	const id = "note-size-boundary"
	const frontmatter = "---\nid: " + id + "\ntitle: Note at the boundary\ntype: fact\ntags: []\nconfidence: 0\nstatus: active\nsupersedes: \"\"\n---\n\n"
	atLimit := exportMemoryFact{id, strings.Repeat("x", limit-len(frontmatter)-1) + "\n"}
	aboveLimit := exportMemoryFact{id, atLimit.body[:len(atLimit.body)-1] + "x\n"}
	path := exportMemoryArchiveNote("agent", builtInMiaID, atLimit)
	archive := func(note exportMemoryFact, size int) []byte {
		t.Helper()
		el := builtInMemoryElement(builtInMiaID, "Memory of Mia", note)
		el.Files[path] = []byte(frontmatter + note.body)
		require.Len(t, el.Files[path], size, "fixture counts every byte of the serialized note")
		return builtInBundle(t, 4, el)
	}
	atArchive, aboveArchive := archive(atLimit, limit), archive(aboveLimit, limit+1)

	t.Run("offline_verify", func(t *testing.T) {
		report, err := omnpkg.Verify(bytes.NewReader(atArchive))
		require.NoError(t, err, "offline verification must allow exactly 1 MiB")
		require.Equal(t, []string{path}, report.FilesVerified)
		report, err = omnpkg.Verify(bytes.NewReader(aboveArchive))
		var tooLarge *omnpkg.PackageError
		require.ErrorAs(t, err, &tooLarge, "offline verification must reject the one-byte excess")
		assert.Nil(t, report)
		assert.Equal(t, "package_too_large", tooLarge.Code)
		assert.Equal(t, "file", tooLarge.Detail["limit"])
		assert.Equal(t, "agent_memory", tooLarge.Detail["type"])
		assert.Equal(t, path, tooLarge.Detail["file"])
	})

	t.Run("at_limit_stages_and_imports", func(t *testing.T) {
		s := newExportMemoryServer(t)
		builtInSeedAgent(t, s, builtInMiaID)
		room := builtInRoom(s, builtInMiaID)
		p := builtInUpload(t, s, atArchive)
		plan := builtInReplan(t, s, p.StagingId, "merge")
		builtInRequireNotes(t, room) // Checking the file does not install its note.
		builtInApply(t, s, plan, "merge", nil)
		builtInRequireNotes(t, room, atLimit)
	})

	t.Run("one_byte_over_is_refused_before_import", func(t *testing.T) {
		s := newExportMemoryServer(t)
		builtInSeedAgent(t, s, builtInMiaID, builtInSecond)
		room := builtInRoom(s, builtInMiaID)
		got := builtInPostUpload(t, s, aboveArchive)
		builtInRequireNotes(t, room, builtInSecond)
		require.Equal(t, http.StatusRequestEntityTooLarge, got.Code, "upload must refuse the note instead of offering a preview")
		var response gen.ErrorResponse
		require.NoError(t, json.Unmarshal(got.Body, &response))
		require.NotNil(t, response.Code)
		require.NotNil(t, response.Details)
		assert.Equal(t, "package_too_large", *response.Code)
		assert.Equal(t, "file", (*response.Details)["limit"])
		assert.Equal(t, "agent_memory", (*response.Details)["type"])
		assert.Equal(t, path, (*response.Details)["file"])
		assert.Contains(t, response.Error, id+".md", "name the oversized note in the visible refusal")
		assert.Regexp(t, `(?i)\b(?:note|memory file)\b`, response.Error, "explain the note limit, not the whole bundle limit")
		assert.Regexp(t, `(?i)\b1\s*mi?b\b`, response.Error, "state the note's size limit in plain language")
		assert.Regexp(t, `(?i)\b(?:over|larger|exceeds?|too large|maximum|limit)\b`, response.Error, "explain why the note cannot be imported")
		assert.NotContains(t, response.Error, "package_too_large", "do not show the raw error code as the reason")
	})
}
