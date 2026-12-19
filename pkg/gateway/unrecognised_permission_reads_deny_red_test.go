//go:build goolm && stdjson

package gateway

// TestUnknownStoredPermission_ReadsAsDeny (order 76).
// Traces to: BDD S-135; Dataset D3 rows 1-13 and 19; spec C-3 ("Unrecognised stored values read as Deny"), FR-098.
//
// The oracle is the frozen spec (a6fff3715) and nothing else: every expected value below is a literal of
// that spec (Dataset D3, the C-3 meaning table), never what the code did. Row 76 of the spec's test table asks
// for real loads of config.json and of agent records, log capture, GET /security/permissions,
// GET /agents/{id}/tools and a real decision per row.
//
// One row is one subtest and runs like this. A fresh data folder is started once and stopped (that first start
// seeds the roster, the built-in skills and the heal), the recognised baseline is saved through the real PATCH
// route, and Mia is granted the unverified skill notes-helper (a custom skill with no install record, C-5) and the
// verified built-in plan. The row then stores its one unrecognised value by hand, in the file the spec names, and
// the folder is started again. The line the spec fixes is written ONCE PER PROCESS per file and key path (row 76;
// the Dataset D3 preamble's definition, CA 71b4284; the stale "1 line per load" row wording is superseded and is
// not used), so in that live start:
//   - the start itself is the process's FIRST load of the file that finds the value: it is judged to write the
//     row's sentence EXACTLY ONCE, at level Error, with the absolute file path and the key path, and no other
//     sentence of the family (urvAssertBoot);
//   - every later load in the same process (the direct config.LoadConfig after the boot, then the real loader of
//     the file — config.LoadConfig for config.json, the agent store for Mia's record — called twice) is judged
//     alone to go on without error and to write NO line (urvCheckLoads); any later line for the same file and
//     key path turns the test red;
//   - the value is read on the screen route (GET /security/permissions), on GET /agents/{id}/tools and through the
//     real get_agent tool, and decided on for real: a real new chat of Mia (or Jim) in which the model asks the
//     Skill tool to load a skill, the real install route, and the tool definitions each request carries;
//   - the file holding the value is byte-identical afterwards.
//
// The sentence of every line is this one, with the placeholders filled in (spec C-3, Dataset D3):
// "Unrecognised permission value in <file path> at <key path>; Omnipus treats it as Deny until it is saved again."
//
// Every refusal is read next to an acceptance of the same fixture. The control subtest runs the recognised
// baseline: no line, the skills load, the upload installs, the tools are offered. Inside a row, the skill that
// the value does not touch still loads, Jim (for Mia's own values) is unaffected, and a plain request is read for
// its tool list before an absent tool counts as absent. So a refusal cannot be a fixture that never worked.
//
// The partial start (nsBootWith stops at the agent loop) is wired with what a real turn needs
// (slvWireTurnServices). It has no reload pipeline, so a PATCH only changes the file: after a save the loop is not
// re-read, and the rows that save read the file instead.
//
// Not asserted, reported to team-lead: whether saving Skill allow clears a per-agent value (spec C-21 says that
// allow is accepted and not stored; row 19 says saving clears it) is a reading, not a literal; "the page shows it"
// is UAT.
//
// STATUS: RED proven by run U140 (2026-12-01T08:42Z, head 03090ce59 plus this file, uncommitted
// at run time): V1 narrow vet exit 0; T1 exit 1 with 13 named subtest failures and 3 passes
// (control, D3#5, D3#6). Every red is class (a) product defect against the frozen spec: no family
// log line exists anywhere, deny-expected reads return ask, allow or the stored word verbatim, and
// decisions follow the wrong reading. Saved failing run: ta/multi/U140/T1-urv.log.
//
// RE-AIM 2026-12-04 (S-135 CI red on f1359339, job-145288523842): after 1cb83ffb7 (ST-11
// once-per-process logging) the count shape changed, and the old helpers still judged the stale
// per-load shape — urvStart's pre-boot direct LoadConfig consumed the process's one line (proof
// run U141: /workspace/logs/skills-tools-1519f/s135-ta/U141-proof-s135a.log — PRELOAD markers
// around the ERR line at logger.go:564, BOOT-WRITES=0, exit 1), the boot asserted Positive
// against 0, and both checker loads expected the row's sentence against []. The helpers are
// re-aimed to the once-per-process oracle: the boot is the process's first load and expects the
// sentence exactly once (Equal 1); every later load, the direct call included, expects none.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
)

const (
	urvAgent    = "mia"
	urvOther    = "jim"
	urvCustom   = "notes-helper" // the unverified skill (a custom skill with no install record, C-5)
	urvBuiltin  = "plan"         // the verified skill (a built-in)
	urvUpload   = "urv-upload"   // a skill that the install route is asked to add
	urvMail     = "send_email"   // a tool every agent holds; its shipped global permission is ask
	urvReadTool = "read_file"    // the tool that proves a request carries tool definitions at all
	urvSkillTol = "Skill"        // the tool that loads a skill
	urvPrompt   = "URV-HELLO"
	urvCallID   = "urv-skill"
	urvConfig   = upgradefix.ConfigRel
	urvRecord   = upgradefix.MiaRel
	// urvCustomMarker is the line of the fixture skill's instructions (written by upgradefix.InstallSkill).
	urvCustomMarker = "LEGACY-" + urvCustom + "-9Z"
	// The sentence of the line, in two parts around the file path and the key path (spec C-3).
	urvFamily = "Unrecognised permission value in "
	urvTail   = "; Omnipus treats it as Deny until it is saved again."
	// urvTrustTail is the end of the C-3 meaning of a Deny load of an unverified skill; the skill comes first.
	urvTrustTail = "is unverified, and unverified skills are set to Deny in Skills & Tools."
	// urvPermissionTail is what a refusal for a skill whose permission is Deny has to name (spec: "the refusal names the setting").
	urvPermissionTail = "Deny"
)

var urvSlogLevel = regexp.MustCompile(`\blevel=([A-Za-z]+)`)

// urvStored is one value that a row stores by hand before the start: the file (slash path inside the data folder),
// the dotted key path, and the text stored there (it only serves to prove that no line carries it).
type urvStored struct {
	file string
	key  string
	text string
}

// urvLine is one log line of the Unrecognised-permission-value family, from either sink.
type urvLine struct {
	sink  string // "file" (the project log file of the data folder) or "slog"
	level string // lower case
	text  string // where the sentence is read from
	lower string // lower case, without time stamp and caller for the file sink: what the stored text is looked for in
	raw   string
}

