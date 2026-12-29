//go:build goolm && stdjson

package gateway

// Test 77 of the Skills & Tools redesign (#1963, epic #1519 page F).
// TestVisibilityStartingLevels_FreshInstall: BDD S-136 and Dataset D7.
//
// Oracle: the frozen spec (a6fff3715) and nothing else. S-136: given "a fresh install of this release
// with no stored level for <item>", when "Omnipus first starts", then "<item> shows <level> on Skills
// & Tools and is presented at that level in Mia's next request", and "a second start writes nothing".
// Dataset D7 ("Starting levels of a fresh install") lists the items and the levels; C-1 says what each
// level means in a request and C-6 names the tools of the full list.
//
// What runs. Four real starts of one empty data folder (nsBootWith: logging and data model, config,
// roster, skill permissions, agent loop) with a recording model transport, the only fake:
//  1. the first start, with the steps the gateway runs right after the loop exists and a real chat
//     needs: the served-folder registry, without which no agent holds serve_web (slvWireWebServe), and
//     the default workspace, the session stores and the minted boot epoch, without which Mia's chat is
//     refused (slvWireTurnServices). Then the screen (GET /security/permissions through the real
//     handler, which is what Skills & Tools reads) and two real new chats of Mia, one plain and one in
//     which the model asks ToolSearch to load serve_web and browser_evaluate;
//  2. the second start, under a write watcher: it reads the screen and does nothing else;
//  3. a third start adds an MCP server through the real REST handler (its command is installed
//     nowhere, so no start spawns a child);
//  4. a fourth start reads the screen again.
//
// Rows (each expected value is the spec's; none was read off the code):
//   - D7 row 1, read_file and the other 35 tools of the full list: the screen shows full and the
//     request carries the complete definition of the tool (C-1: "Its complete definition is sent every
//     turn; callable at once").
//   - D7 row 2, serve_web: the screen shows name_and_description; the request carries no definition and
//     lists the tool as one line with its name and the first line of its description, at most 140
//     characters (C-1: "Listed as one line: name and the first line of its description (at most 140
//     characters); loaded through ToolSearch before use"). Mia holds serve_web: the shared core of
//     ADR-090's role inventory grants her every non-deny entry of a custom agent's tool seed.
//   - D7 row 3, browser_evaluate and every other static tool outside the full list, serve_web,
//     create_image and ToolSearch: the screen shows hidden. The request half is read on
//     browser_evaluate, the spec's own example: no definition, no line, and a ToolSearch load
//     still brings its definition (C-1: "Not listed; ToolSearch can still find and load it").
//   - Image spec FR-02 and ADR-20261227 D1, create_image: the screen shows name_and_description,
//     its own starting level alongside serve_web's D7 row 2 level.
//   - D7 row 4, a service added later: the screen shows hidden under its server key mcp_<server>_*
//     after the next start. The read right after the add is reported, not asserted: the spec says the
//     level is stored per server and does not say whether the add or the next start stores it.
//   - D7 row 5, every skill: the screen shows name_and_description, and Mia's menu lists one of her
//     skills with its name and description and none of its instructions (C-1: "Listed in the skill
//     menu with name and description").
//   - D7 row 6, ToolSearch: it is in every normal request ("locked full; offered in every normal
//     request"). The screen half of the row is served by the tool registry route, which a partial start
//     has no wired registry for, so it is not asserted here.
//   - D7 row 7, the second start: config.json, the file the levels are stored in, is not replaced, keeps
//     its bytes and its modification time, and the screen shows the same levels.
//
// Instruments. Every absence is read next to a presence that the same capture shows: the capture carries
// the person's message and the tool list of a plain chat (read_file), the previewed tool is listed in
// the request that lacks the hidden one, and both are then loaded by name and appear in the next
// request of the same chat. A plain new chat has no goal, so it is not the goal-narrowed first
// request that the levels do not shape (C-6); the read_file definition in the capture shows that.
//
// What is not asserted (UNVERIFIED, so a green is not read wider than it is): that nothing at all is
// written outside config.json (the other atomic writes of the second start are logged for the report),
// the request half of row 4 (a service that cannot connect has no tool to present), the screen half of
// row 6, and the shape of the listing and of the skill menu beyond what an entry must carry (the spec
// fixes neither the separator, nor the category headings, nor the element names).
//
// Status. One run at the tree this was written against (65610d702): all seven rows green on arrival.
// The heal that gives a tool, a service or a skill with no stored level its starting level exists
// (pkg/skillperm/selfheal.go::healSkillMaps with config.FreshInstallToolLevel) and so does the
// level-aware renderer of the tools listing (pkg/tools/manifest_levels.go::LevelManifestLine). This is
// a regression pin written from the spec and never seen red: it is not a RED proof, and its failability
// is for the mutation probes of CHECK. A red row after a later change marks a gap between the oracle
// and the tree and is classified (product defect, my defect, spec gap) before anything is edited.

