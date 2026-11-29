package upgradefix

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// Relative paths inside the data folder.
const (
	ConfigRel = "config.json"
	MiaRel    = "entities/agents/mia.json"
	JimRel    = "entities/agents/jim.json"
	RayRel    = "entities/agents/ray.json"
	// UnrelatedRel is a file no upgrade may touch.
	UnrelatedRel     = "unrelated/retain.bin"
	UnrelatedContent = "DO-NOT-REWRITE-9Z\n"
)

// AgentRels lists the three agent records of the S-110 fixture.
var AgentRels = []string{JimRel, MiaRel, RayRel}

// Skill identities (the text of each skill folder's .omnipus-identity).
const (
	PlanIdentity         = "11111111-2222-3333-4444-555555555555"
	DeepResearchIdentity = "66666666-7777-8888-9999-000000000000"
)

// The S-110 pre-release files, literal (final spec Scenario S-110 Given and
// Dataset D13): global Skill deny, old trust word, compressed on, three agents.
// Mia holds her own Skill ask and is granted plan; Jim and Ray hold the seeded
// Skill allow, Jim is granted deep-research. They are never marshalled from
// production structs: a struct round trip could erase the exact old values.
const (
	OldConfig = `{"version":1,"agents":{"defaults":{"max_tool_iterations":3}},"sandbox":{"tool_policies":{"Skill":"deny","bash":"ask","edit_skill":"deny"},"skill_trust":"warn_unverified","god_mode":false},"tools":{"manifest":{"compressed":true,"preview_all_lazy":false},"mcp":{"discovery":{"enabled":true},"servers":{}}}}`
	OldMia    = `{"id":"mia","name":"Mia","skills":["plan"],"skill_grants":{"plan":"` + PlanIdentity + `"},"tools":{"builtin":{"policies":{"Skill":"ask","edit_skill":"deny"}}}}`
	OldJim    = `{"id":"jim","name":"Jim","skills":["deep-research"],"skill_grants":{"deep-research":"` + DeepResearchIdentity + `"},"tools":{"builtin":{"policies":{"Skill":"allow","edit_skill":"deny"}}}}`
	OldRay    = `{"id":"ray","name":"Ray","skills":[],"tools":{"builtin":{"policies":{"Skill":"allow","edit_skill":"deny"}}}}`
)

// Home is one seeded data folder and the real project folder mounted on W1.
type Home struct {
	Dir   string // the data folder ($OMNIPUS_HOME)
	Mount string // W1's project folder, outside the data folder
}

// Path returns the absolute path of a slash-separated path inside the folder.
func (h *Home) Path(rel string) string { return filepath.Join(h.Dir, filepath.FromSlash(rel)) }

// Write stores a file (creating its folders) with mode 0600.
func (h *Home) Write(t testing.TB, rel, content string) {
	t.Helper()
	path := h.Path(rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("fixture: create folder for %s: %v", rel, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("fixture: write %s: %v", rel, err)
	}
}

// Read returns a file's raw bytes.
func (h *Home) Read(t testing.TB, rel string) []byte {
	t.Helper()
	raw, err := os.ReadFile(h.Path(rel))
	if err != nil {
		t.Fatalf("read actual persisted %s: %v", rel, err)
	}
	return raw
}

// Exists reports whether a path exists (a symlink counts as itself).
func (h *Home) Exists(rel string) bool {
	_, err := os.Lstat(h.Path(rel))
	return err == nil
}

// JSON parses a stored file into a generic object.
func (h *Home) JSON(t testing.TB, rel string) map[string]any {
	t.Helper()
	return ParseObject(t, rel, h.Read(t, rel))
}

// RemoveAll deletes a path inside the folder (fixture setup only).
func (h *Home) RemoveAll(t testing.TB, rel string) {
	t.Helper()
	if err := os.RemoveAll(h.Path(rel)); err != nil {
		t.Fatalf("fixture: remove %s: %v", rel, err)
	}
}

// ParseObject parses raw JSON into an object, failing with the label.
func ParseObject(t testing.TB, label string, raw []byte) map[string]any {
	t.Helper()
	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatalf("parse actual persisted %s: %v\n%s", label, err, raw)
	}
	return object
}