// urvScan returns the family lines of the project log file lines and of the text that slog.Error wrote.
func urvScan(file []upgradefix.LogLine, slogText string) []urvLine {
	var out []urvLine
	for _, l := range file {
		if !strings.Contains(l.Raw, urvFamily) {
			continue
		}
		text := l.Message
		if !strings.Contains(text, urvFamily) {
			text = l.Raw
		}
		out = append(out, urvLine{sink: "file", level: l.Level, text: text, lower: l.Text(), raw: l.Raw})
	}
	for _, line := range strings.Split(slogText, "\n") {
		if !strings.Contains(line, urvFamily) {
			continue
		}
		level := "unknown"
		if m := urvSlogLevel.FindStringSubmatch(line); m != nil {
			level = strings.ToLower(m[1])
		}
		out = append(out, urvLine{sink: "slog", level: level, text: line, lower: strings.ToLower(line), raw: line})
	}
	return out
}

// urvSentenceOf cuts the sentence out of a line: from the family text to the end of the tail, when it has one.
func urvSentenceOf(l urvLine) string {
	i := strings.Index(l.text, urvFamily)
	if i < 0 {
		return l.text
	}
	rest := l.text[i:]
	if j := strings.Index(rest, urvTail); j >= 0 {
		return rest[:j+len(urvTail)]
	}
	return rest
}

// urvSentences is the sentence the spec fixes for each stored value, sorted; nil when there is none.
func urvSentences(h *upgradefix.Home, want []urvStored) []string {
	out := make([]string, 0, len(want))
	for _, w := range want {
		out = append(out, urvFamily+h.Path(w.file)+" at "+w.key+urvTail)
	}
	sort.Strings(out)
	return out
}

func urvShort(text string) string {
	if len(text) > 360 {
		return text[:360] + "..."
	}
	return text
}

// urvPrepare is phase 0 of every row. A fresh folder gets the unverified skill notes-helper, is started once (the
// first start of an install seeds the roster, the built-in skills and the heal), gets the recognised baseline
// through the real PATCH route (trust allow, both skills allow, send_email at level full so that a request carries
// its definition) and is stopped; Mia is then granted both skills through the agent store, which binds each grant to
// its folder.
func urvPrepare(t *testing.T) *upgradefix.Home {
	t.Helper()
	h := &upgradefix.Home{Dir: t.TempDir()}
	h.InstallSkill(t, urvCustom, "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee")
	st := nsBootWith(t, h.Dir, &slvModel{})
	baseline := `{"skill_trust":"allow","skill_policies":{"` + urvCustom + `":"allow","` + urvBuiltin + `":"allow"},` +
		`"visibility":{"` + urvMail + `":"full"}}`
	w := nsPatch(st.api, baseline)
	require.Equal(t, http.StatusOK, w.Code, "instrument: save the recognised baseline: %s\nstart log:\n%s", w.Body.String(), st.logs)
	st.stop()
	_, err := agentstore.New(h.Dir).Update(urvAgent, func(a *config.AgentConfig) error {
		a.Skills = append(a.Skills, urvCustom, urvBuiltin)
		return nil
	})
	require.NoError(t, err, "instrument: grant Mia the unverified skill %s and the verified skill %s", urvCustom, urvBuiltin)
	return h
}

// urvEdit changes one stored document by hand, as an operator editing the file would.
func urvEdit(t *testing.T, h *upgradefix.Home, rel string, mutate func(doc map[string]any)) {
	t.Helper()
	doc := h.JSON(t, rel)
	mutate(doc)
	h.Write(t, rel, upgradefix.Marshal(t, doc))
}

// urvStore writes each stored value into its file under its key path.
func urvStore(t *testing.T, h *upgradefix.Home, values ...urvStored) {
	t.Helper()
	byFile := map[string][]urvStored{}
	for _, v := range values {
		byFile[v.file] = append(byFile[v.file], v)
	}
	for file, list := range byFile {
		urvEdit(t, h, file, func(doc map[string]any) {
			for _, v := range list {
				upgradefix.Set(doc, v.text, strings.Split(v.key, ".")...)
			}
		})
	}
}

func urvSnapshot(t *testing.T, h *upgradefix.Home, rels ...string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for _, rel := range rels {
		out[rel] = h.Read(t, rel)
	}
	return out
}

// urvAssertUnchanged is the byte-identity of the Given of S-135: no start, load or read rewrites the file.
func urvAssertUnchanged(t *testing.T, h *upgradefix.Home, before map[string][]byte, label string) {
	t.Helper()
	for rel, was := range before {
		now := h.Read(t, rel)
		assert.True(t, bytes.Equal(was, now),
			"S-135 %s: %s is byte-identical after the start and every load (was %d bytes, now %d)", label, rel, len(was), len(now))
	}
}

// urvSession is one live start of a prepared folder after the row stored its values.
type urvSession struct {
	t          *testing.T
	h          *upgradefix.Home
	st         *nsStart
	model      *slvModel
	fileBefore int       // lines of the project log file before this start
	boot       []urvLine // the family lines the start itself wrote
	planText   string    // the first line of the instructions of the built-in plan skill
}

type urvMark struct{ file, slog int }

// urvStart starts the folder again. The judged start is the process's FIRST load of config.json that finds
// the stored value (row 76: the Error line is written once per process per file and key path), so no load may
// precede the boot — the previous direct config.LoadConfig before nsBootWith consumed that one line (it went to
// the console only, before the file sink and the slog capture exist; the proven cause of this test's red since
// 1cb83ffb7, proof run U141). The direct call after the boot still proves the load goes on with the value
// stored in it (S-135); as a later load it writes no line, which urvCheckLoads judges.
func urvStart(t *testing.T, h *upgradefix.Home) *urvSession {
	t.Helper()
	model := &slvModel{}
	before := len(upgradefix.ReadLogFile(t, uwLogFile(h.Dir)))
	st := nsBootWith(t, h.Dir, model)
	slvWireTurnServices(t, st)
	s := &urvSession{t: t, h: h, st: st, model: model, fileBefore: before}
	_, s.planText = slvSkillFacts(t, urvBuiltin)
	s.boot = s.since(urvMark{file: before})
	_, err := config.LoadConfig(h.Path(urvConfig))
	assert.NoError(t, err, "S-135: the load of config.json goes on with the value stored in it")
	return s
}

func (s *urvSession) mark() urvMark {
	return urvMark{file: len(upgradefix.ReadLogFile(s.t, uwLogFile(s.h.Dir))), slog: len(s.st.logs.String())}
}

