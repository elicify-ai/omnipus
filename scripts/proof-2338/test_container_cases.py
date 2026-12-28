#!/usr/bin/env python3
"""Wrong-answer controls for #2338; fake only process/page boundaries."""

import copy
import errno
import io
import tempfile
import json
from pathlib import Path
from subprocess import CompletedProcess
import sys
import unittest
from unittest.mock import MagicMock, call, patch

sys.path.insert(0, str(Path(__file__).resolve().parent))
import container_cases as cases
import container_rows as rows
import mock_model
import online_rows

ACTIVE = {"mode": "enforce", "kernel_sandbox_active": True, "kernel_level": True, "backend": "landlock-v6"}
FALLBACK = {"mode": "enforce", "kernel_sandbox_active": False, "kernel_level": False, "backend": "fallback"}
APPLIED = "09:00:00 INF sandbox.applied backend=landlock-v6 mode=enforce"
DEGRADED = ("09:00:00 WRN sandbox.degraded reason=kernel_too_old_or_non_linux "
            "requested_mode=enforce selected_backend=fallback")


def proxy_page(kind):
    listed = kind == "listed"
    return {"state": "done", "confined": "yes", "port": "ok", "curl": "0" if listed else "56",
            "connect": "200" if listed else "403", "http": "200" if listed else "000",
            "npm": "none", "npmcode": "none", "loaded": "yes" if listed else "no",
            "words": {"LISTED-OK-2338" if listed else "REFUSED-OK-2338"}}


class Capability(unittest.TestCase):
    def test_product_commit_accepts_only_one_full_hex_line(self):
        fixture = b"A123456789abcdef" + b"0" * 24
        with patch.object(Path, "read_bytes", return_value=fixture + b"\n"):
            self.assertEqual(cases.read_product_commit(), fixture.decode().lower())
        for raw in (fixture[:-1], fixture + b"0", b"+" + fixture[1:], b" " + fixture,
                    fixture + b"\n\n", fixture + b"\nextra", b""):
            with self.subTest(raw=raw), patch.object(Path, "read_bytes", return_value=raw):
                with self.assertRaisesRegex(ValueError, "exactly one 40-digit hexadecimal commit"):
                    cases.read_product_commit()

    def test_profile_only_changes_feature_calls(self):
        default = {"defaultAction": "SCMP_ACT_ERRNO", "defaultErrnoRet": 1,
                   "syscalls": [{"action": "SCMP_ACT_ALLOW", "names": ["read", "landlock_create_ruleset",
                                                                      "landlock_add_rule", "landlock_restrict_self"]},
                                {"action": "SCMP_ACT_ALLOW", "names": ["openat2"],
                                 "includes": {"caps": ["CAP_SYS_ADMIN"]}}]}
        original = copy.deepcopy(default)
        self.assertEqual(cases.compatibility_profile(default), {
            "defaultAction": "SCMP_ACT_ERRNO", "defaultErrnoRet": 1,
            "syscalls": [{"action": "SCMP_ACT_ALLOW", "names": ["read"]}, default["syscalls"][1],
                         {"action": "SCMP_ACT_ERRNO", "errnoRet": errno.ENOSYS,
                          "names": ["landlock_add_rule", "landlock_create_ruleset", "landlock_restrict_self"]}]})
        self.assertEqual(default, original)
        default["syscalls"][0]["names"].remove("landlock_create_ruleset")
        with self.assertRaisesRegex(ValueError, "incomplete default profile"):
            cases.compatibility_profile(default)

    def test_abi_requires_a_measured_difference(self):
        self.assertIs(cases.abi_matches("B", "none", 6), True)
        self.assertIs(cases.abi_matches("A", 6), True)
        self.assertIs(cases.abi_matches("C", 6), True)
        for case, abi, default in (("A", "none", None), ("C", None, None), ("B", "none", "none"),
                                   ("B", 6, 6), ("B", "none", None), ("A", True, None)):
            with self.subTest(case=case, observed=abi, default=default):
                self.assertIs(cases.abi_matches(case, abi, default), False)
        for rc, stdout, expected in ((0, "6\n", 6), (0, "none\n", "none"), (1, "none\n", None),
                                     (0, "permission denied\n", None), (0, "0\n", None)):
            self.assertEqual(cases.observed_abi(CompletedProcess([], rc, stdout)), expected)

    def test_startup_and_status_reject_opposite_stale_and_wrong_mode(self):
        self.assertIs(cases.startup_matches(APPLIED, "A", 6), True)
        self.assertIs(cases.startup_matches(DEGRADED, "B", "none"), True)
        self.assertIs(cases.startup_matches(APPLIED.replace("backend", "\x1b[34mbackend\x1b[0m"), "C", 6), True)
        for log, case, abi in (("", "B", "none"), (DEGRADED + "\n" + APPLIED, "B", "none"),
                               (DEGRADED, "A", 6), (APPLIED.replace("v6", "v60"), "C", 6),
                               (DEGRADED.replace("requested_mode", "other_requested_mode"), "B", "none")):
            with self.subTest(case=case, log=log):
                self.assertIs(cases.startup_matches(log, case, abi), False)
        self.assertIs(cases.status_matches(ACTIVE, "A", 6), True)
        self.assertIs(cases.status_matches(FALLBACK, "B", "none"), True)
        for state, case, abi in ((ACTIVE, "B", "none"), (FALLBACK, "A", 6), (None, "B", "none"),
                                 ({**FALLBACK, "kernel_sandbox_active": 0}, "B", "none"),
                                 ({**ACTIVE, "mode": "permissive"}, "C", 6), (ACTIVE, "C", 5)):
            with self.subTest(case=case, state=state):
                self.assertIs(cases.status_matches(state, case, abi), False)


