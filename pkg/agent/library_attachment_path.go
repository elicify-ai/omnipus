package agent

import (
	"strings"
	"unicode"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/library"
	"github.com/elicify-ai/omnipus/pkg/media"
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
//   - A file in a Library that this turn cannot read (gone, a folder, another
//     workspace, not allowed): no path, and the request to attach it again.
func announceAttachedFile(
	ref, localPath string, meta media.MediaMeta, workspaceID string, readable attachedFilePath,
) string {
	if readable == nil {
		return buildUploadAnnouncement(ref, meta)
	}
	if _, recorded := LookupUploadWorkPath(ref); recorded {
		return buildUploadAnnouncement(ref, meta)
	}
	inLibrary := library.ResolveHostPath(library.ResolveScope{
		Home: config.OmnipusHomeDir(), WorkspaceID: workspaceID, AllWorkspaces: true,
	}, localPath).InLibrary()
	if !inLibrary {
		return buildUploadAnnouncement(ref, meta)
	}
	// The path is not shortened: the agent passes it on as it is. A name with
	// a control character could break out of the line, so it gets no path.
	if path, ok := readable(localPath); ok && !strings.ContainsFunc(path, unicode.IsControl) {
		return "\n\n[user uploaded: " + path + "]"
	}
	name := sanitizeInjectedName(fallbackName(meta.Filename, localPath))
	return "\n\n[attached file can't be used: " + name + ". Ask the user to attach it again.]"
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