func (s *urvSession) since(m urvMark) []urvLine {
	file := upgradefix.ReadLogFile(s.t, uwLogFile(s.h.Dir))
	if m.file > len(file) {
		m.file = len(file)
	}
	return urvScan(file[m.file:], s.st.logs.String()[m.slog:])
}

// dump lists every Error and Warn line written since the mark, from both sinks, so that a wrong count can be
// classified: a line with another text or level shows here and is not lost.
func (s *urvSession) dump(m urvMark) string {
	var out []string
	file := upgradefix.ReadLogFile(s.t, uwLogFile(s.h.Dir))
	if m.file > len(file) {
		m.file = len(file)
	}
	for _, l := range file[m.file:] {
		if l.Level == "error" || l.Level == "warn" {
			out = append(out, "file "+l.Level+": "+urvShort(l.Raw))
		}
	}
	for _, line := range strings.Split(s.st.logs.String()[m.slog:], "\n") {
		if strings.Contains(line, "level=ERROR") || strings.Contains(line, "level=WARN") {
			out = append(out, "slog: "+urvShort(line))
		}
	}
	if len(out) == 0 {
		return "(no error or warn line from either sink since the mark)"
	}
	if len(out) > 8 {
		out = append(out[:8], fmt.Sprintf("... and %d more", len(out)-8))
	}
	return strings.Join(out, "\n")
}

func (s *urvSession) loadConfig() error {
	_, err := config.LoadConfig(s.h.Path(urvConfig))
	return err
}

func (s *urvSession) loadRecord() error {
	_, err := agentstore.New(s.h.Dir).Get(urvAgent)
	return err
}

func (s *urvSession) screen() gen.PermissionSettings { return uwPermissions(s.t, s.st.api) }

// urvAssertNoStoredText is S-135's "without the stored text": once the sentences the spec fixes are removed from a
// line, the text that was stored is nowhere in what is left.
func urvAssertNoStoredText(t *testing.T, got []urvLine, h *upgradefix.Home, want []urvStored, label string) {
	t.Helper()
	sentences := urvSentences(h, want)
	for _, l := range got {
		rest := l.lower
		for _, sentence := range sentences {
			rest = strings.ReplaceAll(rest, strings.ToLower(sentence), "")
		}
		for _, w := range want {
			if w.text != "" {
				assert.NotContains(t, rest, strings.ToLower(w.text),
					"S-135: %s: the line never carries the stored text of %s: %s", label, w.key, l.raw)
			}
		}
	}
}

// urvAssertLines is the judgment of one load after the process's first: the load goes on and writes no line
// for the file and key path — row 76: "a second load in the same process logs none". The once-per-process
// reading supersedes the stale "1 line per load" row wording (spec :2779; CA 71b4284). Any line that does
// appear still gets the Error-level judgment before the count fails it.
func urvAssertLines(t *testing.T, got []urvLine, label, dump string) {
	t.Helper()
	for _, l := range got {
		assert.Equal(t, "error", l.level, "S-135: %s: the line is written at level Error: %s", label, l.raw)
	}
	assert.Empty(t, got,
		"S-135: %s: a load after the process's first is allowed no line for this file and key path (row 76: a second load in the same process logs none)\n%s", label, dump)
}

// urvCheckLoads calls the real loader twice in the live start and judges each call on its own. Both are loads
// after the process's first (the judged start itself): the load goes on, and neither writes a line — row 76:
// "a second load in the same process logs none" (the Dataset D3 preamble's once-per-process definition, CA
// 71b4284). Any later line for the same file and key path turns this red.
func urvCheckLoads(s *urvSession, load func() error, what string) {
	s.t.Helper()
	for i := 1; i <= 2; i++ {
		m := s.mark()
		err := load()
		label := fmt.Sprintf("%s, load %d", what, i)
		assert.NoError(s.t, err, "S-135: %s: the load goes on", label)
		urvAssertLines(s.t, s.since(m), label, s.dump(m))
	}
}

// urvAssertBoot judges the lines the start itself wrote: the start is the process's first load of the file and
// key path, so each sentence of the row appears EXACTLY ONCE (row 76: once per process; a second line for the
// same file and key in the same process is a product defect, and a start with no line at all fails the Equal),
// no other sentence of the family, each at level Error.
func urvAssertBoot(s *urvSession, want []urvStored, label string) {
	s.t.Helper()
	wanted := urvSentences(s.h, want)
	seen := map[string]int{}
	for _, l := range s.boot {
		sentence := urvSentenceOf(l)
		seen[sentence]++
		assert.Contains(s.t, wanted, sentence, "S-135 %s: the start wrote a line that the row does not list: %s", label, l.raw)
		assert.Equal(s.t, "error", l.level, "S-135 %s: the line of the start is at level Error: %s", label, l.raw)
	}
	for _, sentence := range wanted {
		assert.Equal(s.t, 1, seen[sentence], "S-135 %s: the start is the process's first load of this file and key, "+
			"so it writes the line exactly once (row 76: once per process): %s\n%s",
			label, sentence, s.dump(urvMark{file: s.fileBefore}))
	}
	urvAssertNoStoredText(s.t, s.boot, s.h, want, label+" (start)")
}

// agentTools is GET /agents/{id}/tools through the real handler.
func (s *urvSession) agentTools(agentID string) gen.AgentToolsResponse {
	s.t.Helper()
	var out gen.AgentToolsResponse
	require.NoError(s.t, json.Unmarshal(s.agentToolsBody(agentID), &out), "instrument: decode GET /agents/%s/tools", agentID)
	return out
}

// agentToolsBody is the raw GET /agents/{id}/tools body through the real handler.
func (s *urvSession) agentToolsBody(agentID string) []byte {
	s.t.Helper()
	w := httptest.NewRecorder()
	req := withAdminRole(httptest.NewRequest(http.MethodGet, "/api/v1/agents/"+agentID+"/tools", nil))
	s.st.api.HandleAgentToolsRegistry(w, req, agentID)
	require.Equal(s.t, http.StatusOK, w.Code, "instrument: GET /agents/%s/tools: %s", agentID, w.Body.String())
	return w.Body.Bytes()
}

// urvSkillEntry reads one skill entry of a GET /agents/{id}/tools body under
// the CA-renamed wire key `skill_entries` (decisions/
// 2026-12-02-ca-1963-retired-keys-and-skills-field.md §2: the read-only
// top-level `skills` ARRAY of this response is renamed; the PUT `skills`
// object and config `skills` keep their names). The typed generated field
// cannot be pre-renamed without breaking the build, so this reads the wire
// shape; these reads stay red until the developer's contract change lands
// and regenerates pkg/api/generated.
func urvSkillEntry(t *testing.T, body []byte, key string) (gen.AgentSkillEntry, bool) {
	t.Helper()
	var wire struct {
		SkillEntries []gen.AgentSkillEntry `json:"skill_entries"`
	}
	require.NoError(t, json.Unmarshal(body, &wire), "instrument: decode GET tools body")
	for _, e := range wire.SkillEntries {
		if e.Key == key {
			return e, true
		}
	}
	return gen.AgentSkillEntry{}, false
}

