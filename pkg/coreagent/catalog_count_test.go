// Omnipus — ADR-068 D15.0: the static builtin tool catalog's size, asserted.
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package coreagent

import (
	"strings"
	"testing"
)

// ---------------------------------------------------------------------------
// WHY A TEST ASSERTS A NUMBER — ADR-068 D15.0
//
// ADR-068 makes tool COUNT a load-bearing design constraint: every tool
// definition is serialised into the system prompt of every agent on every
// request, and selection accuracy degrades as the catalog grows. The whole
// argument for six knowledge_* tools replacing nine knowledge_* ones is
// arithmetic over this number.
//
// That number has already been wrong twice in prose. ADR-068 revision 5
// stated 102, from a grep that swept in tool-policy VALUES ("ask", "allow",
// "deny") alongside tool NAMES; every figure derived from it was wrong too.
// It was quoted three times as counted-not-estimated, inside the decision
// that makes count load-bearing. Prose cannot defend a number; a test can.
//
// HOW THE NUMBER WAS DERIVED, twice, independently:
//
//  1. Strip trailing // comments from the allStaticToolNames composite literal
//     (pkg/coreagent/core.go) and take the unique quoted identifiers -> 95.
//  2. Do the same over Sandbox.ToolPolicies in pkg/config/defaults.go, the
//     global ceiling, which is maintained separately -> 95, entry for entry,
//     with no diff.
//
// Two independently maintained sources agreeing is the reason to believe this
// count. TestCatalog_MatchesGlobalCeilingEntryForEntry
// (plan_supervisor_seed_test.go) keeps (2) honest; this file pins (1).
//
// STAGE 4 HAS LANDED (Wave 2): the nine ADR-067 knowledge_* names
// (knowledge_search, knowledge_graph, knowledge_create, knowledge_link,
// knowledge_set_property, knowledge_append_section, knowledge_tasks,
// knowledge_move, knowledge_rename) are retired from this catalog and
// replaced by ADR-068's six (knowledge_describe, knowledge_find,
// knowledge_read, knowledge_edit, knowledge_restructure,
// knowledge_configure) — 98 - 9 + 6 = 95, matching
// docs/internal/specs/vault-records-implementation-plan-2026-08-28.md's
// Stage 4 exit ("the catalog assertion reads 95"). An earlier draft of this
// file (and that plan doc, before its own docs-rename cleanup) referred to
// the replacement six as "vault_*" tools; the names that actually shipped in
// pkg/knowledge/tools.go, knowledge_edit.go, knowledge_restructure.go,
// knowledge_configure.go and pkg/records/knowledgefind/tool.go all keep the
// "knowledge_" prefix — only the WIRE contract types (VaultFindRequest,
// VaultFilterNode, …) carry "Vault". This file is corrected to match the
// code that actually ships, not the earlier naming draft.
//
// THE FEAT→RELEASE MERGE (95 -> 101): the 95 above was feat/library-
// improvements' OWN number, reached by that branch's linear history alone
// (89-tool common ancestor with release/v0.1.1, +9 ADR-067 names, then
// Stage 4's -9+6). It stopped being this catalog's number the moment this
// file landed on integrate/library-improvements-v0.1.1 (commit
// 1fea84ee0, "merge: vault + library improvements (B+C, ADR-069) onto
// release/v0.1.1"), because release/v0.1.1 had ALSO moved, independently,
// off that same 89-tool ancestor: its own commit history (through
// fbcbc5edc) renamed/retired 5 of the ancestor's tools (hand_off, load_tool,
// navigate, return_to_default, write_agent_metadata) and added 11 of its own
// (AskUserQuestion, Skill, ToolSearch, switch_agent, list_mounts, and six
// browser_* verbs) — net +6, landing release at 95 tools too, but a
// DIFFERENT 95: zero knowledge_* names among them.
//
// The merge took release's 95 as the base (none of its renames/retirements
// were reverted) and added feat's six ADR-068 D15.3 knowledge tools on top —
// a clean, non-conflicting addition, since release never had any
// knowledge_* name (old or new) to collide with. It did NOT pull in feat's
// other five ancestor-era names (hand_off, load_tool, navigate,
// return_to_default, write_agent_metadata): those are correctly retired on
// the release side and their absence is not a merge regression. Net:
// 95 (release/v0.1.1's own catalog, verified zero knowledge_* entries) + 6
// (ADR-068 D15.3's knowledge_describe, knowledge_find, knowledge_read,
// knowledge_edit, knowledge_restructure, knowledge_configure, verified as
// the ENTIRE diff between the release parent and the merge result — no
// other name was added or removed) = 101.
//
// Verified mechanically, not by inspection: `git merge-base` of the two
// merge parents (fbcbc5edc on release/v0.1.1, 3f0c61404 on
// feat/library-improvements) confirms the shared 89-tool/0-knowledge
// ancestor; diffing allStaticToolNames at each of the three commits (base,
// both parents, merge result) confirms release's independent 89->95
// churn, feat's independent 89->95 churn (the Stage 4 arithmetic above),
// and that the merge result's only delta from the release parent is
// exactly the six ADR-068 D15.3 names, added, none removed. See
// TestCatalog_MergeArithmetic below for the mechanical form of this.
// ---------------------------------------------------------------------------

