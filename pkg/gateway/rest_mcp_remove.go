// rest_mcp_remove.go: the REST write that takes an MCP server out of
// config.json, through agentstore.RemoveMCPServers, and the generic config
// save, which refuses to do that.

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/mcp"
)

// errMCPServerNotFound: the server to remove is not in config.json.
var errMCPServerNotFound = errors.New("mcp server not found")

// mcpRemovedNotReloadedText answers a removal that is saved while the running
// agents still work with their earlier settings.
const mcpRemovedNotReloadedText = "the server was removed, but the running agents could not be refreshed; restart the gateway to finish"

// mcpRemovalUnfinishedCode marks the answer to a removal that is saved while
// something is left to do; mcpConfiguredCode refuses to finish the removal of
// a server that is configured.
const (
	mcpRemovalUnfinishedCode = "mcp_server_removal_unfinished"
	mcpConfiguredCode        = "mcp_server_configured"
)

// mcpAddNotReloadedText refuses to add a server while running agents may
// still hold the assignment of a removed one with the same name.
const mcpAddNotReloadedText = "the server was not added, because the running agents could not be refreshed after an earlier removal; restart the gateway, then add the server again"

// mcpRemovalCleanupLimit bounds the disconnect of a removed server, and the
// wait for a start that uses its download folder.
const mcpRemovalCleanupLimit = 20 * time.Second

// owedReload is a reload that stays owed until one that started after it was
// asked for succeeds.
type owedReload struct {
	asked atomic.Uint64 // how often a reload was asked for
	mu    sync.Mutex    // held while a reload runs
	done  uint64        // the asked count the last successful reload covers; guarded by mu
	// servers are the removed servers whose removal was answered with
	// mcpRemovedNotReloadedText and still waits for the reload; guarded by mu.
	servers map[string]bool
}

// removeMCPServer takes server id, its global permission entries and the
// agents' assignments and permission entries for it out in one save. It
// returns the agents it changed and the removed entry, whose stored secrets
// the caller deletes after this save. With a *configRefreshError all of that
// is saved and returned, but the running config is still the earlier one,
// only without the server.
func (a *restAPI) removeMCPServer(id string) (agents []string, removed config.MCPServerConfig, err error) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	agents, err = agentstore.RemoveMCPServers(a.homePath, a.configPath(), []string{id}, func() error {
		return a.updateConfigJSONLocked(func(m map[string]any) error {
			tools, _ := m["tools"].(map[string]any)
			mcp, _ := tools["mcp"].(map[string]any)
			servers, _ := mcp["servers"].(map[string]any)
			existing, exists := servers[id]
			if !exists {
				return errMCPServerNotFound
			}
			// Round-trip through the typed struct to pull out EnvRefs and
			// HeaderRefs cleanly (mirrors patchMCPServer's own existing-entry
			// round-trip). A failed round-trip FAILS the delete: the server's
			// env/header secrets live only in the credential store, keyed by
			// refs that die with this config entry, so deleting a corrupt entry
			// would silently orphan the stored secrets.
			raw, mErr := json.Marshal(existing)
			if mErr != nil {
				return fmt.Errorf("marshal existing entry: %w", mErr)
			}
			if uErr := json.Unmarshal(raw, &removed); uErr != nil {
				return fmt.Errorf("unmarshal existing entry: %w", uErr)
			}
			delete(servers, id)
			return config.StripMCPServerPolicyKeys(m, id)
		})
	})
	var refreshErr *configRefreshError
	if errors.As(err, &refreshErr) {
		if liveErr := a.agentLoop.MutateConfig(func(cfg *config.Config) error {
			delete(cfg.Tools.MCP.Servers, id)
			return nil
		}); liveErr != nil {
			err = errors.Join(err, liveErr)
		}
	}
	return agents, removed, err
}

// reloadAgentsOfRemoval reloads the running agents when due, or when the
// reload of an earlier removal is still owed; a caller that arrives while
// one runs waits for it. When the reload fails, the removed servers are
// remembered for retryReloadOfRemoval. The reload itself takes configMu, so
// no caller may hold configMu.
func (a *restAPI) reloadAgentsOfRemoval(due bool, removed ...string) error {
	owed := &a.mcpRemovalReload
	if due {
		owed.asked.Add(1)
	}
	owed.mu.Lock()
	defer owed.mu.Unlock()
	asked := owed.asked.Load()
	if asked == owed.done {
		return nil
	}
	if err := a.triggerReloadAndWait(); err != nil {
		for _, id := range removed {
			if owed.servers == nil {
				owed.servers = map[string]bool{}
			}
			owed.servers[id] = true
		}
		return err
	}
	owed.done = asked
	clear(owed.servers)
	return nil
}

// retryReloadOfRemoval tries the reload again that the finished removal of
// server id still waits for. waiting is false when there is none.
func (a *restAPI) retryReloadOfRemoval(id string) (waiting bool, err error) {
	owed := &a.mcpRemovalReload
	owed.mu.Lock()
	waiting = owed.servers[id]
	owed.mu.Unlock()
	if !waiting {
		return false, nil
	}
	return true, a.reloadAgentsOfRemoval(false, id)
}