func urvToolRow(r gen.AgentToolsResponse, name string) (configured, effective string, ok bool) {
	for _, e := range r.Tools {
		if e.Name == name {
			return string(e.ConfiguredPolicy), string(e.EffectivePolicy), true
		}
	}
	return "", "", false
}

func urvConfigured(e gen.AgentSkillEntry) string {
	if e.ConfiguredPolicy == nil {
		return "<none>"
	}
	return string(*e.ConfiguredPolicy)
}

// urvPermRow is one row of get_agent's skill_permissions or tool_permissions.
type urvPermRow struct {
	effective string
	override  *string
}

func (r urvPermRow) overrideText() string {
	if r.override == nil {
		return "<none>"
	}
	return *r.override
}

// urvFind looks a key up in the answer of get_agent, at the top or one object down.
func urvFind(doc map[string]any, key string) any {
	if v, ok := doc[key]; ok {
		return v
	}
	for _, v := range doc {
		if nested, ok := v.(map[string]any); ok {
			if inner, ok := nested[key]; ok {
				return inner
			}
		}
	}
	return nil
}

func urvRows(t *testing.T, doc map[string]any, key, nameField string) map[string]urvPermRow {
	t.Helper()
	list, ok := urvFind(doc, key).([]any)
	require.True(t, ok, "instrument: get_agent answered no %s list: %s", key, urvShort(fmt.Sprint(doc)))
	out := map[string]urvPermRow{}
	for _, item := range list {
		row, _ := item.(map[string]any)
		name, _ := row[nameField].(string)
		effective, _ := row["effective"].(string)
		r := urvPermRow{effective: effective}
		if o, ok := row["override"].(string); ok {
			r.override = &o
		}
		out[name] = r
	}
	return out
}

// getAgent runs the real get_agent tool for one agent. The tool catalog that production wires from the gateway's
// boot (nil on this partial start) is the agent's own live registry, so that tool_permissions can be read at all.
func (s *urvSession) getAgent(agentID string) (skillRows, toolRows map[string]urvPermRow) {
	s.t.Helper()
	inst, ok := s.st.rc.agentLoop.GetRegistry().GetAgent(agentID)
	require.True(s.t, ok, "instrument: %s is a registered agent of the start", agentID)
	deps := sysDepsFor(s.t, s.st.api)
	deps.ToolCatalog = func() []tools.Tool { return inst.Tools.GetAll() }
	res := systools.NewAgentGetTool(deps).Execute(context.Background(), map[string]any{
		"id": agentID, "fields": []any{"skill_permissions", "tool_permissions"},
	})
	require.NotNil(s.t, res, "instrument: get_agent returned no result")
	require.False(s.t, res.IsError, "instrument: get_agent failed: %s", res.ForLLM)
	var doc map[string]any
	require.NoError(s.t, json.Unmarshal([]byte(res.ForLLM), &doc), "instrument: the answer of get_agent is JSON: %s", urvShort(res.ForLLM))
	return urvRows(s.t, doc, "skill_permissions", "skill"), urvRows(s.t, doc, "tool_permissions", "tool")
}

// ask runs one real new chat of an agent and returns the requests of that chat that carried tool definitions.
// script is what the model answers to its first requests.
func (s *urvSession) ask(agentID string, script ...*providers.LLMResponse) []slvRequest {
	s.t.Helper()
	loop := s.st.rc.agentLoop
	s.model.mu.Lock()
	first := len(s.model.reqs)
	s.model.queue = script
	s.model.mu.Unlock()
	meta, err := loop.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", agentID)
	require.NoError(s.t, err, "instrument: a new chat of %s", agentID)
	require.NoError(s.t, loop.GetSessionLifecycleStore().Persist(&session.LifecycleRecord{
		SessionID: meta.ID, Generation: 1, State: session.LifecycleRunning,
		AgentID: agentID, OwnerScopeKind: session.OwnerScopeHuman,
		Origin: &session.Origin{Kind: session.OriginKindChat},
	}), "instrument: the native record of the chat")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	_, err = loop.ProcessDirectWithChannelAs(ctx, agentID, urvPrompt, "agent:"+agentID+":session:"+meta.ID, "webchat", meta.ID)
	require.NoError(s.t, err, "the real turn of %s failed\nstart log:\n%s", agentID, s.st.logs)
	s.model.mu.Lock()
	defer s.model.mu.Unlock()
	var out []slvRequest
	for _, r := range s.model.reqs[first:] {
		if len(r.defs) > 0 {
			out = append(out, r)
		}
	}
	return out
}

// urvOutcome is what the model was told after it asked the Skill tool to load one skill.
type urvOutcome struct {
	reqs     []slvRequest
	raw      string // the result of the Skill call exactly as the model reads it ("" when none came back)
	readable string // raw plus the fields of a refusal envelope decoded (an ampersand is escaped in the raw JSON)
}

// reached reports whether the marker (a line of the skill's instructions) is anywhere in what the model read.
func (o urvOutcome) reached(marker string) bool {
	for _, r := range o.reqs {
		if strings.Contains(r.text(), marker) {
			return true
		}
	}
	return false
}

func urvReadable(raw string) string {
	var env map[string]any
	if json.Unmarshal([]byte(raw), &env) != nil {
		return raw
	}
	var b strings.Builder
	b.WriteString(raw)
	for _, k := range []string{"error", "message", "reason"} {
		if v, ok := env[k].(string); ok {
			b.WriteString("\n" + v)
		}
	}
	return b.String()
}

// loadSkill runs a real new chat of the agent in which the model asks the Skill tool to load the skill.
func (s *urvSession) loadSkill(agentID, slug string) urvOutcome {
	s.t.Helper()
	call := &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
		ID: urvCallID, Type: "function", Name: urvSkillTol, Arguments: map[string]any{"name": slug},
	}}}
	out := urvOutcome{reqs: s.ask(agentID, call)}
	for _, r := range out.reqs {
		for _, m := range r.msgs {
			if m.ToolCallID == urvCallID {
				out.raw = m.Content
			}
		}
	}
	out.readable = urvReadable(out.raw)
	return out
}

