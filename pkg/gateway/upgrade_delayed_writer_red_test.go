//go:build goolm && stdjson

package gateway

import "testing"

// TestUpgrade_DelayedWriterKeepsLaterChange is test row 72 of the Skills &
// Tools spec (rev 13b + amendment 072f09d2a, the Test table section, row 72; S-110;
// NM-01, the one-writer rule on line 412 and the lock order on line 437).
//
// The rule under test: every write of config.json or of an agent record is ONE
// read-convert-change-replace cycle under that file's ordinary writer lock, and
// each writer hands in only its own change, applied to the document read inside
// the lock. A writer that was delayed (parked) therefore cannot erase what a
// later writer saved, and a writer whose work was already done by another one
// writes nothing.
//
// The row is large, so it is built in groups, one file and one commit per group.
// Each group is a function in its own file named in the list below; the group
// functions are added to this dispatcher by the commit that adds their file.
//
//	Q  once   upgrade_delayed_writer_once_red_test.go
//	   The Q-ONCE rows (team-lead, 2026-11-29): a REST create and an update over
//	   a gateway WITH a channel manager answer 201 / 200 and the writer's change
//	   is applied once.
//	C  config upgrade_delayed_writer_config_red_test.go
//	   Items (a), (b) and (e) of the row, plus the named-change twin (a2): a
//	   delayed config.json writer (a command-line load converting an old file,
//	   a named change, the real reload loader under a no-op flock) against a
//	   gateway PATCH of plan to Deny, and a second converter that writes nothing.
//	R  record upgrade_delayed_writer_record_red_test.go
//	   Item (c) of the row, on Mia's agent record: ConvertAgentRecords parked
//	   while Store.Update changes her plan override, its orientation twin (the
//	   Update parked, the converter writes nothing) and two whole-record writer
//	   pairs (UpdateRaw against Update, both orientations), each seen waiting by
//	   the stack barrier before the parked writer is released.
//	F1 sysagent upgrade_delayed_writer_sysagent_red_test.go
//	   Items (f), (f1), (f2), (f3) and (f4) of the row: the system agent's own
//	   tools (configure_provider, remove_mcp_server, set_config) on the
//	   gateway's real wiring against an earlier or a delayed writer of
//	   config.json: the stored document read inside the lock keeps the other
//	   writer's change, the unknown members and the converted skill values, the
//	   live config equals the stored file afterwards, and the later commit wins.
//	F2 setconfig upgrade_delayed_writer_setconfig_red_test.go
//	   Items (f3a) and (f7) of the row: set_config as a named operation. The
//	   typed copy decides what the written key becomes, the stored document keeps
//	   every member the typed copy cannot carry (an unknown member, a stored
//	   text allow_from, a default the load filled in), a null changes exactly
//	   what today's tool changes, and a changed providers list or a type change
//	   the typed copy cannot carry is refused with the spec's two sentences and
//	   leaves the file byte-identical.
//	F3 providers upgrade_delayed_writer_providers_red_test.go
//	   Items (f5), (f6) and (f8) of the row: the provider rows. configure_provider
//	   changes every row of one provider on the first try whatever its stored
//	   spelling, writes the default list only when the file stores no providers,
//	   writes exactly one row for a stored empty list and appends a new provider
//	   without touching a stored row; the reorder, equal-rows, removal and
//	   addition shapes (R5-01, R6-01) lose no stored member, through set_config
//	   (refused) and through configure_provider behind another writer.
//	G1 named upgrade_delayed_writer_named_ops_red_test.go
//	   Items (i), (j) and (s) of the row: what the live config holds after a
//	   system-agent save that was refused (remove_mcp_server hitting the last-old-
//	   value check of a deferred file, behind another writer) or that changed
//	   nothing (set_config and configure_provider with the stored value) while the
//	   stored file held newer values than the live config. The stored view is
//	   installed after the refusal, nothing of the rejected change is published,
//	   no normal reload runs while configMu is held (a tripwire in both places a
//	   reload starts from), the retry after the repair succeeds, and an agent
//	   another writer added in the window stays in the roster.
//	G2 heal upgrade_delayed_writer_heal_red_test.go
//	   Items (g) and (h) of the row: the real pairing writer against a turn-start
//	   heal, run concurrently many times with a deadlock detector (both finish,
//	   both changes are kept), a deterministic complement (labelled as an addition
//	   beyond the literal row) that the pairing writer reads the agent loop before
//	   it takes the config.json lock, and a system-agent save during a deferred
//	   file (the live config keeps the converted view; a real turn reads it back,
//	   relative to the same turn before the save). This group uses the real-turn
//	   harness of test 70, which is built only with the goolm and stdjson tags (the
//	   tags every build of this package needs); this dispatcher carries the same
//	   tag, so it can name the group.
//
// Shared kit of every group: upgrade_delayed_writer_kit_red_test.go.
//
// Spec items not yet driven are listed in the commit message of the group that
// comes next, never silently left out. A seam the spec names that does not
// exist is a loud t.Fatal whose message starts with BLOCKED, never a t.Skip.
func TestUpgrade_DelayedWriterKeepsLaterChange(t *testing.T) {
	t.Run("Q_once_per_write_over_rest", dwOnceGroup)
	t.Run("C_config_json_delayed_writers", dwConfigGroup)
	t.Run("R_agent_record_delayed_writers", dwRecordGroup)
	t.Run("F1_system_agent_operations", dwSysagentGroup)
	t.Run("F2_set_config_shapes", dwxSetConfigGroup)
	t.Run("F3_provider_row_shapes", dwyProviderRowsGroup)
	t.Run("G1_named_operation_results", dwzSystemAgentGroup)
	t.Run("G2_heal_against_the_pairing_writer_and_a_deferred_save", dwgHealGroup)
}