// catalogSizeToday is the current size of the static builtin tool catalog.
//
// >>> WHEN THIS FAILS, READ THIS BEFORE CHANGING THE NUMBER. <<<
//
// This is not a bookkeeping constant to bump until the test goes green. It is
// the input to ADR-068 D15.0's argument, so a change to it is a change to a
// design constraint and belongs in a commit that says so.
//
//   - Adding a tool: the count rises. ADR-068 D15.0's position is that the
//     catalog is already at the size where selection accuracy is the binding
//     constraint, so a new entry needs a reason, not just a slot. Update this
//     number in the same commit, and say in the message which tool and why.
//
// Bumped 95 -> 101 landing the feat/library-improvements -> release/v0.1.1
// merge (commit 1fea84ee0): release/v0.1.1's own catalog stood at 95 tools
// with zero knowledge_* entries; the merge added exactly the six ADR-068
// D15.3 knowledge tools (knowledge_describe, knowledge_find, knowledge_read,
// knowledge_edit, knowledge_restructure, knowledge_configure) from
// feat/library-improvements, and nothing else — see the merge-arithmetic
// paragraph above and TestCatalog_MergeArithmetic.
//
// Bumped 101 -> 102 adding "grep" (ADR-081 D11,
// unified-search-and-grep-spec.md FR-008/FR-009): the file-search/content-grep
// agent tool, registered in the catalog ahead of its own implementation
// package landing (same rule as the ADR-052/ADR-055/ADR-068 additions this
// file already documents). This is a POST-MERGE addition, independent of the
// feat->release merge arithmetic TestCatalog_MergeArithmetic states — see
// that test's postMergeAdditions term for how the two numbers now reconcile.
//
// Bumped 102 -> 104 adding knowledge_list and knowledge_base_create (KB-1/
// KB-2, defect-list-knowledge-base-ux-2026-09-08.md, founder-ratified
// 2026-09-08): knowledge_list answers "which knowledge bases can this agent
// reach" without already knowing a collection name; knowledge_base_create
// makes a NEW knowledge base — a verb the ADR-068 six did not have, since
// knowledge_edit's own "create" op only ever adds a NOTE inside a
// collection that already exists. Both are POST-MERGE additions, exactly
// like grep above — see TestCatalog_MergeArithmetic's postMergeAdditions.
// 2026-09-15 merge of release/v0.1.1 (#683): the goal-flow tools release added
// join the catalog on top of the campaign's arithmetic (104 -> 107). The three
// names are listed in the merge decision record; the merge arithmetic below is
// left as the campaign wrote it and the post-merge delta is carried here.
// ADR-090 adds get_agent and get_agent_tools management readback (107 -> 109)
// and environment_setup (109 -> 110, ES-FR-01).
//
// Bumped 110 -> 111 adding "create_email_draft"
// (email-mail-view-spec §2.7 point 6, FR-013): the Drafts-only compose tool —
// it writes a Drafts copy and cannot send — registered alongside the five
// existing email tools so the catalog↔ceiling parity test
// (TestCatalog_MatchesGlobalCeilingEntryForEntry) stays one-for-one with the
// new shipped defaults.go entry. POST-MERGE addition, same rule as grep and
// the knowledge_list pair above. Policy wiring rides the ADR-090 inventory
// grant (allow for every role) and the D19 configure-time fill.
//
// Bumped 111 -> 114 adding the three agent attachment tools for RECEIVED
// mail attachments (ADR-20261001 F3, w4 spec US-3, #1171; founder Q4=A,
// 2026-10-02): list_email_attachments (descriptors only — no body bytes,
// no Seen change), read_email_attachment (text-only first wave; binary
// returns an explicit unsupported outcome plus the Save option), and
// download_email_attachment (the shared mailattachment service — same cap,
// naming, audit and refusals as the panel; destination always the
// workspace mail hierarchy, no path argument). All three are POST-MERGE
// additions, same rule as grep and create_email_draft above. Shipped
// ceiling: allow/allow/ask (defaults.go) — the save tool is a normal
// download-shaped write with the ordinary ask default and the ordinary
// Auto-approve classification, per the founder's explicit "no exception,
// no special mechanism" ruling; no new blocklist, scanner or third policy
// layer was added. Registered at every Hard-Constraint-6 touch point in
// the same commit (seed.go, defaults.go, ADR-090 inventory, Auto classes,
// EmailToolset).
//
// Bumped 114 -> 109: -4 for U9/DEL-23 (the four *_in_workspace sysagent task
// tools, deleted in aedb007a4 without moving this pin) and -1 for
// "switch_agent" (session-core DEL-07, U8: the agent-switch tool is gone; peer
// messaging and session navigation replace it).
//
// Bumped 109 -> 110 adding "answer_request" (founder, 2026-10-11, hands-on
// test Gap 5: "a reply should be a TOOL"): the explicit tool for answering a
// request a peer or connector sent. A plain conversational reply reaches
// nobody, so answering needed its own unambiguous call; it fronts the same
// reply admission as send_message reply_to. POST-MERGE addition, same rule as
// grep; ceiling "allow" (defaults.go), granted to every conversational role.
// 110 -> 119 (2026-10-13, omnipus-system-agent WU-2, spec §6.5 / FR-007 /
// FR-021): +9 request_secret, list_secrets, remove_secret,
// select_secret_version, connect_channel, connect_mailbox,
// set_agent_permissions, read_conversation, list_mailboxes — classified in
// the catalogue, ceiling, role inventories, custom constructor and Auto table
// in one commit.
// 119 -> 121 (T8, tool-parity r17): +3 get_task, get_plan, get_goal (§7.9
// read-back tools), -2 get_agent_tools and read_agent_metadata (retired by
// §7.12 in favour of get_agent), net +1; the other +1 reconciles a count the
// earlier pins had already left behind the catalog (the static list was 120 at
// the T8 checkpoint). The real count is len(allStaticToolNames), asserted below.
// 121 -> 120 (merge of skills r15 §10): retire create_skill/remove_skill (-2),
// add get_skill (+1); edit_skill remains under its supported action contract.
// 120 -> 121 (merge of channels FR-032): add set_channel_outbound (+1).
// 121 -> 122: preview_document (office-preview spec AD-13) gives agents one
// read-only document preview tool; the four format-specific skills stay skills.
// 122 -> 123 (merge of release/v0.1.1 into office-preview): +1 show_to_user
// (chat-links spec test 12, US-6 / FR-019).
// 123 -> 125 (browser parity #2306 FR-043): +2 browser_login and
// browser_steps (FR-036's 20-tool browser family; browser_upload_file was
// already counted).
// 125 -> 126 (create and change images #2310): +1 create_image.
const catalogSizeToday = 126