// install posts a good zip of a new skill through the real install route.
func (s *urvSession) install() *httptest.ResponseRecorder {
	s.t.Helper()
	return uat2InstallNamed(s.t, s.st.api, urvUpload+".zip", uat2GoodZip(s.t, urvUpload), nil)
}

// urvAssertRefused is C-3's Deny load: the instructions never reach the model, the refusal names the skill and
// the setting, and it is not the sentence of an unattended Ask.
func urvAssertRefused(t *testing.T, out urvOutcome, slug, marker, tail, label string) {
	t.Helper()
	assert.False(t, out.reached(marker), "S-135 %s: the instructions of %s never reach the model", label, slug)
	assert.Contains(t, out.readable, slug, "S-135 %s: the refusal names the skill: %s", label, out.raw)
	assert.Contains(t, out.readable, tail, "S-135 %s: the refusal names the setting: %s", label, out.raw)
	assert.NotContains(t, strings.ToLower(out.readable), "needs approval",
		"S-135 %s: a Deny is not the sentence of an unattended Ask: %s", label, out.raw)
}

// urvAssertOffered reads the tool list of a plain request of the agent. The same request must carry read_file, so
// that an absent tool is absent on purpose.
func urvAssertOffered(s *urvSession, agentID, tool string, want bool, label string) {
	t := s.t
	t.Helper()
	reqs := s.ask(agentID)
	require.NotEmpty(t, reqs, "instrument: a plain chat of %s sent no request with tool definitions", agentID)
	_, control := reqs[0].defNamed(urvReadTool)
	require.True(t, control, "instrument: the request of %s carries %s; tools=%v", agentID, urvReadTool, reqs[0].defNames())
	_, got := reqs[0].defNamed(tool)
	assert.Equal(t, want, got, "S-135 %s: whether the request of %s carries the definition of %s; tools=%v",
		label, agentID, tool, reqs[0].defNames())
}

// urvAssertSkillDeny reads one skill for one agent on both read surfaces: it is deny, effective.
func urvAssertSkillDeny(s *urvSession, agentID, skill, label string) {
	t := s.t
	t.Helper()
	entry, ok := urvSkillEntry(s.t, s.agentToolsBody(agentID), skill)
	if assert.True(t, ok, "S-135 %s: GET /agents/%s/tools lists %s", label, agentID, skill) {
		assert.Equal(t, gen.ToolPolicyDeny, entry.EffectivePolicy, "S-135 %s: GET /agents/%s/tools reads %s as deny (effective)", label, agentID, skill)
	}
	rows, _ := s.getAgent(agentID)
	row, ok := rows[skill]
	if assert.True(t, ok, "S-135 %s: get_agent lists %s for %s", label, skill, agentID) {
		assert.Equal(t, "deny", row.effective, "S-135 %s: get_agent reads %s as deny for %s", label, skill, agentID)
	}
}

// urvAssertToolDeny reads one tool for one agent on both read surfaces and in a request: deny, effective, and no
// definition is sent.
func urvAssertToolDeny(s *urvSession, agentID, tool, label string) {
	t := s.t
	t.Helper()
	_, effective, ok := urvToolRow(s.agentTools(agentID), tool)
	if assert.True(t, ok, "S-135 %s: GET /agents/%s/tools lists %s", label, agentID, tool) {
		assert.Equal(t, "deny", effective, "S-135 %s: GET /agents/%s/tools reads %s as deny (effective)", label, agentID, tool)
	}
	_, rows := s.getAgent(agentID)
	row, ok := rows[tool]
	if assert.True(t, ok, "S-135 %s: get_agent lists %s for %s", label, tool, agentID) {
		assert.Equal(t, "deny", row.effective, "S-135 %s: get_agent reads %s as deny for %s", label, tool, agentID)
	}
	urvAssertOffered(s, agentID, tool, false, label)
}

// urvTrustDecisions is what a trust of Deny decides (C-3): the unverified upload is refused with the Deny text and
// nothing is installed, the unverified skill is refused at load with the Deny load text, and the verified skill is
// not touched by trust (planLoads) or, when a second value denies it, refused for that value.
func urvTrustDecisions(s *urvSession, label string, planLoads bool) {
	t := s.t
	t.Helper()
	w := s.install()
	assert.Equal(t, http.StatusForbidden, w.Code, "S-135 %s: an unverified install is refused with 403: %s", label, w.Body.String())
	assert.Contains(t, w.Body.String(), c3DenyInstallRefusal, "S-135 %s: the refusal is the C-3 Deny text", label)
	assert.False(t, s.h.Exists("skills/"+urvUpload), "S-135 %s: nothing was installed", label)
	urvAssertRefused(t, s.loadSkill(urvAgent, urvCustom), urvCustom, urvCustomMarker, urvTrustTail, label+", unverified skill")
	plan := s.loadSkill(urvAgent, urvBuiltin)
	if planLoads {
		assert.True(t, plan.reached(s.planText), "S-135 %s: control: a verified skill is not touched by trust: %s", label, plan.raw)
		return
	}
	urvAssertRefused(t, plan, urvBuiltin, s.planText, urvPermissionTail, label+", verified skill")
}

// urvRowControl is the control of every row: the recognised baseline, no line, and everything accepted.
func urvRowControl(t *testing.T) {
	const label = "control"
	h := urvPrepare(t)
	before := urvSnapshot(t, h, urvConfig, urvRecord)
	s := urvStart(t, h)
	urvAssertBoot(s, nil, label)
	urvCheckLoads(s, s.loadConfig, label+" config")
	urvCheckLoads(s, s.loadRecord, label+" record")
	scr := s.screen()
	require.Equal(t, gen.ToolPolicyAllow, scr.SkillTrust, "instrument: the baseline trust is allow")
	require.Equal(t, gen.ToolPolicyAllow, scr.SkillPolicies[urvBuiltin], "instrument: the baseline permission of %s is allow", urvBuiltin)
	require.NotEqual(t, gen.ToolPolicyDeny, scr.Policies[urvMail], "instrument: the shipped permission of %s is not deny", urvMail)
	urvControlReads(s)
	urvControlDecisions(s)
	urvAssertUnchanged(t, h, before, label)
}