// Child returns the object stored under key, or nil when it is not an object.
func Child(parent map[string]any, key string) map[string]any {
	value, _ := parent[key].(map[string]any)
	return value
}

// Path walks keys down nested objects and returns the value (nil when absent).
func Path(root map[string]any, keys ...string) any {
	var current any = root
	for _, key := range keys {
		object, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = object[key]
	}
	return current
}

// StringMap returns an object's members as strings (non-string members are
// reported as their JSON text, so a wrong type is visible in a comparison).
func StringMap(object map[string]any) map[string]string {
	out := map[string]string{}
	for key, value := range object {
		if text, ok := value.(string); ok {
			out[key] = text
			continue
		}
		raw, _ := json.Marshal(value)
		out[key] = string(raw)
	}
	return out
}

// SeedS110 writes the literal pre-release folder of Scenario S-110: the old
// config.json and three old agent records, installed skills plan and
// deep-research (each with its identity file), workspace W1 (Mia in its core
// team) with a real mounted project folder holding the project skill notes,
// and one unrelated file. t.Setenv points OMNIPUS_HOME at the folder for the
// in-process pieces of the fixture (workspace records).
func SeedS110(t testing.TB) *Home {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(config.EnvHome, dir)
	h := &Home{Dir: dir}
	h.Write(t, ConfigRel, OldConfig)
	h.Write(t, MiaRel, OldMia)
	h.Write(t, JimRel, OldJim)
	h.Write(t, RayRel, OldRay)
	h.InstallSkill(t, "plan", PlanIdentity)
	h.InstallSkill(t, "deep-research", DeepResearchIdentity)
	h.Write(t, UnrelatedRel, UnrelatedContent)
	h.SeedWorkspaceW1(t)
	return h
}

// SeedWorkspaceW1 adds workspace W1 (Mia in its core team) with a real mounted
// project folder, outside the data folder, that holds the project skill notes.
// Used by the S-110 fixture and by the S-133 comparison, so both start from
// the same user content.
func (h *Home) SeedWorkspaceW1(t testing.TB) {
	t.Helper()
	mount, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("fixture: resolve the project folder: %v", err)
	}
	h.Mount = mount
	h.AddProjectSkill(t, "notes")
	if err := workspace.SaveRecord(h.Dir, workspace.Workspace{
		ID: "w1", Name: "W1", Status: "active", CoreTeam: []string{"mia"},
		CreatedAt: "2026-11-22T00:00:00Z", UpdatedAt: "2026-11-22T00:00:00Z",
	}); err != nil {
		t.Fatalf("fixture: save workspace W1: %v", err)
	}
	if _, warning, err := workspace.CreateMount(h.Dir, "w1", "project", mount); err != nil || warning != "" {
		t.Fatalf("fixture: mount W1's project folder: warning=%q err=%v", warning, err)
	}
	if roots := workspace.AllowedMountRoots(h.Dir, "w1"); len(roots) != 1 || roots[0] != mount {
		t.Fatalf("fixture: actual protected workspace mount: got %v, want [%s]", roots, mount)
	}
}

// InstallSkill writes an installed skill folder with its identity file.
func (h *Home) InstallSkill(t testing.TB, slug, identity string) {
	t.Helper()
	h.Write(t, "skills/"+slug+"/SKILL.md", "---\nname: "+slug+"\ndescription: S110 literal old fixture.\n---\n\nLEGACY-"+slug+"-9Z\n")
	h.Write(t, "skills/"+slug+"/.omnipus-identity", identity+"\n")
}

// AddProjectSkill adds a project skill folder to W1's mounted project folder.
func (h *Home) AddProjectSkill(t testing.TB, name string) {
	t.Helper()
	dir := filepath.Join(h.Mount, ".claude", "skills", name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("fixture: create project skill %s: %v", name, err)
	}
	body := "---\nname: " + name + "\ndescription: S110 mounted project.\n---\n\nPROJECT-" + strings.ToUpper(name) + "-9Z\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o600); err != nil {
		t.Fatalf("fixture: write project skill %s: %v", name, err)
	}
}

// RemoveProjectSkill removes a project skill folder from W1's project folder.
func (h *Home) RemoveProjectSkill(t testing.TB, name string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(h.Mount, ".claude", "skills", name)); err != nil {
		t.Fatalf("fixture: remove project skill %s: %v", name, err)
	}
}