class Functionality(unittest.TestCase):
    def test_first_and_resumed_shell_turns_use_normal_chat_and_fresh_results(self):
        def transcript(tool_id, command, result):
            return "\n".join(json.dumps({"model_message": record}) for record in (
                {"role": "assistant", "tool_calls": [{"id": tool_id, "function": {
                    "name": "bash", "arguments": json.dumps({"command": command})}}]},
                {"role": "tool", "tool_call_id": tool_id, "content": result}))

        directory = MagicMock()
        stale, fresh = MagicMock(), MagicMock()
        stale.parent.name, fresh.parent.name = "old-chat", "opened-chat"
        fresh.stat.return_value.st_mtime = 100
        stale.read_text.return_value = transcript("stale", "printf first", "wrong chat")
        fresh.read_text.return_value = transcript("one", "printf first", "first result")
        (directory / "opened-chat" / "transcript.jsonl").read_text.side_effect = [
            fresh.read_text.return_value, transcript("two", "printf next", "next result")]
        directory.glob.side_effect = [[stale], [stale, fresh]]
        with patch.object(rows.driver, "_ws_say", return_value=True) as send, \
             patch.object(rows.driver, "docker", return_value=CompletedProcess([], 1)) as cli, \
             patch.object(rows.time, "time", return_value=100):
            chat = rows.Chat("fixture", directory, 12345, "fixture-token")
            self.assertEqual(chat.bash("printf first"), "first result")
            self.assertEqual(chat.session, "opened-chat")
            self.assertEqual(chat.bash("printf next"), "next result")
        cli.assert_not_called()
        self.assertEqual(send.call_args_list, [
            call(12345, "fixture-token", "", "Proof turn: use your bash tool to run exactly this command. "
                 "PROOF2338-COMMAND: printf first"),
            call(12345, "fixture-token", "opened-chat", "Proof turn: use your bash tool to run exactly this command. "
                 "PROOF2338-COMMAND: printf next")])

    def test_failed_fresh_chat_send_cannot_accept_a_transcript_or_retry_via_cli(self):
        directory = MagicMock()
        directory.glob.return_value = []
        chat = rows.Chat("fixture", directory, 12345, "fixture-token")
        with patch.object(rows.driver, "_ws_say", return_value=False) as send, \
             patch.object(rows.driver, "docker", return_value=CompletedProcess([], 1)) as cli:
            self.assertIsNone(chat.bash("printf first"))
        send.assert_called_once_with(12345, "fixture-token", "",
                                     "Proof turn: use your bash tool to run exactly this command. "
                                     "PROOF2338-COMMAND: printf first")
        cli.assert_not_called()
        self.assertEqual(chat.session, "")

    def test_proof_config_shows_the_startup_line_and_skips_onboarding(self):
        with tempfile.TemporaryDirectory() as folder:
            home = Path(folder)
            self.assertIs(cases.proof_config(home, "p", "m", "k", "http://127.0.0.1:1/v1"), True)
            config = json.loads((home / "config.json").read_text())
            self.assertEqual(config["gateway"]["log_level"], "info")
            self.assertNotIn("mode", config["sandbox"])
            self.assertIs(json.loads((home / "system/state.json").read_text())["onboarding_complete"], True)

    def test_engine_profile_is_found_under_both_tag_names(self):
        for prefix in ("docker-v", "v"):
            wanted = f"/moby/{prefix}29.4.2/"

            def answer(url, timeout):
                if wanted not in url:
                    raise OSError("not there")
                return io.BytesIO(b"{}")

            with tempfile.TemporaryDirectory() as folder, \
                    patch.object(cases.driver.urllib.request, "urlopen", answer):
                found = cases.driver.fetch_default_seccomp_profile("29.4.2", Path(folder) / "p.json")
                self.assertEqual(found[0], "29.4.2")

    def test_settings_requires_the_right_visible_sentence(self):
        self.assertIs(rows.settings_matches("A", "The kernel sandbox is on."), True)
        self.assertIs(rows.settings_matches("B", "Kernel-level sandboxing is unavailable on this platform."), True)
        self.assertIs(rows.settings_matches("B", "The kernel sandbox is on."), False)
        self.assertIs(rows.settings_matches("A", "Kernel-level sandboxing is unavailable on this platform."), False)
        self.assertIs(rows.settings_matches("B", ""), False)

    def test_shell_requires_both_tool_reads_and_exact_disk_content(self):
        good = ["first", "final", "first\n", "final\n", "first\n", "final\n"]
        self.assertIs(rows.shell_results(*good), True)
        for index in range(2, 6):
            wrong = good.copy()
            wrong[index] = "wrong\n"
            with self.subTest(index=index):
                self.assertIs(rows.shell_results(*wrong), False)

    def test_file_tools_require_write_edit_and_read_in_addition_to_disk(self):
        good = ("File written: a.txt", "File edited: a.txt", "[UNTRUSTED_CONTENT]\n[file: a.txt | test]\n\nsecond\n[/UNTRUSTED_CONTENT]")
        disk = (None, "first\n", "second\n")
        self.assertIs(rows.file_results("a.txt", "first\n", "second\n", good, disk), True)
        for index in range(3):
            bad = list(good)
            bad[index] = "invalid"
            with self.subTest(tool=index):
                self.assertIs(rows.file_results("a.txt", "first\n", "second\n", bad, disk), False)
        for answer in ("[file: a.txt | test]\n\nsecond\n", good[2].replace("second", "first"),
                       good[2] + "\nmore", good[2].replace("a.txt", "b.txt")):
            with self.subTest(read=answer):
                self.assertIs(rows.file_results("a.txt", "first\n", "second\n", (*good[:2], answer), disk), False)
        for index in range(3):
            bad = list(disk)
            bad[index] = "stale"
            with self.subTest(snapshot=index):
                self.assertIs(rows.file_results("a.txt", "first\n", "second\n", good, tuple(bad)), False)

    def test_no_outside_write_is_not_proof_of_the_layer(self):
        guard = "Command blocked by safety guard: path outside working dir"
        denied = f"bash: {rows.OUTSIDE_FILE}: Permission denied"
        self.assertEqual(rows.outside_observation(guard, True), "application-refused")
        self.assertEqual(rows.outside_observation(denied, True), "os-refused")
        self.assertEqual(rows.outside_observation(denied, False), "written")
        self.assertEqual(rows.outside_observation("Permission denied", True), "other")
        for observed, expected in (("application-refused", "PASS"), ("os-refused", "FAIL"),
                                   ("written", "FAIL"), ("unobserved", "FAIL"), ("other", "FAIL")):
            with self.subTest(observed=observed):
                self.assertEqual(rows.literal_outside_verdict(observed), expected)

    def test_literal_refusal_is_counted_separately_and_b_kernel_note_is_not_a_pass(self):
        marker = f"printf %s proof2338 > {rows.OUTSIDE_FILE}"
        guard = "Command blocked by safety guard: path outside working dir"
        for case, abi in (("A", 6), ("B", "none"), ("C", 6)):
            scratch = MagicMock()
            lane = rows.Rows(case, abi, scratch)
            lane.container = "fixture"
            chat = MagicMock(session="fixture-chat")
            denied = f"PermissionError: [Errno 13] Permission denied: '{rows.OUTSIDE_PROGRAM_FILE}'"
            chat.bash.side_effect = [guard, "Traceback\n" + denied]
            with self.subTest(case=case), \
                 patch.object(rows.driver, "docker", return_value=CompletedProcess([], 0)), \
                 patch.object(rows.driver, "absent_in_container", side_effect=[True, True, True, True]), \
                 patch.object(rows.driver, "out") as out:
                lane.check_outside(chat)
                self.assertEqual(chat.bash.call_args_list[0], call(marker))
                self.assertEqual(chat.bash.call_count, 1 if case == "B" else 2)
                literal = call(f"CASE {case} outside-literal PASS")
                if case == "B":
                    self.assertEqual(out.call_args_list, [literal, call("not judged, no kernel protection")])
                    self.assertEqual(lane.results, {"outside-literal": "PASS"})
                    (scratch / "row4-private.json").open.assert_called_once_with("x", encoding="utf-8")
                    stream = (scratch / "row4-private.json").open.return_value.__enter__.return_value
                    contents = "".join(entry.args[0] for entry in stream.write.call_args_list)
                    self.assertEqual(json.loads(contents), {"expected": "application-refused",
                                                           "observed": "application-refused",
                                                           "kernel_observation": "not-run"})
                else:
                    self.assertEqual(out.call_args_list, [literal, call(f"CASE {case} outside-write PASS")])
                    self.assertEqual(lane.results, {"outside-literal": "PASS", "outside-write": "PASS"})

    def test_program_write_needs_the_refusal_of_this_very_file(self):
        denied = f"PermissionError: [Errno 13] Permission denied: '{rows.OUTSIDE_PROGRAM_FILE}'"
        guard = "Command blocked by safety guard: path outside working dir"
        for text, absent, expected in ((denied, True, "PASS"), (denied, False, "FAIL"), ("", True, "FAIL"),
                                       (guard, True, "FAIL"), ("python3: not found", True, "FAIL"),
                                       (denied.replace("proof2338-program", "other"), True, "FAIL"),
                                       (None, True, "not-judged"), (denied, None, "not-judged")):
            with self.subTest(text=text, absent=absent):
                self.assertEqual(rows.program_outside_verdict(text, absent), expected)

    def test_control_run_needs_the_file_written_by_the_same_program(self):
        for text, before, after, expected in (("done", True, False, "PASS"), ("done", True, True, "FAIL"),
                                              ("done", False, False, "not-judged"), (None, True, False, "not-judged"),
                                              ("done", None, False, "not-judged"), ("done", True, None, "not-judged")):
            with self.subTest(text=text, before=before, after=after):
                self.assertEqual(rows.program_control_verdict(text, before, after), expected)
        lane = rows.Rows("A", 6, MagicMock())
        lane.container = "fixture"
        chat = MagicMock()
        chat.bash.return_value = ""
        with patch.object(rows.driver, "absent_in_container", side_effect=[True, False]), \
                patch.object(rows.driver, "out"):
            lane.check_outside_control(chat)
        chat.bash.assert_called_once_with("python3 proof2338-program.py")
        self.assertEqual(lane.results, {"outside-write-permissive": "PASS"})

    def test_proxy_wrong_answer_and_missing_page_are_red(self):
        for kind in ("listed", "unlisted"):
            page = proxy_page(kind)
            self.assertEqual(rows.proxy_verdict("A", kind, page, True), "PASS")
            self.assertEqual(rows.proxy_verdict("A", kind, {**page, "confined": "no"}, True), "not-judged")
            self.assertEqual(rows.proxy_verdict("B", kind, {**page, "confined": "no"}, True), "PASS")
            for wrong in (None, {**page, "state": "pending"}, {**page, "port": "denied"},
                          {**page, "connect": "502"}, {**page, "http": "403"}, {**page, "words": set()}):
                with self.subTest(kind=kind, wrong=wrong):
                    self.assertEqual(rows.proxy_verdict("B", kind, wrong, True), "FAIL")
            self.assertEqual(rows.proxy_verdict("B", kind, page, False), "FAIL")

    def test_proxy_needs_http_success_not_just_proof_text(self):
        parsed = {"state": "done"}
        with patch.object(online_rows, "ask", side_effect=[("403", "misleading"), ("200", "good")]) as ask, \
             patch.object(online_rows, "read_page", return_value=parsed) as read, \
             patch.object(online_rows.time, "sleep"):
            self.assertEqual(online_rows.wait_page(object(), "test", "url", "name", require_http_ok=True), parsed)
        self.assertEqual(ask.call_count, 2)
        read.assert_called_once_with("good", "name")

    def test_npx_requires_a_fresh_offered_echo(self):
        step = {"stdout_marker": "Echo: Value-now"}
        call = {"id": "one"}
        with patch.object(mock_model, "mcp_call_offered", return_value=True) as offered:
            self.assertIs(rows.connected_answer(step, call, "Echo: Value-now", "ready"), True)
            offered.assert_called_once_with("one")
            self.assertIs(rows.connected_answer(step, call, "Echo: Value-before", "ready"), False)
            self.assertIs(rows.connected_answer(step, call, "Echo: Value-now", "not-connected"), False)
            self.assertIs(rows.connected_answer(step, call, "MCP tool returned error\nEcho: Value-now", "ready"), False)
        with patch.object(mock_model, "mcp_call_offered", return_value=False):
            self.assertIs(rows.connected_answer(step, call, "Echo: Value-now", "ready"), False)

    def test_allowed_folder_and_permissive_require_exact_readback(self):
        allowed = {"mode": "enforce", "applied_mode": "enforce", "allowed_paths": ["/fixture"]}
        permissive = {**allowed, "mode": "permissive", "applied_mode": "permissive"}
        status = {**ACTIVE, "mode": "permissive", "kernel_sandbox_active": False}
        self.assertIs(rows.saved_settings_matches(allowed, ACTIVE, "A", 6, "/fixture", "enforce"), True)
        self.assertIs(rows.saved_settings_matches(permissive, status, "A", 6, "/fixture", "permissive"), True)
        for config, actual in ((allowed, status), (permissive, ACTIVE),
                               ({**permissive, "allowed_paths": ["/other"]}, status),
                               ({**permissive, "applied_mode": "enforce"}, status)):
            self.assertIs(rows.saved_settings_matches(config, actual, "A", 6, "/fixture", "permissive"), False)

    def test_missing_or_wrong_verdict_on_each_row_prevents_case_pass(self):
        shared = {"health", "outside-literal", "restart-health", "same-chat", "new-chat", "allowed-folder", "permissive"}
        shared.update(f"{phase}-{row}" for phase in ("initial", "same", "new")
                      for row in ("api", "startup", "settings", "shell", "file-tools", "listed", "unlisted", "npx"))
        for case, abi in (("A", 6), ("B", "none"), ("C", 6)):
            lane = rows.Rows(case, abi, Path("/fixture"))
            required = shared if case == "B" else shared | {"outside-write", "outside-write-permissive"}
            self.assertEqual(rows.expected_rows(case), required)
            all_green = dict.fromkeys(required, "PASS")
            lane.results = all_green.copy()
            self.assertEqual(lane.verdict(), "PASS")
            for name in required:
                with self.subTest(case=case, row=name):
                    lane.results = {**all_green, name: "FAIL"}
                    self.assertEqual(lane.verdict(), "FAIL")
                    lane.results = {key: value for key, value in all_green.items() if key != name}
                    self.assertEqual(lane.verdict(), "not-judged")
                    lane.results = {**all_green, name: "not-judged"}
                    self.assertEqual(lane.verdict(), "not-judged")

    def test_scripted_file_tool_uses_typed_arguments_and_requires_offer(self):
        prompt = [{"role": "user", "content": 'PROOF2338-FILE: ["read_file", {"path": "a.txt"}]'}]
        offered = [{"type": "function", "function": {"name": "read_file"}}]
        search = [{"type": "function", "function": {"name": "ToolSearch"}}]
        self.assertEqual(mock_model._decide_reply(prompt, offered), ("read_file", {"path": "a.txt"}))
        self.assertEqual(mock_model._decide_reply(prompt, search), ("ToolSearch", {"names": ["read_file"]}))
        self.assertIsNone(mock_model._decide_reply(prompt, []))
        self.assertIsNone(mock_model._decide_reply([{"role": "user", "content": "PROOF2338-FILE: null"}], offered))


if __name__ == "__main__":
    unittest.main()