func urvControlReads(s *urvSession) {
	t := s.t
	t.Helper()
	entry, ok := urvSkillEntry(s.t, s.agentToolsBody(urvAgent), urvCustom)
	require.True(t, ok, "instrument: GET /agents/mia/tools lists the granted skill %s", urvCustom)
	require.True(t, entry.Granted && entry.Unverified, "instrument: %s is granted and unverified (C-5): %+v", urvCustom, entry)
	require.Equal(t, gen.ToolPolicyAllow, entry.EffectivePolicy, "instrument: the baseline makes %s allow for Mia", urvCustom)
	skillRows, toolRows := s.getAgent(urvAgent)
	require.Contains(t, skillRows, urvBuiltin, "instrument: get_agent lists the skill %s", urvBuiltin)
	require.Equal(t, "allow", skillRows[urvBuiltin].effective, "instrument: get_agent reads %s as allow", urvBuiltin)
	require.Contains(t, toolRows, urvMail, "instrument: get_agent lists the tool %s", urvMail)
	require.NotEqual(t, "deny", toolRows[urvMail].effective, "instrument: get_agent does not read %s as deny", urvMail)
}

func urvControlDecisions(s *urvSession) {
	t := s.t
	t.Helper()
	w := s.install()
	require.Equal(t, 2, w.Code/100, "instrument: with trust allow an unverified upload installs: %d %s", w.Code, w.Body.String())
	require.True(t, s.h.Exists("skills/"+urvUpload), "instrument: the installed skill folder exists")
	custom := s.loadSkill(urvAgent, urvCustom)
	require.True(t, custom.reached(urvCustomMarker), "instrument: Mia loads the unverified skill under trust allow: %s", custom.raw)
	plan := s.loadSkill(urvAgent, urvBuiltin)
	require.True(t, plan.reached(s.planText), "instrument: Mia loads the verified skill: %s", plan.raw)
	jim := s.loadSkill(urvOther, urvBuiltin)
	require.True(t, jim.reached(s.planText), "instrument: Jim loads the verified skill: %s", jim.raw)
	for _, tool := range []string{urvMail, urvSkillTol} {
		urvAssertOffered(s, urvAgent, tool, true, "control")
	}
}

// urvRowTrust is D3 rows 1-4 and 13: a word that is not allow, ask or deny stored in sandbox.skill_trust reads as
// deny, and every unverified install and load is refused as under Deny. Row 13 is row 1 with God Mode on: God Mode
// floors the global side only, never trust.
func urvRowTrust(t *testing.T, label, stored string, godMode bool) {
	h := urvPrepare(t)
	want := []urvStored{{file: urvConfig, key: "sandbox.skill_trust", text: stored}}
	urvStore(t, h, want...)
	if godMode {
		t.Cleanup(func() { agent.SetGodModeAvailable(false) })
		urvEdit(t, h, urvConfig, func(doc map[string]any) {
			upgradefix.Set(doc, true, "sandbox", "god_mode")
			upgradefix.Set(doc, true, "sandbox", "god_mode_allowed")
		})
	}
	before := urvSnapshot(t, h, urvConfig)
	s := urvStart(t, h)
	if godMode {
		require.True(t, agent.GodModeActive(s.st.rc.agentLoop.GetConfig()), "instrument: God Mode is on in this start (row 13)")
	}
	urvAssertBoot(s, want, label)
	urvCheckLoads(s, s.loadConfig, label+" config")
	assert.Equal(t, gen.ToolPolicyDeny, s.screen().SkillTrust, "S-135 %s: GET /security/permissions reads trust as deny", label)
	urvTrustDecisions(s, label, true)
	urvAssertUnchanged(t, h, before, label)
}

// urvRowTrustAsk is D3 rows 5 and 6: an empty value, and a missing one, read as Ask for trust, with no line and,
// for the missing one, nothing written.
func urvRowTrustAsk(t *testing.T, label string, present bool) {
	h := urvPrepare(t)
	urvEdit(t, h, urvConfig, func(doc map[string]any) {
		if present {
			upgradefix.Set(doc, "", "sandbox", "skill_trust")
			return
		}
		upgradefix.Delete(doc, "sandbox", "skill_trust")
	})
	before := urvSnapshot(t, h, urvConfig)
	s := urvStart(t, h)
	urvAssertBoot(s, nil, label)
	urvCheckLoads(s, s.loadConfig, label+" config")
	assert.Equal(t, gen.ToolPolicyAsk, s.screen().SkillTrust, "S-135 %s: GET /security/permissions reads trust as ask", label)
	w := s.install()
	assert.Equal(t, http.StatusConflict, w.Code, "S-135 %s: an unverified install without review is refused with 409 under Ask: %s", label, w.Body.String())
	assert.NotContains(t, w.Body.String(), c3DenyInstallRefusal, "S-135 %s: the answer under Ask is not the Deny text", label)
	assert.False(t, s.h.Exists("skills/"+urvUpload), "S-135 %s: nothing was installed", label)
	urvAssertUnchanged(t, h, before, label)
	if !present {
		assert.Nil(t, upgradefix.Path(h.JSON(t, urvConfig), "sandbox", "skill_trust"), "S-135 %s: nothing is written: the key is still absent", label)
	}
}

// urvRowGlobalSkill is D3 row 7: an unrecognised word for a global skill value makes that skill deny for every
// agent that has no value of its own; another skill is untouched.
func urvRowGlobalSkill(t *testing.T) {
	const label = "D3#7"
	h := urvPrepare(t)
	want := []urvStored{{file: urvConfig, key: "sandbox.skill_policies." + urvBuiltin, text: "allow_all"}}
	urvStore(t, h, want...)
	before := urvSnapshot(t, h, urvConfig)
	s := urvStart(t, h)
	urvAssertBoot(s, want, label)
	urvCheckLoads(s, s.loadConfig, label+" config")
	assert.Equal(t, gen.ToolPolicyDeny, s.screen().SkillPolicies[urvBuiltin], "S-135 %s: GET /security/permissions reads %s as deny", label, urvBuiltin)
	for _, id := range []string{urvAgent, urvOther} {
		entry, ok := urvSkillEntry(s.t, s.agentToolsBody(id), urvBuiltin)
		if assert.True(t, ok, "S-135 %s: GET /agents/%s/tools lists %s", label, id, urvBuiltin) {
			assert.Equal(t, gen.ToolPolicyDeny, entry.GlobalPolicy, "S-135 %s: the global value of %s reads deny for %s", label, urvBuiltin, id)
		}
		urvAssertSkillDeny(s, id, urvBuiltin, label)
		urvAssertRefused(t, s.loadSkill(id, urvBuiltin), urvBuiltin, s.planText, urvPermissionTail, label+", "+id)
	}
	other := s.loadSkill(urvAgent, urvCustom)
	assert.True(t, other.reached(urvCustomMarker), "S-135 %s: control: another skill is not touched: %s", label, other.raw)
	urvAssertUnchanged(t, h, before, label)
}