import (
	"bytes"
	"context"
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
)

const (
	slvAgent       = "mia"
	slvPrompt      = "SLV-HELLO"
	slvFullTool    = "read_file"        // D7 row 1: one of the tools of the full list
	slvPreviewed   = "serve_web"        // D7 row 2
	slvCreateImage = "create_image"     // image spec FR-02: starts at name_and_description
	slvHiddenTool  = "browser_evaluate" // D7 row 3, the example the spec names
	slvInfraTool   = "ToolSearch"       // D7 row 6
	slvSkillSlug   = "interview"        // a built-in skill that Mia holds (D7 row 5)
	// slvMaxDescription is C-1's cap on a described line.
	slvMaxDescription = 140
)

var (
	slvSkillEntry       = regexp.MustCompile(`(?s)<skill>.*?</skill>`)
	slvSkillDescription = regexp.MustCompile(`(?s)<description>(.*?)</description>`)
	slvSkillName        = regexp.MustCompile(`<name>([^<]*)</name>`)
)

// slvRequest is one request that the loop sent the model: its messages and the tool definitions it carried.
type slvRequest struct {
	msgs []providers.Message
	defs []providers.ToolDefinition
}

// slvModel is the model transport of the start, the process edge: it records every request and answers
// the scripted responses first (only to a request that carries tool definitions, so a side call of the
// loop cannot take one), then "done". Everything the test judges is real.
type slvModel struct {
	mu    sync.Mutex
	queue []*providers.LLMResponse
	reqs  []slvRequest
}

func (m *slvModel) GetDefaultModel() string { return "slv-test-model" }

func (m *slvModel) Chat(
	_ context.Context, messages []providers.Message, defs []providers.ToolDefinition, _ string, _ map[string]any,
) (*providers.LLMResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reqs = append(m.reqs, slvRequest{
		msgs: append([]providers.Message(nil), messages...),
		defs: append([]providers.ToolDefinition(nil), defs...),
	})
	if len(defs) > 0 && len(m.queue) > 0 {
		next := m.queue[0]
		m.queue = m.queue[1:]
		return next, nil
	}
	return &providers.LLMResponse{Content: "done"}, nil
}