// currentKnowledgeToolNames is every knowledge_* tool presently in the
// catalog: ADR-068 D15.3's original six (the replacement for ADR-067's
// nine, superseded Stage 4, Wave 2) plus KB-1/KB-2's two additions above.
// Split by blast radius: three read (describe/find/read), knowledge_list
// (also read — KB-2a), knowledge_edit (one named file),
// knowledge_restructure (cascading rename/move/trash/restore),
// knowledge_configure (the schema/view control plane), knowledge_base_create
// (makes a new collection — KB-1).
//
// THIS VAR GROWS as the catalog grows — do not use it to check a FROZEN
// historical count (adr068OriginalSixKnowledgeToolNames below is that;
// TestCatalog_Stage4Arithmetic and TestCatalog_MergeArithmetic's own
// newKnowledgeToolCount consts are checked against IT, not this one, for
// exactly that reason).
var currentKnowledgeToolNames = map[string]bool{
	"knowledge_describe":    true,
	"knowledge_find":        true,
	"knowledge_read":        true,
	"knowledge_list":        true,
	"knowledge_edit":        true,
	"knowledge_restructure": true,
	"knowledge_configure":   true,
	"knowledge_base_create": true,
}

// adr068OriginalSixKnowledgeToolNames is ADR-068 D15.3's ORIGINAL six names,
// frozen as history. TestCatalog_Stage4Arithmetic and
// TestCatalog_MergeArithmetic check their own arithmetic against THIS var,
// not currentKnowledgeToolNames — those two tests are snapshots of
// arithmetic that was true at specific points in this project's history
// (Stage 4's exit, and the feat->release merge), and must not silently
// drift every time a LATER knowledge tool (knowledge_list,
// knowledge_base_create, …) is added to the live catalog.
var adr068OriginalSixKnowledgeToolNames = map[string]bool{
	"knowledge_describe":    true,
	"knowledge_find":        true,
	"knowledge_read":        true,
	"knowledge_edit":        true,
	"knowledge_restructure": true,
	"knowledge_configure":   true,
}