// urvRowGlobalTool is D3 row 8: an empty value for a global tool permission reads as deny.
func urvRowGlobalTool(t *testing.T) {
	const label = "D3#8"
	h := urvPrepare(t)
	want := []urvStored{{file: urvConfig, key: "sandbox.tool_policies." + urvMail, text: ""}}
	urvStore(t, h, want...)
	before := urvSnapshot(t, h, urvConfig)
	s := urvStart(t, h)
	urvAssertBoot(s, want, label)
	urvCheckLoads(s, s.loadConfig, label+" config")
	assert.Equal(t, gen.ToolPolicyDeny, s.screen().Policies[urvMail], "S-135 %s: GET /security/permissions reads %s as deny", label, urvMail)
	for _, id := range []string{urvAgent, urvOther} {
		urvAssertToolDeny(s, id, urvMail, label)
	}
	urvAssertUnchanged(t, h, before, label)
}

// urvRowAgentSkill is D3 row 9: an unrecognised word in Mia's own skill value makes her override deny and plan
// refused for her; Jim is unaffected.
func urvRowAgentSkill(t *testing.T) {
	const label = "D3#9"
	h := urvPrepare(t)
	want := []urvStored{{file: urvRecord, key: "tools.skills.policies." + urvBuiltin, text: "block"}}
	urvStore(t, h, want...)
	before := urvSnapshot(t, h, urvRecord)
	s := urvStart(t, h)
	urvAssertBoot(s, want, label)
	urvCheckLoads(s, s.loadRecord, label+" record")
	entry, ok := urvSkillEntry(s.t, s.agentToolsBody(urvAgent), urvBuiltin)
	if assert.True(t, ok, "S-135 %s: GET /agents/mia/tools lists %s", label, urvBuiltin) {
		assert.Equal(t, "deny", urvConfigured(entry), "S-135 %s: Mia's own value reads deny (configured)", label)
	}
	urvAssertSkillDeny(s, urvAgent, urvBuiltin, label)
	rows, _ := s.getAgent(urvAgent)
	assert.Equal(t, "deny", rows[urvBuiltin].overrideText(), "S-135 %s: get_agent reports Mia's override as deny, not the stored text", label)
	urvAssertRefused(t, s.loadSkill(urvAgent, urvBuiltin), urvBuiltin, s.planText, urvPermissionTail, label+", Mia")
	jimEntry, ok := urvSkillEntry(s.t, s.agentToolsBody(urvOther), urvBuiltin)
	if assert.True(t, ok, "S-135 %s: GET /agents/jim/tools lists %s", label, urvBuiltin) {
		assert.Equal(t, gen.ToolPolicyAllow, jimEntry.EffectivePolicy, "S-135 %s: Jim is unaffected (effective)", label)
		assert.Equal(t, "<none>", urvConfigured(jimEntry), "S-135 %s: Jim has no value of his own", label)
	}
	jim := s.loadSkill(urvOther, urvBuiltin)
	assert.True(t, jim.reached(s.planText), "S-135 %s: Jim still loads %s: %s", label, urvBuiltin, jim.raw)
	urvAssertUnchanged(t, h, before, label)
}

// urvRowAgentTool is D3 row 10: a word with a wrong case in Mia's own tool value reads as deny for her only.
func urvRowAgentTool(t *testing.T) {
	const label = "D3#10"
	h := urvPrepare(t)
	want := []urvStored{{file: urvRecord, key: "tools.builtin.policies." + urvMail, text: "Allow"}}
	urvStore(t, h, want...)
	before := urvSnapshot(t, h, urvRecord)
	s := urvStart(t, h)
	urvAssertBoot(s, want, label)
	urvCheckLoads(s, s.loadRecord, label+" record")
	configured, _, ok := urvToolRow(s.agentTools(urvAgent), urvMail)
	if assert.True(t, ok, "S-135 %s: GET /agents/mia/tools lists %s", label, urvMail) {
		assert.Equal(t, "deny", configured, "S-135 %s: Mia's own value reads deny (configured)", label)
	}
	urvAssertToolDeny(s, urvAgent, urvMail, label)
	_, rows := s.getAgent(urvAgent)
	assert.Equal(t, "deny", rows[urvMail].overrideText(), "S-135 %s: get_agent reports Mia's override as deny, not the stored text", label)
	_, jim, ok := urvToolRow(s.agentTools(urvOther), urvMail)
	if assert.True(t, ok, "S-135 %s: GET /agents/jim/tools lists %s", label, urvMail) {
		assert.NotEqual(t, "deny", jim, "S-135 %s: Jim is unaffected (effective)", label)
	}
	urvAssertOffered(s, urvOther, urvMail, true, label)
	urvAssertUnchanged(t, h, before, label)
}

// urvRowTwoValues is D3 row 11: rows 2 and 7 together give exactly two lines per load, one per key.
func urvRowTwoValues(t *testing.T) {
	const label = "D3#11"
	h := urvPrepare(t)
	want := []urvStored{
		{file: urvConfig, key: "sandbox.skill_trust", text: "warn_unverified"},
		{file: urvConfig, key: "sandbox.skill_policies." + urvBuiltin, text: "allow_all"},
	}
	urvStore(t, h, want...)
	before := urvSnapshot(t, h, urvConfig)
	s := urvStart(t, h)
	urvAssertBoot(s, want, label)
	urvCheckLoads(s, s.loadConfig, label+" config")
	scr := s.screen()
	assert.Equal(t, gen.ToolPolicyDeny, scr.SkillTrust, "S-135 %s: GET /security/permissions reads trust as deny", label)
	assert.Equal(t, gen.ToolPolicyDeny, scr.SkillPolicies[urvBuiltin], "S-135 %s: GET /security/permissions reads %s as deny", label, urvBuiltin)
	urvTrustDecisions(s, label, false)
	urvAssertUnchanged(t, h, before, label)
}