// text is everything the model reads in the request except the tool definitions: every message and
// every structured system block.
func (r slvRequest) text() string {
	var b strings.Builder
	for _, m := range r.msgs {
		b.WriteString(m.Content)
		b.WriteByte('\n')
		for _, part := range m.SystemParts {
			b.WriteString(part.Text)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// defNamed returns the definition of name that the request carries.
func (r slvRequest) defNamed(name string) (providers.ToolDefinition, bool) {
	for _, d := range r.defs {
		if d.Function.Name == name {
			return d, true
		}
	}
	return providers.ToolDefinition{}, false
}

// defNames lists the tool names the request carries, for failure messages.
func (r slvRequest) defNames() []string {
	names := make([]string, 0, len(r.defs))
	for _, d := range r.defs {
		names = append(names, d.Function.Name)
	}
	sort.Strings(names)
	return names
}

// listing returns the lines of the request that list name: a line that starts with the name once its
// indentation and its list bullet are removed, and does not go on with another character of a name.
func (r slvRequest) listing(name string) []string {
	var out []string
	for _, line := range strings.Split(r.text(), "\n") {
		line = strings.TrimPrefix(strings.TrimSpace(line), "- ")
		rest, found := strings.CutPrefix(line, name)
		if !found || slvContinuesName(rest) {
			continue
		}
		out = append(out, line)
	}
	return out
}

// slvContinuesName reports whether rest goes on with a character of a tool name, which makes the line
// the line of a longer name.
func slvContinuesName(rest string) bool {
	if rest == "" {
		return false
	}
	c := rest[0]
	return c == '_' || c == '-' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// slvAskMia runs one real new chat of Mia and returns the requests of that chat that carried tool
// definitions, in order. script is what the model answers to its first requests.
func slvAskMia(t *testing.T, st *nsStart, model *slvModel, script ...*providers.LLMResponse) []slvRequest {
	t.Helper()
	return slvAsk(t, st, model, slvAgent, script...)
}

// slvAsk is slvAskMia for any agent a person can chat with.
func slvAsk(t *testing.T, st *nsStart, model *slvModel, agentID string, script ...*providers.LLMResponse) []slvRequest {
	t.Helper()
	loop := st.rc.agentLoop
	model.mu.Lock()
	first := len(model.reqs)
	model.queue = script
	model.mu.Unlock()
	meta, err := loop.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", agentID)
	require.NoError(t, err, "instrument: a new chat of %s", agentID)
	require.NoError(t, loop.GetSessionLifecycleStore().Persist(&session.LifecycleRecord{
		SessionID: meta.ID, Generation: 1, State: session.LifecycleRunning,
		AgentID: agentID, OwnerScopeKind: session.OwnerScopeHuman,
		Origin: &session.Origin{Kind: session.OriginKindChat},
	}), "instrument: the native record of the chat")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	_, err = loop.ProcessDirectWithChannelAs(ctx, agentID, slvPrompt, "agent:"+agentID+":session:"+meta.ID, "webchat", meta.ID)
	require.NoError(t, err, "the real turn of %s failed\nstart log:\n%s", agentID, st.logs)
	model.mu.Lock()
	defer model.mu.Unlock()
	var out []slvRequest
	for _, r := range model.reqs[first:] {
		if len(r.defs) > 0 {
			out = append(out, r)
		}
	}
	return out
}

// slvLoadCall is the answer of the model that asks ToolSearch to load tools by name.
func slvLoadCall(names ...string) *providers.LLMResponse {
	asAny := make([]any, len(names))
	for i, name := range names {
		asAny[i] = name
	}
	return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
		ID: "slv-load", Type: "function", Name: slvInfraTool, Arguments: map[string]any{"names": asAny},
	}}}
}

// slvFirstLineCapped is C-1's described line: the first line of the description, at most 140 characters.
func slvFirstLineCapped(description string) string {
	line, _, _ := strings.Cut(description, "\n")
	line = strings.TrimSpace(line)
	if r := []rune(line); len(r) > slvMaxDescription {
		line = strings.TrimSpace(string(r[:slvMaxDescription]))
	}
	return line
}

// slvWireWebServe gives the first start what the gateway gives its agent loop one step after the loop
// exists (pkg/gateway/gateway_boot.go::wireInteractiveServices): the shared registry of served folders.
// Only with that registry does every agent register serve_web (pkg/agent/loop_wire.go::
// wireTier13DepsLocked), and nsBootWith stops at the loop, so before this call Mia holds no serve_web.
// The dev-server registry and the egress proxy are left out: they change what a served folder can do,
// not whether Mia holds the tool.
func slvWireWebServe(t *testing.T, st *nsStart) {
	t.Helper()
	served := agent.NewServedSubdirs()
	t.Cleanup(served.Stop)
	st.rc.agentLoop.WireTier13Deps(agent.Tier13Deps{ServedSubdirs: served})
}

// slvWireTurnServices gives the first start the rest of what the gateway builds around its agent loop
// before anybody can chat, and what nsBootWith stops short of (pkg/gateway/gateway_boot.go):
//   - the default workspace of a fresh install with the built-in roster, through ensureDefaultWorkspace,
//     which the gateway calls with the first configured user as owner (none on a fresh install). Without
//     it Mia is a member of no workspace and her turn is refused (pkg/agent/workspace_reroot.go::
//     resolveTurnWorkDirOrRefuse);
//   - the lifecycle and inbox stores of the session plane and the boot epoch the gateway mints before it
//     serves, through installTestSessionLauncher, this package's copy of that boot step. Without the
//     lifecycle store the loop has none to hand out, and without the epoch a turn is refused
//     (pkg/agent/ordinary_execution_admission.go::admitOrdinarySessionExecution).
//
// installTestSessionLauncher also gives the task executor its launcher, which a chat of a person does
// not use. None of this touches a level, a skill or config.json.
func slvWireTurnServices(t *testing.T, st *nsStart) {
	t.Helper()
	require.NoError(t, ensureDefaultWorkspace(st.rc.homePath, "", st.rc.cfg), "instrument: the default workspace of the fresh install")
	installTestSessionLauncher(t, st.rc.agentLoop)
}

// slvToolDescription is the description that Mia's registry holds for a tool, the text a listing line
// has to carry the first line of. It also shows that the start registered the tool for Mia.
func slvToolDescription(t *testing.T, st *nsStart, name string) string {
	t.Helper()
	inst, ok := st.rc.agentLoop.GetRegistry().GetAgent(slvAgent)
	require.True(t, ok, "instrument: Mia is a registered agent of the start")
	tool, ok := inst.Tools.Get(name)
	require.True(t, ok, "instrument: the start registered %s for Mia, or her request cannot show it", name)
	return tool.Description()
}

// slvSkillFacts reads one built-in skill from the compiled-in package: its own description and the
// first line of its instructions, so the expected text is the shipped skill's and not the menu's.
func slvSkillFacts(t *testing.T, slug string) (description, instruction string) {
	t.Helper()
	dest := filepath.Join(t.TempDir(), slug)
	require.NoError(t, skills.ExportEmbeddedPackage(slug, dest), "instrument: export the built-in skill %s", slug)
	raw, err := os.ReadFile(filepath.Join(dest, "SKILL.md"))
	require.NoError(t, err, "instrument: read SKILL.md of %s", slug)
	fences := 0
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "---":
			fences++
		case fences == 1 && strings.HasPrefix(line, "description:"):
			description = strings.TrimSpace(strings.TrimPrefix(line, "description:"))
		case fences >= 2 && instruction == "" && trimmed != "" && !strings.HasPrefix(trimmed, "#"):
			instruction = trimmed
		}
	}
	require.NotEmpty(t, description, "instrument: %s carries a description in its front matter", slug)
	require.GreaterOrEqual(t, len(instruction), 40, "instrument: %s carries instructions long enough to look for in a request", slug)
	return description, instruction
}