// retiredKnowledgeToolNames is ADR-067's nine, which ADR-068 supersedes.
// None of these may appear in allStaticToolNames any more — the retirement
// is a removal from the agent-callable catalog, not an addition alongside
// the six (which would put the catalog at 104, the shape ADR-068 D15.0
// explicitly rejects — revision 4's 107 was nine new tools alongside nine
// old ones).
var retiredKnowledgeToolNames = []string{
	"knowledge_search", "knowledge_graph", "knowledge_create",
	"knowledge_link", "knowledge_set_property", "knowledge_append_section",
	"knowledge_tasks", "knowledge_move", "knowledge_rename",
}

// TestCatalog_SizeIsPinned asserts the count ADR-068 D15.0 reasons from, so the
// ADR's prose cannot rot away from the code again.
func TestCatalog_SizeIsPinned(t *testing.T) {
	if got := len(allStaticToolNames); got != catalogSizeToday {
		t.Errorf("the static builtin tool catalog holds %d tools, expected %d.\n"+
			"This is ADR-068 D15.0's load-bearing number, not bookkeeping — read the "+
			"comment on catalogSizeToday in this file before changing it, and say in "+
			"the commit message which tool moved and why.", got, catalogSizeToday)
	}
}

// TestCatalog_HasNoDuplicates — a duplicate would make len() overstate the real
// surface, so the pinned count only means something alongside this.
func TestCatalog_HasNoDuplicates(t *testing.T) {
	seen := make(map[string]int, len(allStaticToolNames))
	for _, n := range allStaticToolNames {
		seen[n]++
	}
	for n, c := range seen {
		if c > 1 {
			t.Errorf("tool %q appears %d times in allStaticToolNames", n, c)
		}
	}
	if got := len(seen); got != catalogSizeToday {
		t.Errorf("catalog has %d unique names but %d entries — the pinned count of %d "+
			"is only meaningful if every entry is distinct",
			got, len(allStaticToolNames), catalogSizeToday)
	}
}