// urvRowRepair is D3 row 12: row 2, then saving trust deny writes deny over the unrecognised word, with one audit
// entry whose old value is unrecognised, and the next load writes no line.
func urvRowRepair(t *testing.T) {
	const label = "D3#12"
	h := urvPrepare(t)
	want := []urvStored{{file: urvConfig, key: "sandbox.skill_trust", text: "warn_unverified"}}
	urvStore(t, h, want...)
	s := urvStart(t, h)
	urvAssertBoot(s, want, label)
	urvCheckLoads(s, s.loadConfig, label+" config, before the save")
	auditDir := attachTestAuditor(t, s.st.api)
	w := nsPatch(s.st.api, `{"skill_trust":"deny"}`)
	assert.Equal(t, http.StatusOK, w.Code, "S-135 %s: saving trust deny answers 200: %s", label, w.Body.String())
	assert.Equal(t, "deny", upgradefix.Path(h.JSON(t, urvConfig), "sandbox", "skill_trust"), "S-135 %s: the save wrote deny over the stored word", label)
	var changes []map[string]any
	for _, e := range readAuditEntries(t, auditDir, audit.EventSecuritySettingChange) {
		if e["resource"] == "sandbox.skill_trust" {
			changes = append(changes, e)
		}
	}
	if assert.Len(t, changes, 1, "S-135 %s: one audit entry for the save of sandbox.skill_trust", label) {
		assert.Equal(t, "unrecognised", changes[0]["old_value"], "S-135 %s: the old value is recorded as unrecognised, never the stored text", label)
		assert.Equal(t, "deny", changes[0]["new_value"], "S-135 %s: the new value is deny", label)
		raw, _ := json.Marshal(changes[0])
		assert.NotContains(t, string(raw), "warn_unverified", "S-135 %s: the audit entry never carries the stored text", label)
	}
	urvCheckLoads(s, s.loadConfig, label+" config, after the save")
	assert.Equal(t, gen.ToolPolicyDeny, s.screen().SkillTrust, "S-135 %s: GET /security/permissions reads deny after the save", label)
}

// urvRowSkillToolGlobal is D3 row 19, first case: Skill is allow only; a stored ask reads deny and no agent loads a
// skill through the Skill tool. Saving Skill allow clears it.
func urvRowSkillToolGlobal(t *testing.T) {
	const label = "D3#19 global"
	h := urvPrepare(t)
	want := []urvStored{{file: urvConfig, key: "sandbox.tool_policies." + urvSkillTol, text: "ask"}}
	urvStore(t, h, want...)
	before := urvSnapshot(t, h, urvConfig)
	s := urvStart(t, h)
	urvAssertBoot(s, want, label)
	urvCheckLoads(s, s.loadConfig, label+" config")
	assert.Equal(t, gen.ToolPolicyDeny, s.screen().Policies[urvSkillTol], "S-135 %s: GET /security/permissions reads Skill as deny", label)
	for _, id := range []string{urvAgent, urvOther} {
		urvAssertToolDeny(s, id, urvSkillTol, label)
		got := s.loadSkill(id, urvBuiltin)
		assert.False(t, got.reached(s.planText), "S-135 %s: %s loads no skill through the Skill tool: %s", label, id, got.raw)
	}
	urvAssertUnchanged(t, h, before, label)
	w := nsPatch(s.st.api, `{"policies":{"`+urvSkillTol+`":"allow"}}`)
	assert.Equal(t, http.StatusOK, w.Code, "S-135 %s: saving Skill allow is accepted: %s", label, w.Body.String())
	assert.Equal(t, "allow", upgradefix.Path(h.JSON(t, urvConfig), "sandbox", "tool_policies", urvSkillTol), "S-135 %s: the save wrote allow", label)
	urvCheckLoads(s, s.loadConfig, label+" config, after the save")
}

// urvRowSkillToolAgent is D3 row 19, second case: in Mia's own tool values only allow is recognised for Skill, so
// a stored deny is an unrecognised value that reads deny, and Mia loads no skill; Jim is unaffected. Removing
// Mia's member clears the line.
func urvRowSkillToolAgent(t *testing.T) {
	const label = "D3#19 agent"
	h := urvPrepare(t)
	want := []urvStored{{file: urvRecord, key: "tools.builtin.policies." + urvSkillTol, text: "deny"}}
	urvStore(t, h, want...)
	before := urvSnapshot(t, h, urvRecord)
	s := urvStart(t, h)
	urvAssertBoot(s, want, label)
	urvCheckLoads(s, s.loadRecord, label+" record")
	urvAssertToolDeny(s, urvAgent, urvSkillTol, label)
	urvAssertOffered(s, urvOther, urvSkillTol, true, label)
	mia := s.loadSkill(urvAgent, urvBuiltin)
	assert.False(t, mia.reached(s.planText), "S-135 %s: Mia loads no skill through the Skill tool: %s", label, mia.raw)
	jim := s.loadSkill(urvOther, urvBuiltin)
	assert.True(t, jim.reached(s.planText), "S-135 %s: Jim still loads %s: %s", label, urvBuiltin, jim.raw)
	urvAssertUnchanged(t, h, before, label)
	urvEdit(t, h, urvRecord, func(doc map[string]any) {
		upgradefix.Delete(doc, "tools", "builtin", "policies", urvSkillTol)
	})
	urvCheckLoads(s, s.loadRecord, label+" record, member removed")
}

func TestUnknownStoredPermission_ReadsAsDeny(t *testing.T) {
	nsGuardProcess(t)
	t.Run("control: recognised values, no line, everything accepted", urvRowControl)
	t.Run("D3#1 trust block_unverified reads as deny", func(t *testing.T) { urvRowTrust(t, "D3#1", "block_unverified", false) })
	t.Run("D3#2 trust warn_unverified reads as deny, not ask", func(t *testing.T) { urvRowTrust(t, "D3#2", "warn_unverified", false) })
	t.Run("D3#3 trust allow_all reads as deny, not allow", func(t *testing.T) { urvRowTrust(t, "D3#3", "allow_all", false) })
	t.Run("D3#4 trust maybe reads as deny, and the line does not carry it", func(t *testing.T) { urvRowTrust(t, "D3#4", "maybe", false) })
	t.Run("D3#5 trust empty reads as ask, no line", func(t *testing.T) { urvRowTrustAsk(t, "D3#5", true) })
	t.Run("D3#6 trust absent reads as ask, no line, nothing written", func(t *testing.T) { urvRowTrustAsk(t, "D3#6", false) })
	t.Run("D3#7 global skill allow_all reads as deny for every agent", urvRowGlobalSkill)
	t.Run("D3#8 global tool empty reads as deny", urvRowGlobalTool)
	t.Run("D3#9 Mia's skill value reads as deny, Jim unaffected", urvRowAgentSkill)
	t.Run("D3#10 Mia's tool value Allow reads as deny", urvRowAgentTool)
	t.Run("D3#11 two values give two lines per load", urvRowTwoValues)
	t.Run("D3#12 saving trust deny repairs it, with one audit entry", urvRowRepair)
	t.Run("D3#13 trust still deny under God Mode", func(t *testing.T) { urvRowTrust(t, "D3#13", "block_unverified", true) })
	t.Run("D3#19 global Skill ask reads as deny", urvRowSkillToolGlobal)
	t.Run("D3#19 Mia's Skill deny reads as deny, Jim unaffected", urvRowSkillToolAgent)
}