// slvMenuEntry returns the description that the skill menu of the request gives one skill. The <skill>
// element is the menu's shape today, not the spec's: what the spec fixes is what an entry carries.
func slvMenuEntry(text, slug string) (description string, ok bool) {
	for _, entry := range slvSkillEntry.FindAllString(text, -1) {
		if !strings.Contains(entry, "<name>"+slug+"</name>") {
			continue
		}
		if m := slvSkillDescription.FindStringSubmatch(entry); m != nil {
			return html.UnescapeString(m[1]), true
		}
		return "", true
	}
	return "", false
}

// slvMenuSlugs lists the skills that the menu of the request names, for failure messages.
func slvMenuSlugs(text string) []string {
	var out []string
	for _, entry := range slvSkillEntry.FindAllString(text, -1) {
		if m := slvSkillName.FindStringSubmatch(entry); m != nil {
			out = append(out, m[1])
		}
	}
	sort.Strings(out)
	return out
}

// slvMismatches lists name=level for every name whose level on the screen is not want.
func slvMismatches(levels map[string]gen.ModelVisibility, names []string, want gen.ModelVisibility) []string {
	var out []string
	for _, name := range names {
		if got := levels[name]; got != want {
			out = append(out, fmt.Sprintf("%s=%q", name, got))
		}
	}
	sort.Strings(out)
	return out
}

// slvOtherStaticTools is every registered builtin outside the full list, serve_web,
// create_image and ToolSearch: D7 row 3's every other static tool.
func slvOtherStaticTools() []string {
	except := map[string]bool{slvPreviewed: true, slvCreateImage: true, slvInfraTool: true}
	for _, name := range d7Row18FullTools {
		except[name] = true
	}
	var out []string
	for name := range buildKnownBuiltinToolNames() {
		if !except[name] {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// slvWatchWrites records the path of every atomic file write until restore is called.
func slvWatchWrites() (written func() []string, restore func()) {
	var mu sync.Mutex
	var paths []string
	restore = fileutil.SetWriteFaultForTest(func(path string, _ []byte) error {
		mu.Lock()
		defer mu.Unlock()
		paths = append(paths, path)
		return nil
	})
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), paths...)
	}, restore
}