// TestCatalog_KnowledgeToolCount pins the exact current knowledge_* names
// present in the catalog — the other half of the arithmetic: without it, a
// change could retire eight of the nine and add seven of the eight and
// still satisfy a bare count that had been adjusted to match.
func TestCatalog_KnowledgeToolCount(t *testing.T) {
	want := make(map[string]bool, len(currentKnowledgeToolNames))
	for n := range currentKnowledgeToolNames {
		want[n] = true
	}

	found := 0
	for _, n := range allStaticToolNames {
		if !strings.HasPrefix(n, "knowledge_") {
			continue
		}
		found++
		if !want[n] {
			t.Errorf("unexpected knowledge_* tool %q in the catalog — "+
				"currentKnowledgeToolNames does not name it", n)
			continue
		}
		delete(want, n)
	}
	for n := range want {
		t.Errorf("currentKnowledgeToolNames names %q as one of the current knowledge "+
			"tools, but it is not in the catalog", n)
	}
	if found != len(currentKnowledgeToolNames) {
		t.Errorf("catalog holds %d knowledge_* tools, expected %d",
			found, len(currentKnowledgeToolNames))
	}
}

// TestCatalog_RetiredKnowledgeToolsAreGone proves the nine ADR-067 names are
// actually ABSENT, not merely uncounted — a name could vanish from
// TestCatalog_KnowledgeToolCount's tally through a typo (e.g. a stray
// underscore) rather than a genuine retirement, and that typo'd name would
// still be silently present in the catalog, occupying a policy-coverage slot
// nobody intended to keep.
func TestCatalog_RetiredKnowledgeToolsAreGone(t *testing.T) {
	present := make(map[string]bool, len(allStaticToolNames))
	for _, n := range allStaticToolNames {
		present[n] = true
	}
	for _, n := range retiredKnowledgeToolNames {
		if present[n] {
			t.Errorf("retired ADR-067 tool %q is still in the catalog — ADR-068 D15 "+
				"replaces the nine, it does not keep any of them alongside the six", n)
		}
	}
}

// TestCatalog_Stage4Arithmetic states the arithmetic Stage 4 was built to
// satisfy on feat/library-improvements' OWN history — 98 - 9 + 6 = 95 — so
// that history stays traceable to the decision that set it. This is no
// longer catalogSizeToday's arithmetic (the feat -> release merge changed
// what catalogSizeToday means; see TestCatalog_MergeArithmetic below), but
// it remains a true, checkable fact about how feat/library-improvements
// itself got to 95 knowledge-inclusive tools, independent of the merge.
func TestCatalog_Stage4Arithmetic(t *testing.T) {
	const (
		preStage4Size          = 98
		retiredCount           = 9
		newKnowledgeToolCount  = 6
		featBranchSizeAfterD15 = 95
	)
	if retiredCount != len(retiredKnowledgeToolNames) {
		t.Fatalf("retiredCount const says %d but retiredKnowledgeToolNames holds %d names",
			retiredCount, len(retiredKnowledgeToolNames))
	}
	// Checked against the FROZEN adr068OriginalSixKnowledgeToolNames, not
	// currentKnowledgeToolNames — this is a fact about Stage 4's exit state,
	// which must stay 6 regardless of how many knowledge tools the LIVE
	// catalog holds today (see adr068OriginalSixKnowledgeToolNames' own doc
	// comment).
	if newKnowledgeToolCount != len(adr068OriginalSixKnowledgeToolNames) {
		t.Fatalf("newKnowledgeToolCount const says %d but adr068OriginalSixKnowledgeToolNames holds %d names",
			newKnowledgeToolCount, len(adr068OriginalSixKnowledgeToolNames))
	}
	got := preStage4Size - retiredCount + newKnowledgeToolCount
	if got != featBranchSizeAfterD15 {
		t.Fatalf("ADR-068 D15.0's Stage 4 arithmetic on feat/library-improvements is "+
			"%d - %d + %d = %d, but featBranchSizeAfterD15 says %d. One of the numbers "+
			"in this file is wrong.",
			preStage4Size, retiredCount, newKnowledgeToolCount, got, featBranchSizeAfterD15)
	}
}

