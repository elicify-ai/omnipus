package agent

import (
	"errors"
	"strings"
	"unicode"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/docextract"
	"github.com/elicify-ai/omnipus/pkg/library"
	"github.com/elicify-ai/omnipus/pkg/media"
	medialibrary "github.com/elicify-ai/omnipus/pkg/media/library"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// attachedFilePath answers for one turn: can read_file of this turn read the
// file at hostPath, and under which path. nil means that the caller has no
// turn (a test of the resolver alone): attached files are then announced as
// before #2310.
type attachedFilePath func(hostPath string) (path string, ok bool)

// announceAttachedFile returns the text that tells the agent where a file the
// person attached is (#2310 FR-32): the real path, or no path and a clear
// sentence, or "" when there is nothing to say.
//
//   - A real upload with its recorded path, and a file in no Library (a photo
//     from a chat app): as before, buildUploadAnnouncement.
//   - A file in a Library that this turn can read: its real path, the one
//     read_file opens.
//   - A file in the Library of the turn's own workspace that this turn cannot
//     read (a folder, not allowed): no path, and the request to attach it
//     again.
//   - A file in the Library of another workspace that this turn cannot read:
//     no path, and the same text a missing file there gets (S-12), so the
//     text does not say whether the file exists.
//
// askedAgain reports the attach-again request: the caller then adds no second
// line that only says the same file is unavailable.
func announceAttachedFile(
	ref, localPath string, meta media.MediaMeta, workspaceID string, readable attachedFilePath,
) (text string, askedAgain bool) {
	if readable == nil {
		return buildUploadAnnouncement(ref, meta), false
	}
	if _, recorded := LookupUploadWorkPath(ref); recorded {
		return buildUploadAnnouncement(ref, meta), false
	}
	place := libraryOf(localPath, workspaceID)
	if place == noLibrary {
		return buildUploadAnnouncement(ref, meta), false
	}
	// The path is not shortened: the agent passes it on as it is. A name that
	// could break out of the line or turn its reading order gets no path.
	if path, ok := readable(localPath); ok && !strings.ContainsFunc(path, breaksAnnouncement) {
		return "\n\n[user uploaded: " + path + "]", false
	}
	if place == otherLibrary {
		// The name comes from the reference, as for a missing file, never
		// from the path in the other workspace.
		return unavailableText(sanitizeInjectedName(fallbackName(meta.Filename, ref))), false
	}
	return "\n\n" + attachAgainText(sanitizeInjectedName(fallbackName(meta.Filename, localPath))), true
}

// documentNotExtracted stands before the reason in the line for a document
// without text (buildDocumentInjection).
const documentNotExtracted = "content could not be extracted: "

// repeatsAttachAgain reports a line that would follow the attach-again
// request for the same file and only say that it is unavailable: nothing of
// the file reached the model, and the request already tells the agent what to
// do (#2310 S-12: one notice for a file that can't be used).
func repeatsAttachAgain(askedAgain bool, shown, line string) bool {
	return askedAgain && shown == "" && (strings.HasPrefix(line, "[attachment unavailable: ") ||
		strings.HasSuffix(line, documentNotExtracted+docextract.ReasonUnreadable+"]"))
}

// breaksAnnouncement reports a character that must not stand in an announced
// path: control characters, the Unicode line and paragraph separators, and
// the characters that set the writing direction. The other format
// characters stay allowed, because the joiners among them are part of
// ordinary names (emoji made of several signs, Persian and Indic scripts).
func breaksAnnouncement(r rune) bool {
	return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp, unicode.Bidi_Control)
}

// attachAgainText is the sentence for a file in the turn's own Library that
// the agent gets no path for. name is already cleaned.
func attachAgainText(name string) string {
	return "[attached file can't be used: " + name + ". Ask the user to attach it again.]"
}

// unavailableText is the text for every other attached file that can't be
// used. name is already cleaned.
func unavailableText(name string) string {
	return "[attachment unavailable: " + name + "]"
}

// libraryPlace says where a host path lies.
type libraryPlace uint8

const (
	noLibrary    libraryPlace = iota // in no workspace Library
	ownLibrary                       // in the Library of the turn's workspace
	otherLibrary                     // in the Library of another workspace
)

// libraryOf reports where hostPath lies. The turn's own workspace is tried
// first, so a folder shared by two workspaces counts as the turn's own. A
// file that is gone counts through its folder. A turn without a workspace has
// no Library of its own.
func libraryOf(hostPath, workspaceID string) libraryPlace {
	found := library.ResolveHostPath(library.ResolveScope{
		Home: config.OmnipusHomeDir(), WorkspaceID: workspaceID, AllWorkspaces: true,
	}, hostPath)
	switch {
	case !found.InLibrary():
		return noLibrary
	case workspaceID != "" && found.WorkspaceID == workspaceID:
		return ownLibrary
	default:
		return otherLibrary
	}
}

// missingAttachedFile is the text for an attached file that is gone (#2310
// S-12). Only for a file in the Library of the turn's own workspace is the
// agent told to have it attached again. A file in another workspace's Library
// and a file in no Library get the earlier text, the same one an existing
// file in another workspace gets (Chief Architect, 28 Dec 04:52Z).
//
// A workspace reference that got this far is the turn's own: the media store
// checks the caller's workspace before it looks for the entry, so a reference
// to another workspace ends as a refusal, never as "not found". localPath is
// "" when the reference itself could not be resolved: then only an own entry
// that is gone or set aside counts, not a refused or broken reference.
func missingAttachedFile(ref, localPath, workspaceID, name string, cause error) string {
	gone := localPath != "" && (media.IsWorkspaceRef(ref) || libraryOf(localPath, workspaceID) == ownLibrary)
	if localPath == "" && media.IsWorkspaceRef(ref) {
		gone = errors.Is(cause, medialibrary.ErrNotFound) || errors.Is(cause, medialibrary.ErrEntryStranded)
	}
	if gone {
		return attachAgainText(name)
	}
	return unavailableText(name)
}

// turnAttachedFilePath gives the resolver of attached files the read rules of
// this turn, with the values read_file is built with (instance.go).
func (rt *agentLoopRunTurn) turnAttachedFilePath() attachedFilePath {
	return func(hostPath string) (string, bool) {
		cfg := rt.al.GetConfig()
		if cfg == nil {
			return "", false
		}
		restrict := cfg.Agents.Defaults.RestrictToWorkspace && !cfg.Agents.Defaults.AllowReadOutsideWorkspace
		return tools.TurnReadablePath(rt.turnCtx, rt.ts.agent.Home, restrict, buildAllowReadPatterns(cfg), hostPath)
	}
}