// slvFirstStart is what the first start of the fresh folder showed and sent.
type slvFirstStart struct {
	screen        gen.PermissionSettings
	plain, loaded []slvRequest // a new chat in which nothing is loaded; a new chat in which the model loads two tools
	previewedDesc string       // the description of serve_web in Mia's registry
}

func slvRunFirstStart(t *testing.T, h *upgradefix.Home, model *slvModel) slvFirstStart {
	t.Helper()
	st := nsBootWith(t, h.Dir, model)
	defer st.stop()
	slvWireWebServe(t, st)
	slvWireTurnServices(t, st)
	out := slvFirstStart{screen: uwPermissions(t, st.api)}
	out.previewedDesc = slvToolDescription(t, st, slvPreviewed)
	slvToolDescription(t, st, slvHiddenTool) // instrument: Mia's registry holds it, so a ToolSearch load can find it
	out.plain = slvAskMia(t, st, model)
	out.loaded = slvAskMia(t, st, model, slvLoadCall(slvPreviewed, slvHiddenTool))
	return out
}

// slvSecondStart is what the second start of the same folder did to the file the levels live in.
type slvSecondStart struct {
	before, after       []byte
	beforeMod, afterMod time.Time
	configWrites        []string // atomic writes of config.json during the start
	otherWrites         []string // every other atomic write during the start (reported, not asserted)
	screen              gen.PermissionSettings
}

func slvRunSecondStart(t *testing.T, h *upgradefix.Home, model *slvModel) slvSecondStart {
	t.Helper()
	cfgPath := h.Path(upgradefix.ConfigRel)
	var out slvSecondStart
	var err error
	out.before, err = os.ReadFile(cfgPath)
	require.NoError(t, err, "S-136: the first start left config.json, the file the levels are stored in")
	info, err := os.Stat(cfgPath)
	require.NoError(t, err)
	out.beforeMod = info.ModTime()
	written, restore := slvWatchWrites()
	defer restore()
	st := nsBootWith(t, h.Dir, model)
	out.screen = uwPermissions(t, st.api)
	st.stop() // joins the background writers of the start, so none of them is missed
	restore()
	for _, path := range written() {
		if filepath.Clean(path) == filepath.Clean(cfgPath) {
			out.configWrites = append(out.configWrites, path)
		} else {
			out.otherWrites = append(out.otherWrites, path)
		}
	}
	out.after, err = os.ReadFile(cfgPath)
	require.NoError(t, err)
	info, err = os.Stat(cfgPath)
	require.NoError(t, err)
	out.afterMod = info.ModTime()
	return out
}

// slvServerStarts is what the screen showed about a service added after the first start.
type slvServerStarts struct {
	immediate gen.PermissionSettings // right after the add, in the same start
	restarted gen.PermissionSettings // after the next start
}

func slvRunServerStarts(t *testing.T, h *upgradefix.Home, model *slvModel) slvServerStarts {
	t.Helper()
	var out slvServerStarts
	st := nsBootWith(t, h.Dir, model)
	body := `{"name":"` + nsServer + `","transport":"stdio","command":"` + nsServerCommand + `"}`
	handler := st.api.configSnapshotMiddleware(http.HandlerFunc(st.api.HandleMCPServers))
	w := nsCall(handler.ServeHTTP, http.MethodPost, "/api/v1/mcp-servers", body)
	require.Equal(t, http.StatusCreated, w.Code, "instrument: add the service %s later: %s\nstart log:\n%s", nsServer, w.Body.String(), st.logs)
	out.immediate = uwPermissions(t, st.api)
	st.stop()
	st = nsBootWith(t, h.Dir, model)
	out.restarted = uwPermissions(t, st.api)
	st.stop()
	return out
}

