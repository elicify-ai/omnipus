// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Attaching a Library file publishes a chat copy using the existing media store.
// Reuse a copy only when its saved digest matches the current file: editing the
// Library file must not change an attachment that was already sent.

package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/library"
	"github.com/elicify-ai/omnipus/pkg/logger"
	medialib "github.com/elicify-ai/omnipus/pkg/media/library"
)

// Error codes of POST /workspaces/{id}/media/from-library (contract:
// ErrorResponse.code and the operation's description).
const (
	fromLibraryCodePathInvalid  = "library_path_invalid"
	fromLibraryCodePathOutside  = "library_path_outside"
	fromLibraryCodeNoWorkspace  = "workspace_not_found"
	fromLibraryCodeFileNotFound = "library_file_not_found"
	fromLibraryCodeFileTooLarge = "library_file_too_large"
)

// fromLibraryTooLargeMessage names the chat upload limit (same wording as the
// upload route's 413).
var fromLibraryTooLargeMessage = fmt.Sprintf("file exceeds the %d MB chat upload limit", medialib.MaxFileSize>>20)

func (a *restAPI) handleWorkspaceMediaFromLibrary(w http.ResponseWriter, r *http.Request, workspaceID string) {
	var req gen.MediaFromLibraryRequest
	validateEnabled := a.agentLoop.GetConfig().Gateway.ValidateInbound
	if !decodeAndValidateStrict(w, r, "MediaFromLibraryRequest", &req, validateEnabled) {
		return
	}
	if !validateEnabled && !fromLibraryRequestMatchesSchema(w, req) {
		return
	}
	if !fromLibraryRawPathAllowed(req.LibraryPath) {
		jsonErrCode(w, http.StatusBadRequest, "invalid library path", fromLibraryCodePathInvalid)
		return
	}
	rel, err := library.CleanRelPath(req.LibraryPath)
	if err != nil || rel == "" {
		jsonErrCode(w, http.StatusBadRequest, "invalid library path", fromLibraryCodePathInvalid)
		return
	}

	src, err := a.openLibrarySource(workspaceID, rel)
	if err != nil {
		writeFromLibrarySourceErr(w, workspaceID, rel, err)
		return
	}
	defer src.close()

	if isSymlink(src.hostPath) {
		jsonErrCode(w, http.StatusForbidden, "links are not followed", fromLibraryCodePathOutside)
		return
	}
	if !src.info.Mode().IsRegular() {
		// A device or pipe: reading it could block or never end.
		jsonErrCode(w, http.StatusBadRequest, "not a regular file", fromLibraryCodePathInvalid)
		return
	}
	if src.info.Size() > medialib.MaxFileSize {
		jsonErrCode(w, http.StatusRequestEntityTooLarge, fromLibraryTooLargeMessage, fromLibraryCodeFileTooLarge)
		return
	}

	lib, ok := a.openLibraryForWorkspace(w, workspaceID)
	if !ok {
		return
	}

	mediaID, reused, ok := a.reuseChatCopy(w, lib, workspaceID, rel, src.file)
	if !ok {
		return
	}
	if !reused {
		if mediaID, ok = a.copyLibraryFileToMedia(w, lib, workspaceID, rel, src.file); !ok {
			return
		}
	}

	entry, err := lib.Get(mediaID)
	if err != nil {
		logger.ErrorCF("rest", "workspace media: from-library: re-read failed",
			map[string]any{"workspace_id": workspaceID, "media_id": mediaID, "error": err.Error()})
		jsonErr(w, http.StatusInternalServerError, "internal server error")
		return
	}
	logger.InfoCF("rest", "workspace media: library file attached", map[string]any{
		"workspace_id": workspaceID, "media_id": mediaID, "reused": reused,
		"path": safeLogValue(rel),
	})
	jsonOK(w, entry)
}

// fromLibraryPathMaxLength is MediaFromLibraryRequest.library_path's
// maxLength (contract), counted in characters as JSON Schema counts them.
const fromLibraryPathMaxLength = 4096

