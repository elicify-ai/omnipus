// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// rest_packages_export.go: POST /api/v1/packages/export (epic #1094 S1a T-5;
// spec revision 7 FR-010, FR-011, FR-013, FR-015, FR-016, FR-017).

package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/agenthome"
	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/entity"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// handlePackageExport is POST /api/v1/packages/export (FR-010; slice B2
// B2A-03, B2A-05, B2A-07). The bundle of 1 to 50 agents is written in full to
// a temporary file under the data folder, bounded to
// omnpkg.MaxExportBundleBytes (export_too_large before the audit entry),
// audited, and only then sent: an export that cannot be audited, or is over
// the limit, sends no bytes (FR-016).
func (a *restAPI) handlePackageExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req gen.PackageExportRequest
	if tooLarge, err := decodePackageJSON(r, &req); err != nil {
		if tooLarge {
			jsonErr(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		jsonErr(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	src := &packageExportSource{a: a}
	tmp, err := os.CreateTemp(a.homePath, ".package-export-*.omnpkg")
	if err != nil {
		writePackageErr(w, "export", fmt.Errorf("create the temporary bundle file: %w", err))
		return
	}
	defer func() {
		if cerr := tmp.Close(); cerr != nil && !errors.Is(cerr, os.ErrClosed) {
			slog.Warn("packages: close the temporary bundle file failed", "error", cerr)
		}
		if rerr := os.Remove(tmp.Name()); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			slog.Warn("packages: remove the temporary bundle file failed", "error", rerr)
		}
	}()
	hash := sha256.New()
	capped := &packageCappedWriter{w: io.MultiWriter(tmp, hash), limit: omnpkg.MaxExportBundleBytes}
	if err := omnpkg.Export(r.Context(), src, omnpkg.Selection{AgentIDs: req.AgentIds}, capped); err != nil {
		if errors.Is(err, errPackageExportTooLarge) {
			writePackageError(w, packageErr(omnpkg.CodeExportTooLarge, "limit", strconv.Itoa(omnpkg.MaxExportBundleBytes)), nil)
			return
		}
		writePackageErr(w, "export", err)
		return
	}
	digest := hex.EncodeToString(hash.Sum(nil))
	if err := a.packageAudit("export", a.packageActor(r), strings.Join(req.AgentIds, ","),
		map[string]string{"package_sha256": digest}); err != nil {
		slog.Error("packages: export refused because the audit write failed", "agent_ids", req.AgentIds, "error", err)
		writePackageError(w, packageErr(packageCodeAuditFailed), nil)
		return
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		writePackageErr(w, "export", fmt.Errorf("rewind the temporary bundle file: %w", err))
		return
	}
	applyPackageDownloadHeaders(w, omnpkg.BundleFileName(src.names, packageNow()))
	w.Header().Set("Content-Length", strconv.FormatInt(capped.n, 10))
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, tmp); err != nil {
		slog.Debug("packages: write export body failed", "agent_ids", req.AgentIds, "error", err)
	}
}

// errPackageExportTooLarge is returned by packageCappedWriter once a write
// would pass its limit.
var errPackageExportTooLarge = errors.New("packages: the bundle is over the export limit")

// packageCappedWriter passes writes to w until limit bytes; a write that
// would pass the limit is refused whole with errPackageExportTooLarge, so the
// temporary file never holds more than the limit (B2A-07).
type packageCappedWriter struct {
	w     io.Writer
	limit int64
	n     int64
}

func (c *packageCappedWriter) Write(p []byte) (int, error) {
	if c.n+int64(len(p)) > c.limit {
		return 0, errPackageExportTooLarge
	}
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// packageExportSource is the engine's store edge for export: the stored
// record from the agent store and the agent's home folder. It never opens
// config.json, credentials or keys (FR-013).
type packageExportSource struct {
	a     *restAPI
	names []string // the exported agents' names, for the download file name
}

func (s *packageExportSource) AgentRecord(id string) ([]byte, error) {
	name, rec, err := packageAgentRecordAt(s.a.homePath, id)
	if err != nil {
		return nil, err
	}
	s.names = append(s.names, name)
	return rec, nil
}

// packageAgentRecordAt is the export rule for an agent's stored record under
// the data directory home, with no running api (CA ruling 115 item 4): a bad
// or unknown ID is agent_not_found; any other store error is returned as is.
// It returns the agent's name and its record as JSON.
func packageAgentRecordAt(home, id string) (name string, record []byte, err error) {
	if agentstore.ValidateAgentID(id) != nil {
		return "", nil, packageErr(packageCodeAgentNotFound, "agent_id", id)
	}
	agent, err := agentstore.New(home).Get(id)
	if errors.Is(err, entity.ErrNotFound) {
		return "", nil, packageErr(packageCodeAgentNotFound, "agent_id", id)
	}
	if err != nil {
		return "", nil, err
	}
	record, err = json.Marshal(agent)
	if err != nil {
		return "", nil, err
	}
	return agent.Name, record, nil
}

// CaptureAgent runs read under the agent's entity lock
// (agentstore.Store.CaptureForExport; omnpkg.AgentLocker, LJ-05, DLJ-3), so no
// store write to the agent happens while its files are captured. AgentRecord
// inside read uses the store's lock-free Get, so the lock is not taken twice.
// A bad ID or a missing agent is agent_not_found; read's own error is
// returned as read returned it.
func (s *packageExportSource) CaptureAgent(id string, read func() error) error {
	var readErr error
	err := agentstore.New(s.a.homePath).CaptureForExport(id, func(string) error {
		readErr = read()
		return readErr
	})
	if readErr != nil {
		return readErr
	}
	if errors.Is(err, agentstore.ErrInvalidAgentID) || errors.Is(err, entity.ErrNotFound) {
		return packageErr(packageCodeAgentNotFound, "agent_id", id)
	}
	return err
}

// AgentHomeDir is the folder the running agent uses (CA ruling 87): the
// runtime's own rule, agenthome.Resolve over the agent's entry in the
// running config and the agent defaults. A custom home (AgentConfig.Home)
// is that folder; any other agent gets agents/<id> under the data
// directory. The ID is checked the same way AgentRecord checks it (which
// runs first) and must be a single local path element.
// errNoAgentHomeConfig is packageAgentHomeDirAt's refusal without a config
// (CA ruling 117): an internal error, not a wire code.
var errNoAgentHomeConfig = errors.New("agent home folder: no config to resolve it from")

func (s *packageExportSource) AgentHomeDir(id string) (string, error) {
	return packageAgentHomeDirAt(s.a.agentLoop.GetConfig(), id)
}

// packageAgentHomeDirAt is the export rule for an agent's home folder over a
// config with no running api (CA ruling 115 item 4): the request method and
// the boot Host both call it. A bad or non-local ID is agent_not_found. A nil
// cfg is an error, never a default path (CA ruling 117: unlike
// packageIsCoreAgentIn, a guessed home would read the wrong folder).
func packageAgentHomeDirAt(cfg *config.Config, id string) (string, error) {
	if agentstore.ValidateAgentID(id) != nil {
		return "", packageErr(packageCodeAgentNotFound, "agent_id", id)
	}
	if !filepath.IsLocal(id) {
		return "", packageErr(packageCodeAgentNotFound, "agent_id", id)
	}
	if cfg == nil {
		return "", errNoAgentHomeConfig
	}
	ac := &config.AgentConfig{ID: id}
	for i := range cfg.Agents.List {
		if cfg.Agents.List[i].ID == id {
			ac = &cfg.Agents.List[i]
			break
		}
	}
	return agenthome.Resolve(ac, &cfg.Agents.Defaults), nil
}

// IsCoreAgent reports built-in, system and shipped agents (Dataset D4): a
// shipped core ID, or a live roster entry of type core or system. Built-in
// agents are never exported (chief ruling 4).
func (s *packageExportSource) IsCoreAgent(id string) bool {
	return packageIsCoreAgentIn(s.a.agentLoop.GetConfig(), id)
}

// packageIsCoreAgentIn is the one export rule for built-in, system and
// shipped agents, over a config with no running api (CA ruling 115 item 4):
// the request method and the boot Host both call it. A nil cfg counts only
// the shipped core, subagent-tier and system ID checks.
func packageIsCoreAgentIn(cfg *config.Config, id string) bool {
	cid := coreagent.CoreAgentID(id)
	if coreagent.IsCoreAgent(id) || coreagent.IsSubagentTierID(cid) || coreagent.IsSystemAgentID(cid) {
		return true
	}
	if cfg == nil {
		return false
	}
	for _, ac := range cfg.Agents.List {
		if ac.ID == id {
			return ac.Locked || ac.Type == config.AgentTypeCore || ac.Type == config.AgentTypeSystem
		}
	}
	return false
}