// TestVisibilityStartingLevels_FreshInstall (order 77).
// Traces to: BDD S-136; Dataset D7 rows 1-7; spec C-1, C-6.
func TestVisibilityStartingLevels_FreshInstall(t *testing.T) {
	nsGuardProcess(t)
	h := &upgradefix.Home{Dir: t.TempDir()}
	model := &slvModel{}
	first := slvRunFirstStart(t, h, model)
	second := slvRunSecondStart(t, h, model)
	later := slvRunServerStarts(t, h, model)

	require.NotEmpty(t, first.plain, "instrument: the plain chat sent the model no request with tool definitions")
	require.GreaterOrEqual(t, len(first.loaded), 2, "instrument: the chat that loads a tool makes a question and, after the load, an answer")
	req := first.plain[0]
	require.Contains(t, req.text(), slvPrompt, "instrument: the capture carries the person's message")
	_, haveFull := req.defNamed(slvFullTool)
	require.True(t, haveFull, "instrument: a plain new chat is not goal-narrowed (C-6), so its tool list carries %s; tools=%v", slvFullTool, req.defNames())

	t.Run("D7#1 the full list: screen full, definition in the request", func(t *testing.T) { slvRowFull(t, first, req) })
	t.Run("D7#2 serve_web: screen name_and_description, one line, no definition", func(t *testing.T) { slvRowPreviewed(t, first, req) })
	t.Run("D7#3 every other static tool: screen hidden, no line, loadable", func(t *testing.T) { slvRowHidden(t, first, req) })
	t.Run("D7#4 a service added later: hidden under its server key", func(t *testing.T) { slvRowServer(t, later) })
	t.Run("D7#5 every skill: screen name_and_description, name and description in the menu", func(t *testing.T) { slvRowSkills(t, first, req) })
	t.Run("D7#6 ToolSearch is offered in every normal request", func(t *testing.T) { slvRowInfra(t, first) })
	t.Run("D7#7 the second start writes nothing", func(t *testing.T) { slvRowSecondStart(t, first, second) })
}

func slvRowFull(t *testing.T, first slvFirstStart, req slvRequest) {
	assert.Empty(t, slvMismatches(first.screen.Visibility, d7Row18FullTools, gen.ModelVisibilityFull),
		"D7 row 1: each of the tools of the full list shows full on the screen")
	def, ok := req.defNamed(slvFullTool)
	require.True(t, ok)
	assert.NotEmpty(t, def.Function.Description, "C-1: the complete definition of %s is sent, its description included", slvFullTool)
	assert.NotEmpty(t, def.Function.Parameters, "C-1: the complete definition of %s is sent, its parameters included", slvFullTool)
}

func slvRowPreviewed(t *testing.T, first slvFirstStart, req slvRequest) {
	assert.Equal(t, gen.ModelVisibilityNameAndDescription, first.screen.Visibility[slvPreviewed],
		"D7 row 2: %s shows name_and_description on the screen", slvPreviewed)
	_, defined := req.defNamed(slvPreviewed)
	assert.False(t, defined, "C-1: at name_and_description %s is loaded through ToolSearch before use, so its definition is not sent", slvPreviewed)
	lines := req.listing(slvPreviewed)
	require.NotEmpty(t, lines, "C-1: %s is listed as one line, yet no line of the request starts with its name", slvPreviewed)
	want := slvFirstLineCapped(first.previewedDesc)
	require.NotEmpty(t, want, "instrument: %s has a description whose first line the listing must carry", slvPreviewed)
	var carrying []string
	for _, line := range lines {
		if strings.Contains(line, want) {
			carrying = append(carrying, line)
		}
	}
	assert.Len(t, carrying, 1, "C-1: exactly one line carries the name and the first line of the description (at most 140 characters) %q; lines of the name: %q", want, lines)
	afterLoad := first.loaded[len(first.loaded)-1]
	_, afterLoadDefined := afterLoad.defNamed(slvPreviewed)
	assert.True(t, afterLoadDefined, "C-1: after a ToolSearch load the definition of %s is sent; tools=%v", slvPreviewed, afterLoad.defNames())
}