// fromLibraryRequestMatchesSchema applies MediaFromLibraryRequest's field
// rules when gateway.validate_inbound is off, so the route answers the same
// either way (decodeAndValidateStrict has already refused unknown members).
// A missing, null or empty library_path all decode to "" (minLength 1). The
// answer is the contract's body-schema 400: no code, no path in the message.
func fromLibraryRequestMatchesSchema(w http.ResponseWriter, req gen.MediaFromLibraryRequest) bool {
	switch n := utf8.RuneCountInString(req.LibraryPath); {
	case n == 0:
		jsonErr(w, http.StatusBadRequest,
			"request body does not match schema MediaFromLibraryRequest: library_path is required and must not be empty")
		return false
	case n > fromLibraryPathMaxLength:
		jsonErr(w, http.StatusBadRequest, fmt.Sprintf(
			"request body does not match schema MediaFromLibraryRequest: library_path is longer than %d characters",
			fromLibraryPathMaxLength))
		return false
	}
	return true
}

// fromLibraryRawPathAllowed checks the path as sent, before it is cleaned:
// a ".." segment anywhere (even one that cleans away) or a control character
// (C0, DEL, C1) makes the path invalid before any file lookup.
// library.CleanRelPath would clean the ".." away and only refuses C0.
func fromLibraryRawPathAllowed(raw string) bool {
	for _, segment := range strings.Split(raw, "/") {
		if segment == ".." {
			return false
		}
	}
	return strings.IndexFunc(raw, unicode.IsControl) < 0
}

// writeFromLibrarySourceErr maps openLibrarySource's errors to the contract's
// answers. As in the download route, a path outside the Library is 403.
// Error messages do not include the requested path.
func writeFromLibrarySourceErr(w http.ResponseWriter, workspaceID, rel string, err error) {
	switch {
	case errors.Is(err, errLibrarySourceNoWorkspace):
		jsonErrCode(w, http.StatusNotFound, "workspace not found", fromLibraryCodeNoWorkspace)
	case errors.Is(err, errLibrarySourceProtected), errors.Is(err, library.ErrOutsideRoot):
		jsonErrCode(w, http.StatusForbidden, "path resolves outside the workspace work tree", fromLibraryCodePathOutside)
	case errors.Is(err, library.ErrInvalidPath), errors.Is(err, library.ErrNotDir):
		jsonErrCode(w, http.StatusBadRequest, "invalid library path", fromLibraryCodePathInvalid)
	case errors.Is(err, library.ErrNotFound), errors.Is(err, library.ErrIsDir):
		jsonErrCode(w, http.StatusNotFound, "library file not found", fromLibraryCodeFileNotFound)
	default:
		// errLibrarySourceInternal was already logged by openLibrarySource;
		// any other error (an open failure) is logged here.
		if !errors.Is(err, errLibrarySourceInternal) {
			logger.ErrorCF("rest", "workspace media: from-library: open library file failed",
				map[string]any{"workspace_id": workspaceID, "path": safeLogValue(rel), "error": err.Error()})
		}
		jsonErr(w, http.StatusInternalServerError, "internal server error")
	}
}

// isSymlink reports whether the final component of hostPath is a symbolic
// link. A failed Lstat counts as a link: the file cannot be shown to be a
// plain file, so it is refused rather than read.
func isSymlink(hostPath string) bool {
	fi, err := os.Lstat(hostPath)
	return err != nil || fi.Mode()&os.ModeSymlink != 0
}

