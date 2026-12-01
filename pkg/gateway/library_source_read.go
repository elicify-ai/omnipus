// library_source_read.go: the ONE gateway helper that locates, opens and
// reads a preview source inside a workspace's Library (epic #2034, spec §4.6,
// FR-028). Extracted unchanged in behaviour from the preview Retry route;
// used by that route and by GET /library/{workspace_id}/office-pdf. It
// carries no renderer check and no version check — those stay with the
// Retry route.

package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/library"
	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

var (
	// errLibrarySourceNoWorkspace: the workspace does not exist or its work
	// folder cannot be resolved.
	errLibrarySourceNoWorkspace = errors.New("library source: workspace unavailable")
	// errLibrarySourceProtected: the file is one of the Library's protected
	// files (the fspolicy carve-out its file search also refuses).
	errLibrarySourceProtected = errors.New("library source: protected file")
	// errLibrarySourceInternal wraps a policy or root failure (a 500).
	errLibrarySourceInternal = errors.New("library source: internal failure")
	// errLibrarySourceTooLarge: the bytes read exceed preview.MaxInputBytes.
	errLibrarySourceTooLarge = errors.New("library source: larger than the preview input limit")
)

// librarySource is a Library file opened through the workspace's Library
// root, not yet read. Close releases the file and the root.
type librarySource struct {
	root     *library.Root
	file     *os.File
	info     os.FileInfo
	hostPath string
	policy   fspolicy.FSPolicy
}

func (s *librarySource) close() {
	if s.file != nil {
		_ = s.file.Close()
	}
	_ = s.root.Close()
}

// openLibrarySource opens rel (an already cleaned Library path) in
// workspaceID's Library: the workspace must exist, the Library's
// file-access policy is built, the Library root is opened, a protected file
// is refused, and the file is opened with OpenFileForDownload's rules (inside
// the root, a regular file). Errors: errLibrarySourceNoWorkspace,
// errLibrarySourceProtected, errLibrarySourceInternal (wrapping the cause,
// already logged), or OpenFileForDownload's own library error
// (ErrNotFound, ErrIsDir, ErrOutsideRoot, ...). Nothing is read here.
func (a *restAPI) openLibrarySource(workspaceID, rel string) (*librarySource, error) {
	if workspaceID == "" || !workspace.Exists(a.homePath, workspaceID) {
		return nil, errLibrarySourceNoWorkspace
	}
	workDir, err := workspace.SafeWorkDir(a.homePath, workspaceID)
	if err != nil {
		return nil, errLibrarySourceNoWorkspace
	}
	// The Library's own protected-file rule (the carve-out guard its file
	// search applies): a protected file is refused like a file outside it.
	policy, err := fspolicy.EffectiveFSPolicy(context.Background(), workDir, "", true, a.homePath, "", workspaceID)
	if err != nil {
		logsafeError("rest: library source: library policy could not be built", "workspace_id", workspaceID, "error", err)
		return nil, fmt.Errorf("%w: policy: %w", errLibrarySourceInternal, err)
	}
	root, err := library.OpenRoot(a.homePath, workspaceID)
	if err != nil {
		logsafeError("rest: library source: open library root failed", "workspace_id", workspaceID, "error", err)
		return nil, fmt.Errorf("%w: root: %w", errLibrarySourceInternal, err)
	}
	hostPath := root.HostPath(rel)
	if fspolicy.IsCarveOut(hostPath, policy) {
		_ = root.Close()
		return nil, errLibrarySourceProtected
	}
	f, fi, err := root.OpenFileForDownload(rel)
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	return &librarySource{root: root, file: f, info: fi, hostPath: hostPath, policy: policy}, nil
}

// readBounded reads the opened file once, bounded by the 50 MiB preview
// limit: errLibrarySourceTooLarge when it holds more (a file grown since it
// was opened cannot slip past the cap), or the read error.
func (s *librarySource) readBounded() ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(s.file, preview.MaxInputBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > preview.MaxInputBytes {
		return nil, errLibrarySourceTooLarge
	}
	return data, nil
}