// TestCatalog_MergeArithmetic states the arithmetic that actually explains
// catalogSizeToday: release/v0.1.1's own catalog (95 tools, zero
// knowledge_* entries — an independent evolution off the same 89-tool
// ancestor feat/library-improvements branched from, verified via
// `git merge-base` of the two merge parents) plus the six ADR-068 D15.3
// knowledge tools feat/library-improvements contributed at the merge, plus
// postMergeAdditions — every static builtin tool name added to the catalog
// AFTER that merge landed, independent of the merge's own arithmetic. Unlike
// TestCatalog_Stage4Arithmetic (a fact about one branch's own history), the
// first two terms here are the fact about what the merge actually did — see
// the "THE FEAT→RELEASE MERGE" comment above; postMergeAdditions is simply
// the running tally of everything since.
//
// Review finding F6: this test used to compare its arithmetic against
// catalogSizeToday — a constant declared a few lines above IN THIS SAME
// FILE, never against allStaticToolNames (the actual production catalog).
// Four local constants agreeing with each other proves the person editing
// this file did their bookkeeping, not that any of it still matches the
// real catalog: a coordinated (but wrong) edit to catalogSizeToday and
// postMergeAdditions together could stay green forever without the catalog
// itself ever changing. TestCatalog_SizeIsPinned already pins
// catalogSizeToday against len(allStaticToolNames) — that is this file's
// real discriminator — so this test now closes the loop by comparing its
// OWN arithmetic against len(allStaticToolNames) directly, making the
// merge-history narrative traceable to the actual code instead of to
// another hardcoded number.
func TestCatalog_MergeArithmetic(t *testing.T) {
	const (
		releaseV011BaselineSize = 95
		newKnowledgeToolCount   = 6
		// postMergeAdditions started with "grep" (ADR-081 D11, FR-009),
		// then knowledge_list and knowledge_base_create (KB-1/KB-2,
		// defect-list-knowledge-base-ux-2026-09-08.md, founder-ratified
		// 2026-09-08) — all added to allStaticToolNames ahead of (grep) or
		// alongside (the two knowledge names) their own implementation.
		// Bump this alongside catalogSizeToday, in the same commit,
		// whenever a tool is added post-merge.
		postMergeAdditions = 25 // +1 preview_document (office-preview AD-13); +1 set_channel_outbound (channels FR-032); r15 §10: -2 retired skill verbs +1 get_skill; +9 omnipus-system-agent §6.5 tools (WU-2, 2026-10-13); +1 answer_request (founder Gap 5, 2026-10-11); +3 goal-flow; +2 ADR-090 readback; +1 environment_setup; +1 create_email_draft (email-mail-view spec §2.7 point 6); +3 mail attachment tools (ADR-20261001 F3, w4 spec US-3, founder Q4=A); -4 four *_in_workspace task tools (U9/DEL-23); -1 switch_agent (U8/DEL-07); +3 get_task/get_plan/get_goal and -2 get_agent_tools/read_agent_metadata (T8 r17 7.9, 7.12), +1 reconciling the earlier count; +1 show_to_user (chat-links spec test 12, US-6 / FR-019); +2 browser_login and browser_steps (browser parity #2306 FR-043); +1 create_image (#2310)
	)
	// Checked against the FROZEN adr068OriginalSixKnowledgeToolNames, not
	// currentKnowledgeToolNames — this arithmetic is a fact about what the
	// feat->release merge itself contributed, which must stay 6 regardless
	// of how many knowledge tools the LIVE catalog holds today (knowledge_list
	// and knowledge_base_create are counted in postMergeAdditions above
	// instead).
	if newKnowledgeToolCount != len(adr068OriginalSixKnowledgeToolNames) {
		t.Fatalf("newKnowledgeToolCount const says %d but adr068OriginalSixKnowledgeToolNames holds %d names",
			newKnowledgeToolCount, len(adr068OriginalSixKnowledgeToolNames))
	}
	got := releaseV011BaselineSize + newKnowledgeToolCount + postMergeAdditions
	realCount := len(allStaticToolNames)
	if got != realCount {
		t.Fatalf("the merge arithmetic plus post-merge additions is %d + %d + %d = %d, but the catalog "+
			"actually holds %d tools (len(allStaticToolNames); catalogSizeToday says %d). One of the "+
			"numbers in this file is wrong, or the catalog changed without a matching postMergeAdditions bump.",
			releaseV011BaselineSize, newKnowledgeToolCount, postMergeAdditions, got, realCount, catalogSizeToday)
	}
}