// mcpServerCleanup is the clean-up of the removed server id.
func (a *restAPI) mcpServerCleanup(id string) mcp.RemovalCleanup {
	return mcp.RemovalCleanup{
		DataFolder: a.homePath, ConfigPath: a.configPath(), Name: id,
		LockSettings: func() func() { a.configMu.Lock(); return a.configMu.Unlock },
		DeleteSecret: a.removeStoredCredential,
		Exists:       func() bool { return a.mcpServerExists(id) },
	}
}

// cleanUpRemovedMCPServer ends the running tests of the removed server id,
// deletes its stored secrets, disconnects it and then deletes its downloads.
// removed is its entry, empty for a repeat. It returns what could not be done,
// in words for a person. No caller may hold configMu.
func (a *restAPI) cleanUpRemovedMCPServer(ctx context.Context, id string, removed config.MCPServerConfig) (left []string) {
	testErr := mcp.CancelRetries(a.homePath, id)
	refs := make(map[string]string, len(removed.EnvRefs)+len(removed.HeaderRefs))
	for _, ref := range removed.EnvRefs {
		refs[ref] = "env"
	}
	for _, ref := range removed.HeaderRefs {
		refs[ref] = "header"
	}
	cleanup := a.mcpServerCleanup(id)
	var notDeleted []string
	secretsLeft, err := cleanup.DeleteSecrets(refs)
	if err != nil {
		logsafeError("rest: delete mcp server: stored secrets not deleted", "server", id, "count", len(secretsLeft), "error", err)
		notDeleted = append(notDeleted, "stored secrets")
	}
	// Disconnect the removed server and drop its tools from the running agents,
	// also when the person has left the page.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mcpRemovalCleanupLimit)
	defer cancel()
	reconcileErr := a.agentLoop.ReconcileMCP(rctx)
	if reconcileErr != nil {
		logsafeWarn("rest: delete mcp server: live reconcile failed", "server", id, "error", reconcileErr)
		// It can fail for another reason after this server was disconnected.
		if status, _, _ := a.agentLoop.MCPServerStatus(id); status != "connected" || a.mcpServerExists(id) {
			reconcileErr = nil
		}
	}
	if err := cleanup.Disconnected(errors.Join(testErr, reconcileErr)); err != nil {
		logsafeError("rest: delete mcp server: not disconnected", "server", id, "error", err)
		left = append(left, "it could not be disconnected")
	}
	// After the disconnect, so that the server no longer writes there.
	if !a.deleteMCPServerDownloads(id) {
		notDeleted = append(notDeleted, "downloads")
	}
	if len(notDeleted) > 0 {
		left = append(left, "its "+strings.Join(notDeleted, " and ")+" could not be deleted")
	}
	return left
}

// deleteMCPServerDownloads deletes the download folder of the removed server
// id, unless a server was added again under that name.
func (a *restAPI) deleteMCPServerDownloads(id string) (deleted bool) {
	ctx, cancel := context.WithTimeout(context.Background(), mcpRemovalCleanupLimit)
	defer cancel()
	if err := a.mcpServerCleanup(id).DeleteDownloads(ctx); err != nil {
		logsafeError("rest: downloads of a removed mcp server not deleted", "server", id, "error", err)
		return false
	}
	return true
}

// finishMCPServerRemoval finishes what an earlier removal of server id left.
// It removes no server: when one is configured under that name, it was added
// again, and nothing is changed.
func (a *restAPI) finishMCPServerRemoval(w http.ResponseWriter, r *http.Request, id string) {
	a.configMu.Lock()
	configured, err := config.StoredMCPServerNames(a.configPath())
	a.configMu.Unlock()
	switch {
	case err != nil:
		logsafeError("rest: finish the removal of an mcp server: settings not read", "server", id, "error", err)
		jsonErrCode(w, http.StatusInternalServerError,
			"nothing was changed, because the settings could not be read; try again to finish the removal", mcpRemovalUnfinishedCode)
	case slices.Contains(configured, id):
		jsonErrCode(w, http.StatusConflict,
			fmt.Sprintf("a server named %q is set up, so it stays; nothing was changed", id), mcpConfiguredCode)
	case !a.repeatMCPServerRemoval(w, r, id):
		w.WriteHeader(http.StatusNoContent)
	}
}

// repeatMCPServerRemoval finishes what an earlier removal of server id, which
// is not configured, left and answers the request. It returns false, without
// an answer, when nothing is left.
func (a *restAPI) repeatMCPServerRemoval(w http.ResponseWriter, r *http.Request, id string) (answered bool) {
	unfinished := a.mcpServerCleanup(id).Unfinished()
	var left []string
	if unfinished {
		left = a.cleanUpRemovedMCPServer(r.Context(), id, config.MCPServerConfig{})
	}
	waiting, reloadErr := a.retryReloadOfRemoval(id)
	if !unfinished && !waiting {
		return false
	}
	writeMCPServerRemoved(w, id, nil, left, reloadErr)
	return true
}