// reuseChatCopy raises the refcount of the media entry that already records
// rel with the file's current bytes. reused is false when there is none (the
// file is then rewound for copying). ok is false after an error answer.
func (a *restAPI) reuseChatCopy(
	w http.ResponseWriter, lib *medialib.Library, workspaceID, rel string, f *os.File,
) (mediaID string, reused, ok bool) {
	ids := lib.IDsForLibraryPath(rel, false)
	if len(ids) == 0 {
		return "", false, true
	}
	hasher := sha256.New()
	n, err := io.Copy(hasher, io.LimitReader(f, medialib.MaxFileSize+1))
	if err != nil {
		logger.ErrorCF("rest", "workspace media: from-library: read library file failed",
			map[string]any{"workspace_id": workspaceID, "path": safeLogValue(rel), "error": err.Error()})
		jsonErr(w, http.StatusInternalServerError, "internal server error")
		return "", false, false
	}
	if n > medialib.MaxFileSize {
		jsonErrCode(w, http.StatusRequestEntityTooLarge, fromLibraryTooLargeMessage, fromLibraryCodeFileTooLarge)
		return "", false, false
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		logger.ErrorCF("rest", "workspace media: from-library: rewind library file failed",
			map[string]any{"workspace_id": workspaceID, "path": safeLogValue(rel), "error": err.Error()})
		jsonErr(w, http.StatusInternalServerError, "internal server error")
		return "", false, false
	}
	sum := hex.EncodeToString(hasher.Sum(nil))
	for _, id := range ids {
		entry, getErr := lib.Get(id)
		if errors.Is(getErr, medialib.ErrNotFound) {
			continue // removed since the lookup
		}
		if getErr != nil {
			logger.ErrorCF("rest", "workspace media: from-library: existing chat copy unreadable",
				map[string]any{"workspace_id": workspaceID, "media_id": id, "error": getErr.Error()})
			jsonErr(w, http.StatusInternalServerError, "media entry is in an inconsistent state")
			return "", false, false
		}
		if entry.Sha256 == nil || *entry.Sha256 != sum {
			continue // an older snapshot of the file
		}
		if _, incErr := lib.IncrementRefcount(id); incErr != nil {
			logger.ErrorCF("rest", "workspace media: from-library: increment failed",
				map[string]any{"workspace_id": workspaceID, "media_id": id, "error": incErr.Error()})
			jsonErr(w, http.StatusInternalServerError, "internal server error")
			return "", false, false
		}
		return id, true, true
	}
	return "", false, true
}

// copyLibraryFileToMedia copies the Library file into the media library with
// the chat upload's checks and limit, records its Library path and sets the
// refcount to 1. Any failure after the copy removes the new entry again (the
// Library file itself is never touched). ok is false after an error answer.
func (a *restAPI) copyLibraryFileToMedia(
	w http.ResponseWriter, lib *medialib.Library, workspaceID, rel string, f *os.File,
) (string, bool) {
	ref, projection, err := lib.Upload(path.Base(rel), gen.MediaLibraryEntrySourceUserUpload, f)
	if err != nil {
		switch {
		case errors.Is(err, medialib.ErrFileTooLarge):
			jsonErrCode(w, http.StatusRequestEntityTooLarge, fromLibraryTooLargeMessage, fromLibraryCodeFileTooLarge)
		case errors.Is(err, medialib.ErrInvalidFilename):
			jsonErrCode(w, http.StatusBadRequest, "the file name cannot be attached", fromLibraryCodePathInvalid)
		default:
			logger.ErrorCF("rest", "workspace media: from-library: copy failed",
				map[string]any{"workspace_id": workspaceID, "path": safeLogValue(rel), "error": err.Error()})
			jsonErr(w, http.StatusInternalServerError, "internal server error")
		}
		return "", false
	}
	if projection.Id == nil {
		logger.ErrorCF("rest", "workspace media: from-library: copy returned no media id",
			map[string]any{"workspace_id": workspaceID, "ref": safeLogValue(ref)})
		jsonErr(w, http.StatusInternalServerError, "internal server error")
		return "", false
	}
	mediaID := projection.Id.String()
	// A Library delete or rename needs the association to find the chat copy.
	stepErr := associateLibraryFile(lib, ref, mediaID, rel)
	step := "record the library file"
	if stepErr == nil {
		_, stepErr = lib.IncrementRefcount(mediaID)
		step = "increment"
	}
	if stepErr != nil {
		logger.ErrorCF("rest", "workspace media: from-library: "+step+" failed; the copy is rolled back",
			map[string]any{"workspace_id": workspaceID, "media_id": mediaID, "error": stepErr.Error()})
		if _, delErr := lib.Delete(mediaID); delErr != nil {
			logger.ErrorCF("rest", "workspace media: from-library: rollback of the copy failed",
				map[string]any{"workspace_id": workspaceID, "media_id": mediaID, "error": delErr.Error()})
		}
		jsonErr(w, http.StatusInternalServerError, "internal server error")
		return "", false
	}
	return mediaID, true
}
