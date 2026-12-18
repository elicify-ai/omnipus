package omnpkg_test

// b4_connector_kind_helpers_test.go — shared helpers of the connector kind
// tests (spec-b4 B4T-01 to B4T-07): an in-memory payload, bundle elements
// built from records, and a fake Host with the B4C-29 credential use check.

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"sort"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// memPayload is an in-memory PayloadSource.
type memPayload map[string][]byte

func (p memPayload) Open(path string) (io.ReadCloser, error) {
	raw, ok := p[path]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(raw)), nil
}

func (p memPayload) Size(path string) (int64, bool) {
	raw, ok := p[path]
	return int64(len(raw)), ok
}

func (p memPayload) Paths() []string {
	out := make([]string, 0, len(p))
	for k := range p {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// connectorElement puts rec into payload as the bundle writer would and
// returns its manifest element.
func connectorElement(t *testing.T, payload memPayload, rec omnpkg.ConnectorRecord) omnpkg.ManifestElement {
	t.Helper()
	raw, err := json.Marshal(rec)
	require.NoError(t, err)
	sid := omnpkg.ConnectorSourceID(rec.Name)
	path := "omnipus/connectors/" + sid + ".json"
	payload[path] = raw
	return omnpkg.ManifestElement{
		Type: omnpkg.ElementTypeConnector, Schema: 1, SourceID: sid, Name: rec.Name,
		Files: []string{path}, Bytes: int64(len(raw)), Ref: "connector:" + sid,
	}
}

func stdioRecord(name string, env ...string) omnpkg.ConnectorRecord {
	if env == nil {
		env = []string{}
	}
	return omnpkg.ConnectorRecord{Schema: 1, Name: name, Type: omnpkg.ConnectorTypeStdio, Command: "npx", Args: []string{"-y", "mcp-server-github"}, EnvNames: env, HeaderNames: []string{}}
}

func connectorKindUnderTest(t *testing.T) omnpkg.ItemKind {
	t.Helper()
	k, ok := omnpkg.KindOf(omnpkg.ElementTypeConnector)
	require.True(t, ok, "the connector kind registers itself")
	return k
}

// credHost adds Host.CredentialInUse (B4C-29, request R4) to the fake Host.
type credHost struct {
	*fakeHost
	InUse    map[string]bool
	InUseErr error
	// DeleteErr, when set, fails DeleteCredentials with nothing deleted.
	DeleteErr error
}

func (h *credHost) DeleteCredentials(names []string) (omnpkg.WriteResult, error) {
	if h.DeleteErr != nil {
		return omnpkg.WriteResult{Persistence: omnpkg.PersistenceNone}, h.DeleteErr
	}
	return h.fakeHost.DeleteCredentials(names)
}

func (h *credHost) CredentialInUse(name string) (bool, error) {
	if h.InUseErr != nil {
		return false, h.InUseErr
	}
	return h.InUse[name], nil
}

func newCredHost(t *testing.T) *credHost {
	t.Helper()
	h := &credHost{fakeHost: newFakeHost(t), InUse: map[string]bool{}}
	h.Config.Tools.MCP.Servers = map[string]config.MCPServerConfig{}
	return h
}

// lastCheckpoint is the newest checkpoint of ref.
func lastCheckpoint(t *testing.T, h *fakeHost, ref string) omnpkg.JournalItem {
	t.Helper()
	for i := len(h.Checkpoints) - 1; i >= 0; i-- {
		if h.Checkpoints[i].Ref == ref {
			return h.Checkpoints[i]
		}
	}
	t.Fatalf("no checkpoint of %s", ref)
	return omnpkg.JournalItem{}
}

func fingerprint(t *testing.T, name string, c config.MCPServerConfig) string {
	t.Helper()
	fp, err := omnpkg.ConnectorEntryFingerprint(name, c)
	require.NoError(t, err)
	return fp
}