func slvRowHidden(t *testing.T, first slvFirstStart, req slvRequest) {
	assert.Equal(t, gen.ModelVisibilityHidden, first.screen.Visibility[slvHiddenTool], "D7 row 3: %s shows hidden on the screen", slvHiddenTool)
	// create_image starts at name_and_description (image spec FR-02; ADR-20261227 D1).
	assert.Equal(t, gen.ModelVisibilityNameAndDescription, first.screen.Visibility[slvCreateImage],
		"image spec FR-02: %s shows name_and_description on the screen", slvCreateImage)
	assert.Empty(t, slvMismatches(first.screen.Visibility, slvOtherStaticTools(), gen.ModelVisibilityHidden),
		"D7 row 3: every static tool outside the full list, serve_web, create_image and ToolSearch shows hidden on the screen")
	require.NotEmpty(t, req.listing(slvPreviewed),
		"instrument: this very capture lists %s (D7 row 2), or the absences below prove nothing", slvPreviewed)
	_, defined := req.defNamed(slvHiddenTool)
	assert.False(t, defined, "C-1: hidden is not sent: no definition of %s in the request", slvHiddenTool)
	assert.Empty(t, req.listing(slvHiddenTool), "C-1: hidden is not listed: no line of %s in the request", slvHiddenTool)
	_, beforeLoad := first.loaded[0].defNamed(slvHiddenTool)
	require.False(t, beforeLoad, "instrument: the question of the loading chat does not carry %s yet", slvHiddenTool)
	afterLoad := first.loaded[len(first.loaded)-1]
	def, ok := afterLoad.defNamed(slvHiddenTool)
	assert.True(t, ok, "C-1: ToolSearch can still find and load a hidden tool, and its definition is sent after the load; tools=%v", afterLoad.defNames())
	assert.NotEmpty(t, def.Function.Parameters, "C-1: the loaded definition is complete")
}

func slvRowServer(t *testing.T, later slvServerStarts) {
	key := "mcp_" + nsServer + "_*"
	assert.Equal(t, gen.ModelVisibilityHidden, later.restarted.Visibility[key],
		"D7 row 4: a service added later shows hidden under its server key %s after the next start; levels=%v", key, later.restarted.Visibility)
	t.Logf("report (not asserted): right after the add the screen shows %q for %s", later.immediate.Visibility[key], key)
}

func slvRowSkills(t *testing.T, first slvFirstStart, req slvRequest) {
	assert.Empty(t, slvMismatches(first.screen.SkillVisibility, skills.DefaultSkillNames(), gen.ModelVisibilityNameAndDescription),
		"D7 row 5: every built-in skill shows name_and_description on the screen")
	description, instruction := slvSkillFacts(t, slvSkillSlug)
	listed, ok := slvMenuEntry(req.text(), slvSkillSlug)
	require.True(t, ok, "C-1: the skill menu of Mia lists %s, one of her skills; the menu names %v", slvSkillSlug, slvMenuSlugs(req.text()))
	assert.Equal(t, description, listed, "C-1: the menu entry of %s carries the description of the skill", slvSkillSlug)
	assert.NotContains(t, req.text(), instruction, "C-1: at name_and_description none of the instructions of %s is in the request", slvSkillSlug)
}

func slvRowInfra(t *testing.T, first slvFirstStart) {
	requests := append(append([]slvRequest{}, first.plain...), first.loaded...)
	require.NotEmpty(t, requests)
	for i, r := range requests {
		_, ok := r.defNamed(slvInfraTool)
		assert.True(t, ok, "D7 row 6: request %d carries %s; tools=%v", i+1, slvInfraTool, r.defNames())
	}
}

func slvRowSecondStart(t *testing.T, first slvFirstStart, second slvSecondStart) {
	assert.Empty(t, second.configWrites, "S-136: a second start writes nothing, yet it replaced config.json")
	assert.True(t, bytes.Equal(second.before, second.after),
		"S-136: a second start writes nothing, yet config.json changed:\nbefore:\n%s\nafter:\n%s", second.before, second.after)
	assert.True(t, second.beforeMod.Equal(second.afterMod),
		"S-136: the modification time of config.json moved from %v to %v", second.beforeMod, second.afterMod)
	assert.Equal(t, first.screen.Visibility, second.screen.Visibility, "the second start shows the tool levels the first one stored")
	assert.Equal(t, first.screen.SkillVisibility, second.screen.SkillVisibility, "the second start shows the skill levels the first one stored")
	t.Logf("report (not asserted): other atomic writes of the second start: %v", second.otherWrites)
}