// writeMCPServerRemoved answers a removal that is saved. agents are the ones
// it changed, left is what could not be done, and reloadErr says that the
// running agents could not be refreshed.
func writeMCPServerRemoved(w http.ResponseWriter, id string, agents, left []string, reloadErr error) {
	if reloadErr != nil {
		logsafeError("rest: delete mcp server: agents not reloaded", "id", id, "agent_ids", agents, "error", reloadErr)
	}
	switch {
	case len(left) == 0 && reloadErr == nil:
		jsonOK(w, map[string]string{"status": "removed", "id": id})
		return
	case len(left) == 0:
		jsonErrCode(w, http.StatusInternalServerError, mcpRemovedNotReloadedText, mcpRemovalUnfinishedCode)
		return
	case reloadErr != nil:
		left = append(left, "the running agents could not be refreshed")
	}
	what := left[len(left)-1]
	if others := left[:len(left)-1]; len(others) > 0 {
		what = strings.Join(others, ", ") + " and " + what
	}
	jsonErrCode(w, http.StatusInternalServerError,
		"the server was removed, but "+what+"; try again to finish", mcpRemovalUnfinishedCode)
}

// writeUnreadableAgentRecords answers a removal refused because agent
// records cannot be read, naming their files. It reports whether err was one.
func writeUnreadableAgentRecords(w http.ResponseWriter, err error) bool {
	var unreadable *agentstore.UnreadableRecordsError
	if !errors.As(err, &unreadable) {
		return false
	}
	files := make([]string, 0, len(unreadable.IDs))
	for _, id := range unreadable.IDs {
		files = append(files, filepath.Join(agentstore.RecordsDir(""), id+".json"))
	}
	jsonErr(w, http.StatusInternalServerError, fmt.Sprintf(
		"nothing was saved and mcp server %q was not removed, because these agent files in the data folder cannot be read: %s; repair or remove them, then try again",
		unreadable.Server, strings.Join(files, ", ")))
	return true
}

// mergeConfigBody merges a PUT /api/v1/config body into the config.json
// document m, one level deep: a section's named keys are replaced, its other
// keys stay.
func mergeConfigBody(m map[string]any, updates map[string]json.RawMessage) error {
	for k, v := range updates {
		var parsed any
		if err := json.Unmarshal(v, &parsed); err != nil {
			return fmt.Errorf("invalid value for %q: %w", k, err)
		}
		// Issue #638: strip GET round-trip placeholders from any
		// tools.mcp.servers.<name>.headers in this write, so a
		// whole-config read-modify-write never persists "[redacted]" as a
		// literal (the live value stays under header_refs). Runs after the
		// literal-value guard of updateConfig, so anything still standing
		// here is a placeholder or an empty string.
		dropRedactedMCPServerHeaderValues(parsed)
		// S-01: the read-only gateway.log_level_env_override is never stored.
		dropReadOnlyConfigFields(k, parsed)
		// Deep merge maps; replace scalars/arrays.
		if existingMap, ok := m[k].(map[string]any); ok {
			if newMap, ok := parsed.(map[string]any); ok {
				for nk, nv := range newMap {
					existingMap[nk] = nv
				}
				continue // merged into existing map
			}
		}
		m[k] = parsed
	}
	return nil
}

// saveConfigBody saves a PUT /api/v1/config body through mutate and tries the
// reload again that an earlier removal of an MCP server still owes the running
// agents. A *configRefreshError means saved, but not in use yet; the next save
// tries the reload again.
func (a *restAPI) saveConfigBody(mutate func(m map[string]any) error, changed func() []configKeyPath) error {
	if _, err := a.safeUpdateConfigJSONRecorded(applyFailedSourceRefresh, mutate, changed); err != nil {
		return err
	}
	if err := a.reloadAgentsOfRemoval(false); err != nil {
		return &configRefreshError{err: fmt.Errorf("reload the agents of a removed mcp server: %w", err)}
	}
	return nil
}

// refuseLeftOutMCPServers refuses a PUT /api/v1/config body that would take
// configured MCP servers out of config.json: before is the document as
// stored, after the one with the body merged. Only a removal of its own also
// takes out what belongs to the server.
func refuseLeftOutMCPServers(before, after map[string]any) error {
	was, err := config.MCPServerNames(before)
	if err != nil {
		return err
	}
	stays, err := config.MCPServerNames(after)
	if err != nil {
		return err
	}
	var missing []string
	for _, name := range was {
		if !slices.Contains(stays, name) {
			missing = append(missing, strconv.Quote(name))
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return &requestRefusalError{msg: "nothing was saved, because these tool servers are missing from the new settings: " +
		strings.Join(missing, ", ") + "; send them along, or remove a tool server with Remove (DELETE /api/v1/mcp-servers/{id})"}
}
