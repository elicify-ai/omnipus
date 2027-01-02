#!/usr/bin/env python3
"""Parsed-workflow proofs for the chief's additional CI wiring requirements.

Uses PyYAML for this local proof. The aggregate CLI is real. Only GitHub's
process/network boundary is replaced with the quarantine fixture provider.
"""
import importlib.util
import json
import os
from pathlib import Path
import re
import select
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import unittest

import yaml

ROOT = Path(__file__).resolve().parent.parent
# The workflow tree under audit. CI_TEST_WORKFLOW_DIR points the suite at a
# saved snapshot of the pre-change workflows (efa91322d1) for the RED proof;
# by default this checkout's own .github/workflows is audited.
WORKFLOW_DIR = Path(os.environ.get('CI_TEST_WORKFLOW_DIR', str(ROOT / '.github/workflows')))
spec = importlib.util.spec_from_file_location('quarantine_fixtures', ROOT / 'scripts/ci-quarantine.test.py')
fixtures = importlib.util.module_from_spec(spec)
spec.loader.exec_module(fixtures)
spec = importlib.util.spec_from_file_location('bounded_process', ROOT / 'scripts/bounded_process.py')
bounded = importlib.util.module_from_spec(spec)
spec.loader.exec_module(bounded)


def condition(expression, outcomes, conclusions):
    """Small documented Actions subset; reject unsupported expressions."""
    if expression is None:
        return not any(c in ('failure', 'cancelled') for c in conclusions)
    expression = expression.removeprefix('${{').removesuffix('}}').strip()
    always = 'always()' in expression
    terms = expression.split('&&')
    result = True
    for term in terms:
        term = term.strip()
        if term == 'always()':
            continue
        match = re.fullmatch(r"steps\.([A-Za-z_][A-Za-z0-9_-]*)\.outcome\s*(==|!=)\s*'(success|failure|skipped|cancelled)'", term)
        if not match:
            raise ValueError('unmodelled condition: ' + term)
        actual = outcomes.get(match[1], 'skipped')
        result = result and ((actual == match[3]) if match[2] == '==' else (actual != match[3]))
    return result and (always or not any(c in ('failure', 'cancelled') for c in conclusions))


def download_suffix(steps, start, supplied):
    """Execute local fail guard; fake only the two network action outcomes."""
    outcomes, conclusions, attempts, executed, guard_exits = {}, [], 0, [], []
    for index, step in enumerate(steps[start:]):
        # Stop before the existing audit consumer. It is outside this retry unit.
        if index and 'evidence_retry' != step.get('id') and step.get('name') != 'Fail if both evidence downloads failed':
            break
        if not condition(step.get('if'), outcomes, conclusions):
            outcome = 'skipped'
        elif step.get('uses') == 'actions/download-artifact@v7':
            if attempts >= len(supplied):
                raise ValueError('download attempted beyond the one permitted retry')
            outcome = supplied[attempts]
            attempts += 1
            executed.append(step['name'])
        elif 'run' in step:
            run = bounded.run(['bash', '-e', '-o', 'pipefail', '-c', step['run']], 120, 'the step', cwd=ROOT)
            outcome = 'success' if run.returncode == 0 else 'failure'
            print('real_download_fail_guard direct_exit=' + str(run.returncode))
            guard_exits.append(run.returncode)
            executed.append(step['name'])
        else:
            raise ValueError('unmodelled retry step')
        if 'id' in step:
            outcomes[step['id']] = outcome
        conclusion = 'success' if outcome == 'failure' and step.get('continue-on-error') == 'true' else outcome
        conclusions.append(conclusion)
    return int(any(c in ('failure', 'cancelled') for c in conclusions)), attempts, executed, guard_exits


class WiringTest(unittest.TestCase):
    def test_retry_condition_instrument_and_unknown_expression_control(self):
        outcomes = {'evidence_dl': 'failure', 'evidence_retry': 'failure'}
        self.assertFalse(condition("steps.evidence_dl.outcome == 'failure'", outcomes, ['failure']))
        self.assertTrue(condition("always() && steps.evidence_dl.outcome == 'failure'", outcomes, ['failure']))
        with self.assertRaisesRegex(ValueError, '^unmodelled condition:'):
            condition('unexpected()', {}, [])

    def test_each_evidence_download_retries_once_and_fails_closed(self):
        found = []
        for path in sorted(WORKFLOW_DIR.glob('*.yml')):
            workflow = yaml.load(path.read_text(), Loader=yaml.BaseLoader)
            for job_id, job in workflow.get('jobs', {}).items():
                for i, first in enumerate(job.get('steps', [])):
                    if first.get('name') != 'Download all evidence artifacts':
                        continue
                    found.append((path.name, job_id))
                    for supplied, expected_exit, expected_count, guard_runs in (
                        (['success'], 0, 1, False),
                        (['failure', 'success'], 0, 2, False),
                        (['failure', 'failure'], 1, 2, True)):
                        with self.subTest(workflow=path.name, job=job_id, supplied=supplied):
                            code, attempts, executed, guard_exits = download_suffix(job['steps'], i, supplied)
                            print(f'{path.name}::{job_id} outcomes={supplied} exit={code} downloads={attempts}')
                            self.assertEqual((code, attempts), (expected_exit, expected_count))
                            self.assertEqual('Fail if both evidence downloads failed' in executed, guard_runs)
                            self.assertEqual(guard_exits, [1] if guard_runs else [])
                    self.assertEqual(first.get('uses'), 'actions/download-artifact@v7')
                    retry = job['steps'][i + 1]
                    self.assertEqual(retry.get('uses'), first['uses'])
                    self.assertEqual(retry.get('with'), first.get('with'))
                    self.assertNotEqual(retry.get('continue-on-error'), 'true')
        # A zero-match search must fail, not falsely certify coverage.
        self.assertEqual(found, [('pr.yml', 'design-system-audit')])

    def test_hermetic_failure_reaches_actual_required_aggregate(self):
        workflow = yaml.load((WORKFLOW_DIR / 'pr.yml').read_text(), Loader=yaml.BaseLoader)
        upstream = {name: {'result': 'success'} for name in workflow['jobs']}
        upstream['hermetic-build'] = {'result': 'failure'}
        # GitHub exposes only declared needs in toJSON(needs). Do not inject
        # hermetic-build here when the actual workflow does not declare it.
        delivered = {name: upstream[name] for name in workflow['jobs']['ci-required']['needs']}
        case = fixtures.QuarantineTest('test_unlisted_job_failure_blocks_alongside_quarantine')
        case.setUp()
        self.addCleanup(case.doCleanups)
        case.needs = delivered
        code = case.invoke()
        print(f'actual_workflow_hermetic_failure direct_exit={code}')
        self.assertEqual(code, 1, 'failed hermetic gate was invisible to the required aggregate: ' + case.output)
        self.assertIn('hermetic-build', case.summary)
        self.assertNotIn('green except quarantined', case.summary)


class RaceHalvesCase(unittest.TestCase):
    """The gateway and the agent race tests run on two machines each (#1125).

    The checked-in step bodies are executed. Fake are only the go command, the
    package list and the sharded runner; the runner's own --part behaviour is
    proven in scripts/gateway-test-shards_test.py.
    """

    JOB = 'test-race-shards'
    MODE = 'race'
    # What a fake command does. `first` is set in the first run, not in the repeat.
    ROOT_FAILS_ONCE = 'if [ $first ]; then printf "FAIL\\t$PACKAGE\\t1s\\n"; exit 1; fi'
    ROOT_INCOMPLETE = 'echo "FATAL: completeness check failed"; exit 1'
    SUB_FAILS_ONCE = 'if [ $first ]; then printf "FAIL\\t$SUB\\t1s\\n"; exit 1; fi'
    SUB_FAILS_TWICE = 'printf "FAIL\\t$SUB\\t1s\\n"; exit 1'
    RACE = 'echo "WARNING: DATA RACE"'

    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix='race-halves-')
        self.addCleanup(temp.cleanup)
        self.dir = Path(temp.name)
        workflow = yaml.load((WORKFLOW_DIR / 'pr.yml').read_text(), Loader=yaml.BaseLoader)
        self.jobs = workflow['jobs']
        self.steps = {s.get('name'): s for s in self.jobs[self.JOB]['steps']}
        (self.dir / 'scripts').mkdir()
        (self.dir / 'bin').mkdir()
        for name in ('ci-flake-classify.sh', 'ci-memory-watch.py', 'ci-memory-watch.sh'):
            if (ROOT / 'scripts' / name).exists():
                shutil.copyfile(ROOT / 'scripts' / name, self.dir / 'scripts' / name)
        (self.dir / 'scripts/go-test-shards.py').write_text(
            'import sys\n'
            f'if sys.argv[1:] != {[self.MODE, self.NAME]!r}: sys.exit(2)\n'
            f'print("\\n".join({[self.PACKAGE, *self.SUBPACKAGES]!r}))\n')
        self.runner = self.dir / f'scripts/run-{self.NAME}-sharded.sh'
        self.runner.write_text(
            'echo "$*" >> "$CALLS/runner"\n'
            'while [ $# -gt 0 ]; do case "$1" in --part) part=$2;; esac\n'
            'shift; done\n'
            'echo "this run is part $part: fake"\n'
            'first=; if [ "$(wc -l < "$CALLS/runner")" = 1 ]; then first=1; fi\n'
            'eval "${RUNNER_DOES:-}"\n'
            'if [ "$HANG" = always ]; then echo "FATAL: fake"; fi\n'
            'if [ "$HANG" = always ] || { [ "$HANG" = 1 ] && [ $first ]; }; then\n'
            f'  printf "FAIL\\t{self.PACKAGE}\\t1s\\n"; exit 1\n'
            'fi\n')
        go = self.dir / 'bin/go'
        go.write_text('#!/bin/bash\necho "$*" >> "$CALLS/go"\n'
                      'first=; case "$*" in *omnipus/pkg/*omnipus/pkg/*) first=1;; esac\n'  # a repeat is one package
                      'eval "${GO_DOES:-}"\n')
        go.chmod(0o755)

    def step(self, prefix):
        found = [s for name, s in self.steps.items() if name and name.startswith(prefix)]
        self.assertEqual(len(found), 1, prefix)
        return found[0]

    def selected(self, step, shard):
        text = step.get('if', '').removeprefix('${{').removesuffix('}}').strip()
        if not text:
            return True
        match = re.fullmatch(r"(!?)startsWith\(matrix\.shard, '([a-z-]+)'\)", text)
        if not match:
            raise ValueError('unmodelled condition: ' + text)
        return shard.startswith(match[2]) != bool(match[1])

    def bash(self, body, env):
        body = re.sub(r'/tmp/(rr\w*\.log)', lambda match: str(self.dir / match[1]), body)
        return bounded.run(['bash', '-e', '-o', 'pipefail', '-c', body], 120, 'the step', cwd=self.dir,
                           env=dict(os.environ, **env))

    def run_half(self, shard, hang='0', runner_does='', go_does=''):
        calls = Path(tempfile.mkdtemp(prefix='calls-', dir=self.dir))
        output = calls / 'output'
        output.touch()
        step = self.step(self.STEP)
        env = {k: v.replace('${{ matrix.shard }}', shard) for k, v in step['env'].items()}
        env.update(PATH=f"{self.dir / 'bin'}:{os.environ['PATH']}", CALLS=str(calls), HANG=hang,
                   GITHUB_OUTPUT=str(output), RUNNER_DOES=runner_does, GO_DOES=go_does,
                   PACKAGE=self.PACKAGE, SUB=self.SUBPACKAGES[-1])
        result = self.bash(step['run'], env)
        lines = {name: (calls / name).read_text().splitlines() if (calls / name).exists() else []
                 for name in ('runner', 'go')}
        outputs = dict(line.split('=', 1) for line in output.read_text().splitlines())
        return result, lines, outputs

    def leg_check(self, shard, part='', general='skipped'):
        step = self.step('Require that this shard ran its tests')
        self.assertEqual(step['env'], {'SHARD': '${{ matrix.shard }}',
                                       'PART': '${{ steps.gateway-race.outputs.part || steps.general-race.outputs.part }}',
                                       'GENERAL_RESULT': '${{ steps.general-race.outcome }}'})
        return self.bash(step['run'], {'SHARD': shard, 'PART': part, 'GENERAL_RESULT': general}).returncode

    def gate(self, shards, result='success', code='true', go='true'):
        [step] = self.jobs['test-race']['steps']
        self.assertEqual(step['env'].get('RACE_SHARDS'), '${{ needs.go-test-plan.outputs.race_shards }}')
        return self.bash(step['run'], {'CHANGES_RESULT': 'success', 'CODE_CHANGED': code, 'GO_CHANGED': go,
                                       'SHARDS_RESULT': result, 'RACE_SHARDS': shards}).returncode

    def planned(self):
        [plan] = [s for s in self.jobs['go-test-plan']['steps'] if s.get('id') == 'plan']
        output = self.dir / 'plan-output'
        output.write_text('')
        result = bounded.run(['bash', '-e', '-c', plan['run']], 120, 'the plan step', cwd=ROOT,
                             env=dict(os.environ, GITHUB_OUTPUT=str(output)))
        sys.stderr.write(result.stdout + result.stderr)
        result.check_returncode()
        return dict(line.split('=', 1) for line in output.read_text().splitlines())


class GatewayRaceHalvesTest(RaceHalvesCase):
    """The step of gateway-1 and gateway-2. AgentRaceHalvesTest runs the same tests on the agent step."""

    NAME = 'gateway'
    STEP = 'Run go test -race ./pkg/gateway/...'
    PACKAGE = 'github.com/elicify-ai/omnipus/pkg/gateway'
    SUBPACKAGES = [PACKAGE + '/ctxkey', PACKAGE + '/inboundschemas', PACKAGE + '/middleware', PACKAGE + '/pathredact']
    FIRST_RUN = '--shards 4 --part {part} --timeout 3600s --tags goolm,stdjson,s1seams --race --serial'
    REPEAT = '--shards 2 --part {part} --timeout 3600s --tags goolm,stdjson,s1seams --race'

    def test_halves_run_their_own_part_and_subpackages_once(self):
        subpackage_runs = []
        for shard, part in ((f'{self.NAME}-1', '1/2'), (f'{self.NAME}-2', '2/2')):
            result, calls, outputs = self.run_half(shard)
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertEqual(calls['runner'],
                             [self.FIRST_RUN.format(part=part)])
            self.assertEqual(outputs, {'part': part})
            self.assertEqual(self.leg_check(shard, part), 0)
            subpackage_runs += calls['go']
        self.assertEqual(len(subpackage_runs), 1)
        self.assertEqual([a for a in subpackage_runs[0].split() if a.startswith(self.PACKAGE)], self.SUBPACKAGES)

    def test_memory_lines_reach_the_log_while_the_tests_still_run(self):
        # The runner only ends once it is released, and it is released only
        # after the memory line was read from the step's own output.
        release = self.dir / 'release'
        os.mkfifo(release)
        self.runner.write_text(f'read -r _ < {release}\n' + self.runner.read_text())
        step = self.step(self.STEP)
        env = dict(os.environ, SHARD=f'{self.NAME}-2', CALLS=str(self.dir), HANG='0',
                   GITHUB_OUTPUT=str(self.dir / 'output'), PATH=f"{self.dir / 'bin'}:{os.environ['PATH']}")
        process = subprocess.Popen(['bash', '-e', '-o', 'pipefail', '-c', step['run']], cwd=self.dir, env=env,
                                   text=True, stdout=subprocess.PIPE, start_new_session=True)
        self.addCleanup(process.stdout.close)
        self.addCleanup(bounded.kill_session, process)
        ready, _, _ = select.select([process.stdout], [], [], 30)
        self.assertTrue(ready, 'nothing in the job log while the tests run')
        with bounded.ended_after(60, 'the step', lambda: bounded.kill_session(process)):
            first = process.stdout.readline()
            self.assertIn('memory watch: machine has', first)
            self.assertIsNone(process.poll())
            # Read and write: opening it does not wait for the runner.
            with open(os.open(release, os.O_RDWR), 'w') as gate:
                gate.write('go\n')
                gate.flush()
                rest = process.stdout.read()
        self.assertEqual(process.wait(timeout=30), 0)
        self.assertIn('this run is part 2/2', rest)
        self.assertIn('memory watch: end after', rest)

    def test_repeat_after_a_hang_runs_only_that_half(self):
        for shard, part in ((f'{self.NAME}-1', '1/2'), (f'{self.NAME}-2', '2/2')):
            result, calls, _ = self.run_half(shard, hang='1')
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertIn('FLAKE (passed isolated)', result.stdout)
            self.assertEqual(calls['runner'][1:],
                             [self.REPEAT.format(part=part)])
            self.assertFalse([c for c in calls['go'] if c.endswith(self.PACKAGE)], 'whole package repeated')

    @staticmethod
    def without_memory_lines(output):
        return ''.join(line for line in output.splitlines(True)
                       if not line.startswith(('memory watch:', '::warning::Low memory:')))

    def test_second_failure_stays_red_and_shows_why(self):
        result, calls, _ = self.run_half(f'{self.NAME}-2', hang='always')
        self.assertEqual(result.returncode, 1)
        self.assertEqual(len(calls['runner']), 2)
        # A memory line may be printed between any two lines of the step.
        output = self.without_memory_lines(result.stdout)
        self.assertIn(f'REAL FAILURE (failed twice): {self.PACKAGE}\nFATAL: fake', output)

    def test_low_memory_warning_does_not_hide_why(self):
        # The watch's own warning, put exactly between the two lines that the
        # test above expects next to each other.
        meminfo = self.dir / 'meminfo'
        meminfo.write_text('MemTotal: 16000000 kB\nMemAvailable: 1000000 kB\nSwapTotal: 0 kB\nSwapFree: 0 kB\n')
        watch = subprocess.Popen([sys.executable, str(ROOT / 'scripts/ci-memory-watch.py'), '--meminfo', str(meminfo),
                                  '--sample-seconds', '0.02'], stdout=subprocess.PIPE, text=True)
        self.addCleanup(watch.stdout.close)
        self.addCleanup(watch.kill)
        with bounded.ended_after(60, 'the memory watch', watch.kill):
            lines = [watch.stdout.readline() for _ in range(2)]
        self.assertTrue(lines[1].startswith('::warning::'), lines)
        (self.dir / 'warning').write_text(lines[1])
        grep = self.dir / 'bin/grep'
        grep.write_text('#!/bin/bash\n'
                        f'case "$*" in *"MISSING RESULT"*) cat {self.dir}/warning; touch {self.dir}/warned;; esac\n'
                        f'exec {shutil.which("grep")} "$@"\n')
        grep.chmod(0o755)
        self.test_second_failure_stays_red_and_shows_why()
        self.assertTrue((self.dir / 'warned').exists(), 'the warning was not in the output')

    def test_only_memory_lines_are_left_out(self):
        other = '::warning::the memory watch stopped early\n::warning::Low disk\nFATAL: fake\n'
        self.assertEqual(self.without_memory_lines('memory watch: end after\n' + other), other)

    def assert_half(self, root, sub, code, root_runs, sub_runs):
        """Run the half with both the root program and the sub packages."""
        result, calls, _ = self.run_half(f'{self.NAME}-1', runner_does=root, go_does=sub)
        self.assertEqual((result.returncode, len(calls['runner']), len(calls['go'])), (code, root_runs, sub_runs),
                         result.stdout + result.stderr)
        return result.stdout

    def test_incomplete_root_run_is_not_cleared_by_a_sub_package_repeat(self):
        output = self.assert_half(self.ROOT_INCOMPLETE, self.SUB_FAILS_ONCE, 1, 1, 1)
        self.assertIn(f'REAL FAILURE (failed without a package FAIL line, never excused): {self.PACKAGE}\n', output)
        # As before: the same failure alone is red and is not repeated.
        self.assert_half(self.ROOT_INCOMPLETE, ':', 1, 1, 1)

    def test_sub_package_failure_without_fail_line_is_not_cleared_by_the_root_repeat(self):
        output = self.assert_half(self.ROOT_FAILS_ONCE, 'echo "go: cannot start"; exit 1', 1, 1, 1)
        self.assertIn('REAL FAILURE (failed without a package FAIL line, never excused): the sub packages\n', output)

    def test_each_part_is_cleared_only_by_its_own_repeat(self):
        self.assert_half(self.ROOT_FAILS_ONCE, self.SUB_FAILS_ONCE, 0, 2, 2)
        self.assert_half(self.ROOT_FAILS_ONCE + '; ' + self.ROOT_INCOMPLETE, self.SUB_FAILS_ONCE, 1, 2, 2)
        self.assert_half(self.ROOT_FAILS_ONCE, self.SUB_FAILS_TWICE, 1, 2, 2)

    def test_sub_package_failure_alone_is_red(self):
        self.assert_half(':', self.SUB_FAILS_TWICE, 1, 1, 2)
        self.assert_half(':', 'echo "go: cannot start"; exit 1', 1, 1, 1)

    def test_data_race_with_exit_zero_is_red_without_a_repeat(self):
        self.assert_half(self.RACE, ':', 1, 1, 1)
        self.assert_half(':', self.RACE, 1, 1, 1)
        # Together with a failure that a repeat would clear.
        self.assert_half(self.RACE + '; ' + self.ROOT_FAILS_ONCE, ':', 1, 1, 1)

    def test_data_race_in_a_repeat_with_exit_zero_is_red(self):
        self.assert_half(self.ROOT_FAILS_ONCE + '; ' + self.RACE, ':', 1, 2, 1)
        self.assert_half(':', self.SUB_FAILS_ONCE + '; ' + self.RACE, 1, 1, 2)

    def test_memory_watch_that_ignores_the_stop_signal_does_not_hold_the_step(self):
        ready = self.dir / 'watch-ready'
        (self.dir / 'scripts/ci-memory-watch.py').write_text(
            'import pathlib, signal, time\n'
            'signal.signal(signal.SIGTERM, signal.SIG_IGN)\n'
            f'pathlib.Path({str(ready)!r}).touch()\n'
            'time.sleep(60)\n')
        self.runner.write_text(f'until [ -e {ready} ]; do sleep 0.1; done\n' + self.runner.read_text())
        env = dict(os.environ, SHARD=f'{self.NAME}-2', CALLS=str(self.dir), HANG='0',
                   GITHUB_OUTPUT=str(self.dir / 'output'), PATH=f"{self.dir / 'bin'}:{os.environ['PATH']}")
        body = self.step(self.STEP)['run']
        process = subprocess.Popen(['bash', '-e', '-o', 'pipefail', '-c', body], cwd=self.dir, env=env,
                                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, start_new_session=True)
        self.addCleanup(bounded.kill_session, process)
        try:
            self.assertEqual(process.wait(timeout=40), 0)
        except subprocess.TimeoutExpired:
            self.fail('the step waits for a memory watch that does not stop')

    # Like uutils coreutils 0.10.0 on the CI machines: with the limit 0, the
    # stop signal does not reach the program (uutils issue 10234).
    TIMEOUT_THAT_KEEPS_THE_SIGNAL = '''#!/usr/bin/env python3
import signal, subprocess, sys
signal.signal(signal.SIGTERM, lambda *_: None)
command = sys.argv[1:]
while command[0].startswith('-'):
    command = command[2:]
sys.exit(subprocess.run(command[1:]).returncode)
'''

    def assert_step_ends_with_the_tests(self, watch, ready, shortest, longest):
        timeout = self.dir / 'bin/timeout'
        timeout.write_text(self.TIMEOUT_THAT_KEEPS_THE_SIGNAL)
        timeout.chmod(0o755)
        (self.dir / 'scripts/ci-memory-watch.py').write_text(
            'import os, pathlib, signal, sys, time\n' + watch +
            "pathlib.Path('watch-new').write_text(str(os.getpid()))\n"
            "os.rename('watch-new', 'watch-pid')\n" + ('time.sleep(100)\n' if ready == ':' else ''))
        outputs = []
        for code in (0, 3):
            with self.subTest(code=code):
                (self.dir / 'watch-pid').unlink(missing_ok=True)
                result, _, _ = self.run_half(f'{self.NAME}-2', runner_does=(
                    f'until [ -e watch-pid ]; do sleep 0.1; done; {ready}; touch tests-done; exit {code}'))
                seconds = time.time() - (self.dir / 'tests-done').stat().st_mtime
                self.assertEqual(result.returncode, code, result.stdout + result.stderr)
                self.assertGreater(seconds, shortest)
                self.assertLess(seconds, longest)
                outputs.append(result.stdout)
        return outputs

    def test_step_ends_at_once_with_the_tests_result(self):
        watch = "signal.signal(signal.SIGTERM, lambda *_: sys.exit(print('watch: stopped', flush=True)))\n"
        for output in self.assert_step_ends_with_the_tests(watch, ':', 0, 10):
            self.assertIn('watch: stopped\n', output)
            self.assertNotIn('stopped early', output)

    def test_step_kills_a_watch_that_ignores_the_stop_signal_after_ten_seconds(self):
        watch = 'signal.signal(signal.SIGTERM, signal.SIG_IGN)\n'
        for output in self.assert_step_ends_with_the_tests(watch, ':', 9, 30):
            self.assertNotIn('stopped early', output)

    def test_step_warns_when_the_watch_has_already_ended(self):
        ended = 'while kill -0 "$(cat watch-pid)" 2>/dev/null; do sleep 0.1; done'
        for output in self.assert_step_ends_with_the_tests('', ended, 0, 10):
            self.assertIn('::warning::the memory watch stopped early\n', output)


class AgentRaceHalvesTest(GatewayRaceHalvesTest):
    """The step of agent-1 and agent-2."""

    NAME = 'agent'
    STEP = 'Run go test -race (concurrency'
    PACKAGE = 'github.com/elicify-ai/omnipus/pkg/agent'
    SUBPACKAGES = [PACKAGE + '/envcontext', PACKAGE + '/runner', PACKAGE + '/runner/runnertest', PACKAGE + '/testutil']
    # The repeat keeps the two programs of the half, one after the other: as
    # one program the half could not pass within the unchanged 2700s.
    FIRST_RUN = '--race --shards 4 --part {part} --timeout 2700s --tags goolm,stdjson,s1seams'
    REPEAT = FIRST_RUN + ' --serial'

    def test_general_shard_runs_its_packages_without_a_part(self):
        (self.dir / 'scripts/go-test-shards.py').write_text(
            'import sys\nif sys.argv[1:] != ["race", "group-1"]: sys.exit(2)\n'
            'print("github.com/elicify-ai/omnipus/pkg/one")\nprint("github.com/elicify-ai/omnipus/pkg/two")\n')
        fails_once = 'if [ $first ]; then printf "FAIL\\tgithub.com/elicify-ai/omnipus/pkg/two\\t1s\\n"; exit 1; fi'
        for go_does, code, runs in ((':', 0, 1), (fails_once, 0, 2), ('echo "go: cannot start"; exit 1', 1, 1)):
            with self.subTest(go_does=go_does):
                result, calls, outputs = self.run_half('group-1', go_does=go_does)
                self.assertEqual((result.returncode, len(calls['go']), calls['runner'], outputs), (code, runs, [], {}),
                                 result.stdout + result.stderr)
                self.assertTrue(calls['go'][0].endswith('omnipus/pkg/one github.com/elicify-ai/omnipus/pkg/two'))


class AgentUnitStepTest(RaceHalvesCase):
    """The ordinary agent job: the sharded root and the small subpackages."""

    JOB = 'test-shards'
    MODE = 'test'
    NAME = 'agent'
    STEP = 'Run go test (selected non-gateway packages)'
    PACKAGE = AgentRaceHalvesTest.PACKAGE
    SUBPACKAGES = AgentRaceHalvesTest.SUBPACKAGES

    EXCLUSION = '--exclude-agent-chrome scripts/chrome-tests-outside-browser.txt'
    FIRST_RUN = f'--shards 4 --timeout 10m --tags goolm,stdjson,s1seams {EXCLUSION}'
    REPEAT = f'--shards 1 --timeout 20m --tags goolm,stdjson,s1seams {EXCLUSION}'

    def assert_step(self, root, sub, code, go_runs, *, root_repeat=False):
        result, calls, _ = self.run_half('agent', runner_does=root, go_does=sub)
        self.assertEqual(calls['runner'], [self.FIRST_RUN, self.REPEAT] if root_repeat else [self.FIRST_RUN])
        self.assertEqual((result.returncode, len(calls['go'])), (code, go_runs), result.stdout + result.stderr)
        self.assertFalse(any(self.PACKAGE in call.split() for call in calls['go']), 'whole agent package ran')
        return result.stdout

    def test_a_part_without_a_fail_line_is_not_cleared_by_the_other_parts_repeat(self):
        output = self.assert_step(self.ROOT_INCOMPLETE, self.SUB_FAILS_ONCE, 1, 1)
        self.assertIn(f'REAL FAILURE (failed without a package FAIL line, never excused): {self.PACKAGE}\n', output)
        output = self.assert_step(self.ROOT_FAILS_ONCE, 'if [ $first ]; then echo "go: cannot start"; exit 1; fi', 1, 1)
        self.assertIn('REAL FAILURE (failed without a package FAIL line, never excused): the sub packages\n', output)

    def test_other_results_are_as_before(self):
        self.assert_step(':', ':', 0, 1)
        self.assert_step(self.ROOT_INCOMPLETE, ':', 1, 1)
        self.assert_step(':', self.SUB_FAILS_ONCE, 0, 2)

    def test_isolated_repeat_uses_the_same_exclusion(self):
        self.assert_step(self.ROOT_FAILS_ONCE, ':', 0, 1, root_repeat=True)
        self.assert_step(self.ROOT_FAILS_ONCE, self.SUB_FAILS_ONCE, 0, 2, root_repeat=True)

    def test_exclusion_error_cannot_be_cleared_by_an_isolated_repeat(self):
        failure = 'echo "CHROME EXCLUSION ERROR: EXCLUDED TEST RAN: TestUnexpectedChrome"; '
        output = self.assert_step('if [ $first ]; then ' + failure + 'fi; ' + self.ROOT_FAILS_ONCE, ':', 1, 1)
        self.assertIn('EXCLUDED TEST RAN: TestUnexpectedChrome', output)


class ChromeTestsOutsideBrowserTest(unittest.TestCase):
    """What skips on arm64 without a Chrome passes by name on amd64."""

    SCRIPT = 'scripts/chrome-tests-outside-browser.py'

    def uses(self, workflow):
        jobs = yaml.safe_load((WORKFLOW_DIR / workflow).read_text(encoding='utf-8'))['jobs']
        return jobs, [(name, step) for name, job in jobs.items() for step in job.get('steps', ())
                      if self.SCRIPT in step.get('run', '')]

    def test_one_required_amd64_job_with_a_declared_chrome_must_pass_them(self):
        jobs, uses = self.uses('pr.yml')
        self.assertEqual([name for name, _ in uses], ['browser-e2e-outside'])
        job, step = jobs['browser-e2e-outside'], uses[0][1]
        self.assertEqual(step['run'].strip(), f'python3 {self.SCRIPT} must-pass')
        self.assertEqual(step['env'], {'OMNIPUS_BROWSER_TEST_CHROME': '${{ steps.chrome.outputs.chrome-path }}'})
        self.assertTrue(any(s.get('id') == 'chrome' and s['uses'].startswith('browser-actions/setup-chrome@')
                            for s in job['steps']))
        self.assertEqual(job['runs-on'], 'ubuntu-latest')
        self.assertIn('browser-e2e-outside', jobs['ci-required']['needs'])
        self.assertNotIn('continue-on-error', job)
        self.assertNotIn('if', step)
        self.assertNotIn('continue-on-error', step)

    def test_the_chrome_job_is_eligible_whenever_the_agent_shards_are(self):
        jobs, _ = self.uses('pr.yml')
        shard, chrome = jobs['test-shards'], jobs['browser-e2e-outside']
        self.assertEqual(shard['needs'], ['changes', 'setup', 'go-test-plan'])
        # CHANGE 2 C (sprint-20270102/small-run/SPEC.md): a small run leaves out
        # ALL Go test suites, so the Go test shards run only when full is true.
        self.assertEqual(shard['if'], "success() && needs.changes.outputs.code == 'true' && "
                                      "needs.changes.outputs.go == 'true' && needs.changes.outputs.full == 'true'")
        self.assertEqual(chrome['needs'], ['changes', 'fast-tier'])
        # CHANGE B (same spec): the browser jobs switch on the browser output,
        # not on full; the added term may only ever tighten this gate.
        self.assertEqual(' '.join(chrome['if'].split()),
                         "!cancelled() && needs.changes.outputs.code == 'true' && needs.changes.outputs.browser == 'true' && "
                         "needs.changes.result == 'success' && "
                         "(needs.changes.outputs.go == 'true' || needs.fast-tier.result == 'success')")

    def test_failed_cancelled_or_missing_chrome_job_blocks_both_summaries(self):
        jobs, _ = self.uses('pr.yml')
        tests = jobs['test']
        self.assertIn('browser-e2e-outside', tests['needs'])
        self.assertEqual(tests['if'], 'always()')
        self.assertEqual(jobs['ci-required']['if'], 'always()')
        self.assertIn('test', jobs['ci-required']['needs'])
        [step] = tests['steps']
        self.assertEqual(step['env']['CHROME_RESULT'], '${{ needs.browser-e2e-outside.result }}')
        case = fixtures.QuarantineTest('test_unlisted_job_failure_blocks_alongside_quarantine')
        case.setUp()
        self.addCleanup(case.doCleanups)
        for go_changed, shards_result, chrome_result, expected in (
                ('true', 'success', 'success', 0), ('true', 'success', 'failure', 1),
                ('true', 'success', 'cancelled', 1), ('true', 'success', 'skipped', 1),
                ('true', 'success', '', 1), ('false', 'skipped', 'skipped', 0)):
            with self.subTest(go=go_changed, chrome=chrome_result):
                verdict = bounded.run(['bash', '-e', '-o', 'pipefail', '-c', step['run']], 120, 'Tests summary',
                                      cwd=ROOT, env=dict(os.environ, CHANGES_RESULT='success', CODE_CHANGED='true',
                                                         GO_CHANGED=go_changed, SHARDS_RESULT=shards_result,
                                                         CHROME_RESULT=chrome_result))
                self.assertEqual(verdict.returncode, expected, verdict.stdout + verdict.stderr)
                if expected:
                    self.assertIn(f'Real-Chrome tests outside the browser package: {chrome_result} (expected success)',
                                  verdict.stderr)
                case.needs = {name: {'result': 'success'} for name in jobs['ci-required']['needs']}
                case.needs['test']['result'] = 'failure' if verdict.returncode else 'success'
                case.needs['browser-e2e-outside']['result'] = chrome_result or 'skipped'
                self.assertEqual(case.invoke(), expected, case.output)

    def test_only_the_arm64_leg_names_its_skips(self):
        jobs, uses = self.uses('cross-platform.yml')
        self.assertEqual([name for name, _ in uses], ['matrix'])
        step = uses[0][1]
        self.assertEqual(step['run'].strip(), f'python3 {self.SCRIPT} may-skip')
        self.assertEqual(step['if'], "${{ !cancelled() && matrix.arch == 'arm64' }}")
        self.assertNotIn('continue-on-error', step)
        self.assertIn({'os': 'ubuntu-24.04-arm', 'arch': 'arm64'}, jobs['matrix']['strategy']['matrix']['include'])


class RaceJobTest(RaceHalvesCase):
    """What holds for the whole race job: its plan, its step conditions and its gate."""

    NAME = 'gateway'
    PACKAGE = GatewayRaceHalvesTest.PACKAGE
    SUBPACKAGES = GatewayRaceHalvesTest.SUBPACKAGES

    def test_plan_feeds_two_halves_to_the_race_job_only(self):
        plan = self.planned()
        self.assertEqual(json.loads(plan['shards']), ['gateway', 'agent', 'group-1', 'group-2'])
        self.assertEqual(json.loads(plan['race_shards']),
                         ['gateway-1', 'gateway-2', 'agent-1', 'agent-2', 'group-1', 'group-2'])
        for job, output in (('test-race-shards', 'race_shards'), ('test-shards', 'shards')):
            self.assertEqual(self.jobs[job]['strategy']['matrix']['shard'],
                             '${{ fromJSON(needs.go-test-plan.outputs.%s) }}' % output)
            self.assertEqual(self.jobs['go-test-plan']['outputs'][output], '${{ steps.plan.outputs.%s }}' % output)
        self.assertEqual(self.jobs['test-race-shards']['name'], 'Go Race Tests (${{ matrix.shard }})')

    def test_every_race_shard_selects_its_steps(self):
        for shard in json.loads(self.planned()['race_shards']):
            with self.subTest(shard=shard):
                gateway = shard.startswith('gateway')
                self.assertEqual(self.selected(self.step('Prepare native history fixture tools'), shard), gateway)
                self.assertEqual(self.selected(self.step('Run go test -race ./pkg/gateway/...'), shard), gateway)
                self.assertEqual(self.selected(self.step('Run go test -race (concurrency'), shard), not gateway)
                self.assertNotIn('if', self.step('Require that this shard ran its tests'))

    def test_shard_that_ran_nothing_or_the_wrong_part_is_red(self):
        for shard, part, general, green in (
                ('gateway-1', '1/2', 'skipped', True), ('gateway-2', '2/2', 'skipped', True),
                ('gateway-2', '1/2', 'skipped', False), ('gateway-1', '', 'skipped', False),
                ('gateway-1', '1/1', 'skipped', False), ('gateway-', '', 'skipped', False),
                ('gateway-1', '', 'success', False),
                ('agent-1', '1/2', 'success', True), ('agent-2', '2/2', 'success', True),
                ('agent-2', '1/2', 'success', False), ('agent-1', '', 'success', False),
                ('agent', '', 'success', False), ('agent-', '', 'success', False),
                ('agent', '', 'skipped', False),
                ('group-1', '', 'success', True), ('group-1', '', 'skipped', False)):
            with self.subTest(shard=shard, part=part, general=general):
                self.assertEqual(self.leg_check(shard, part, general) == 0, green)

    def test_race_gate_needs_all_four_halves(self):
        self.assertIn('go-test-plan', self.jobs['test-race']['needs'])
        self.assertIn('test-race-shards', self.jobs['test-race']['needs'])
        both = self.planned()['race_shards']
        self.assertEqual(self.gate(both), 0)
        halves = [s for s in json.loads(both) if not s.startswith('group')]
        without = [json.dumps([s for s in halves if s != missing]) for missing in halves]
        self.assertEqual(len(without), 4)
        for shards in ('', '[]', 'not json', *without, json.dumps(['gateway', 'agent-1', 'agent-2']),
                       json.dumps(['gateway-1', 'gateway-2', 'agent']), json.dumps([*halves, 'agent-1']),
                       json.dumps(['gateway-1', 'gateway-2', 'agent-1', 'agent-1']),
                       # Plans with the single agent job there was before.
                       '["gateway-1","agent"]', '["gateway-2","agent"]', '["gateway","agent"]',
                       '["gateway-1","gateway-1","agent"]'):
            with self.subTest(shards=shards):
                self.assertNotEqual(self.gate(shards), 0)
        for result in ('failure', 'cancelled', 'skipped', ''):
            with self.subTest(result=result):
                self.assertNotEqual(self.gate(both, result), 0)
        # No Go change: the plan and the shards are skipped on purpose.
        self.assertEqual(self.gate('', 'skipped', go='false'), 0)



class BrowserPartsTest(unittest.TestCase):
    """The real-Chrome job runs on three machines; its gate judges the three logs together."""

    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix='browser-parts-')
        self.addCleanup(temp.cleanup)
        self.dir = Path(temp.name)
        self.jobs = yaml.load((WORKFLOW_DIR / 'pr.yml').read_text(), Loader=yaml.BaseLoader)['jobs']
        self.gate = {s['name']: s for s in self.jobs['browser-e2e']['steps']}

    def run_step(self, body, env=None):
        body = body.replace('/tmp/browser-e2e/', f'{self.dir}/')
        return bounded.run(['bash', '-e', '-o', 'pipefail', '-c', body], 120, 'the step', cwd=self.dir,
                           env=dict(os.environ, **(env or {})))

    def logs(self):
        upload = 'TestWU23_BrowserUploadProtectsInternalFiles'
        shares = {1: 1300, 2: 1000, 3: 700}
        logs = {}
        for k, share in shares.items():
            lines = [f'--- PASS: TestPart{k}No{i} (0.01s)' for i in range(share)]
            if k == 2:
                lines[-1:] = [f'--- PASS: {upload} (0.70s)', f'    --- PASS: {upload}/workspace_positive (0.10s)']
            lines.append(f'completeness: OK \u2014 {share}/{share} runnable listed tests of part {k}/3 (of 3000 in all parts) '
                         f'have top-level results ({share} distinct result names)')
            logs[k] = '\n'.join(lines) + '\n'
        return logs

    def judge(self, logs):
        for path in self.dir.glob('part-*.log'):
            path.unlink()
        for k, text in logs.items():
            (self.dir / f'part-{k}.log').write_text(text)
        return self.run_step(self.gate['Check what the parts ran together']['run'])

    def test_each_machine_runs_one_part_and_the_single_gates_run_once(self):
        job = self.jobs['browser-e2e-parts']
        self.assertEqual(job['strategy'], {'fail-fast': 'false', 'matrix': {'part': ['1', '2', '3']}})
        self.assertEqual(job['env']['OMNIPUS_BROWSER_E2E'], '1')
        steps = {s.get('name'): s for s in job['steps']}
        run = steps['Run this part of the pkg/tools/browser real-Chrome tests']
        self.assertNotIn('if', run)
        self.assertEqual(run['env'], {'PART': '${{ matrix.part }}'})
        (self.dir / 'scripts').mkdir()
        (self.dir / 'scripts/run-package-sharded.sh').write_text('echo "$*"; exit ${RUNNER_EXIT:-0}\n')
        for k in ('1', '2', '3'):
            body = run['run'].replace('mkdir -p /tmp/browser-e2e', 'true')
            result = self.run_step(body, {'PART': k})
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn(f'browser --shards 3 --part {k}/3 ', result.stdout)
            self.assertIn('--tags goolm,stdjson\n', result.stdout)
            self.assertEqual((self.dir / f'part-{k}.log').read_text(), result.stdout)
            self.assertNotEqual(self.run_step(body, {'PART': k, 'RUNNER_EXIT': '1'}).returncode, 0)
        for prefix in ('G-2 gate:', 'Run pkg/gateway real-Chrome tests'):
            [step] = [s for name, s in steps.items() if name and name.startswith(prefix)]
            self.assertEqual(step['if'], 'matrix.part == 3')

    def test_gate_needs_the_parts_and_is_required(self):
        job = self.jobs['browser-e2e']
        # CHANGE B (sprint-20270102/small-run/SPEC.md): the judge job of the
        # real-Chrome parts is gated by the browser output on top of always().
        self.assertEqual(job['needs'], ['changes', 'browser-e2e-parts'])
        self.assertEqual(job['if'], "always() && needs.changes.outputs.browser == 'true'")
        self.assertIn('browser-e2e', self.jobs['ci-required']['needs'])
        step = self.gate['Require every real-Chrome part to succeed']
        for changes, code, parts, green in (
                ('success', 'true', 'success', True), ('success', 'false', 'skipped', True),
                ('success', 'true', 'skipped', False), ('success', 'true', 'failure', False),
                ('success', 'true', 'cancelled', False), ('success', 'false', 'success', False),
                ('success', '', 'skipped', False), ('failure', 'true', 'success', False)):
            with self.subTest(changes=changes, code=code, parts=parts):
                result = self.run_step(step['run'], {'CHANGES_RESULT': changes, 'CODE_CHANGED': code, 'PARTS_RESULT': parts})
                self.assertEqual(result.returncode == 0, green, result.stderr)

    def test_three_complete_logs_are_green(self):
        result = self.judge(self.logs())
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn('all 3000 tests have a result', result.stdout)
        self.assertIn('all parts together: 3001', result.stdout)

    def test_table_whose_rows_all_skip_is_not_counted(self):
        rows = {'skipped': ['SKIP', 'SKIP'], 'one ran': ['SKIP', 'PASS']}
        for label, results in rows.items():
            for depth in ('row', 'group/row'):  # a row name may hold a slash
                with self.subTest(label, depth=depth):
                    logs = self.logs()
                    logs[1] += '--- PASS: TestTable (0.00s)\n' + ''.join(
                        f'    --- {r}: TestTable/{depth}{i} (0.00s)\n' for i, r in enumerate(results))
                    result = self.judge(logs)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    # The table and its one row that ran, or nothing.
                    self.assertIn(f'all parts together: {3003 if label == "one ran" else 3001}\n', result.stdout)
        logs = {k: re.sub(r'(?m)^--- PASS: (TestPart\S+) .*$', r'--- PASS: \1 (0.00s)\n    --- SKIP: \1/row (0.00s)', text)
                for k, text in self.logs().items()}
        result = self.judge(logs)
        self.assertEqual(result.returncode, 1, result.stdout)
        self.assertIn('Coverage has silently shrunk', result.stderr)

    def test_every_fault_in_any_part_is_red(self):
        upload = 'TestWU23_BrowserUploadProtectsInternalFiles'
        cases = [
            ('Chrome skip', k, lambda text: text + 'skipping browser E2E test in CI\n', 'skipIfNoBrowser skipped') for k in (1, 2, 3)]
        cases += [
            ('no Chrome', 3, lambda text: text + 'no managed Chrome for linux\n', 'skipIfNoBrowser skipped'),
            ('upload skipped', 2, lambda text: text.replace(f'--- PASS: {upload} ', f'--- SKIP: {upload} '), 'WU-23'),
            ('upload control missing', 2, lambda text: text.replace('/workspace_positive', '/other'), 'WU-23'),
            ('no completeness line', 1, lambda text: text.replace('completeness: OK', 'completeness: FAILED'), 'part 1'),
            ('part ran twice', 3, lambda text: text.replace('of part 3/3', 'of part 2/3'), 'part 3'),
            ('other package size', 2, lambda text: text.replace('(of 3000', '(of 3001'), 'part 2'),
            ('share too small', 1, lambda text: text.replace('1300/1300', '1299/1299'), 'ran 2999 tests'),
            ('too few passed', None, lambda text: re.sub(r'(?m)^--- PASS: TestPart', '--- SKIP: TestPart', text), 'Coverage has silently shrunk'),
        ]
        for label, part, change, message in cases:
            with self.subTest(label, part=part):
                logs = {k: change(text) if part in (k, None) else text for k, text in self.logs().items()}
                result = self.judge(logs)
                self.assertEqual(result.returncode, 1, result.stdout)
                self.assertIn(message, result.stderr)
        for empty, share in ((1, 1300), (2, 1000), (3, 700)):
            with self.subTest('part empty, its tests gone from every count', part=empty):
                logs = {k: text.replace('of 3000', f'of {3000 - share}') for k, text in self.logs().items()}
                logs[empty] = re.sub(r'(?m)^--- PASS: TestPart.*\n', '', logs[empty]).replace(f'{share}/{share}', '0/0')
                result = self.judge(logs)
                self.assertEqual(result.returncode, 1, result.stdout)
                self.assertIn(f'all {3000 - share} tests have a result', result.stdout)
                self.assertIn('Coverage has silently shrunk', result.stderr)
        for missing in (1, 2, 3):
            with self.subTest('log missing', part=missing):
                logs = self.logs()
                del logs[missing]
                self.assertNotEqual(self.judge(logs).returncode, 0)



# ---------------------------------------------------------------------------
# Small draft runs (coordination sprint-20270102/small-run/SPEC.md; CHANGE A/B
# and CHANGE 2 C/D win over the numbered items). Every expected value below is
# derived from the SPEC text, never from the built workflow.
# ---------------------------------------------------------------------------

FULL_CHECK_NAME = 'CI'
SMALL_CHECK_NAME = 'CI small run, not enough for landing'
SMALL_RUN_SUMMARY = ('Small run, not enough for landing. '
                     'Mark the pull request as ready to start the full run.')

# The four run kinds of CHANGE B's test note. The label run-e2e is no input of
# any decision any more (CHANGE A); the labelled draft kind exists to prove it.
RUN_KINDS = (
    ('draft', 'pull_request', 'true'),
    ('draft-with-run-e2e-label', 'pull_request', 'true'),
    ('ready', 'pull_request', 'false'),
    ('push', 'push', ''),
)

# SPEC 3, as amended. CHANGE B: the six browser jobs switch on `browser`, all
# other big jobs on `full`. CHANGE 2 C: a small run leaves out ALL Go test
# suites and ALL vitest suites — this supersedes SPEC 3's "only the Windows
# leg" note for chat-history-core, whose steps run Go tests, so the whole job
# is full-gated. Jobs kept on a draft: types, linters, contracts, guards,
# security checks, the CGO gate — and, per SPEC 3's keep list which CHANGE 2 C
# does not retract, design-system-locks, browser-tests-gated, e2e-shard-check.
BIG_FULL_JOBS = (
    'design-system', 'design-system-browser', 'design-system-screenshot',
    'design-system-audit', 'test-race-shards', 'history-measurement',
    'hermetic-build', 'office-preview-real', 'perf-smoke',
    'test-shards', 'vitest', 'chat-history-core')
BIG_BROWSER_JOBS = (
    'e2e-plan', 'history-e2e-fixtures', 'playwright',
    'browser-e2e-parts', 'browser-e2e', 'browser-e2e-outside')
KEEP_ON_DRAFT_JOBS = (
    'typecheck', 'lint-spa', 'lint', 'wire-types-lint', 'tool-error-status-lint',
    'verify-contracts', 'cli-verb-guard', 'browser-tests-gated', 'e2e-shard-check',
    'vuln_check', 'security', 'cgo-gate', 'design-system-locks')
COLLECTING_JOBS = ('design-system-audit-summary', 'test', 'test-race')
# Review F1: the big jobs no collecting job watches. The first two are due in
# every full run, the others when each named path answer of `changes` is 'true'.
DUE_IN_EVERY_FULL_RUN = ('hermetic-build', 'chat-history-core')
PATH_FILTERED_BIG_JOBS = {
    'vitest': ('code', 'spa'), 'history-measurement': ('code',),
    'office-preview-real': ('code', 'go'), 'perf-smoke': ('code', 'go')}
# SPEC names neither big nor keep for these four; no small-run constraint is
# derived for them, but they are listed so a new job cannot hide among them.
UNLISTED_INFRA_JOBS = ('changes', 'setup', 'fast-tier', 'go-test-plan')


def spec_full(event_name, is_draft):
    """CHANGE A: 'false' only if EVENT_NAME is pull_request AND IS_DRAFT is
    exactly 'true'. Any other or empty value gives 'true' (SPEC 2)."""
    return 'false' if event_name == 'pull_request' and is_draft == 'true' else 'true'


def spec_browser(event_name, is_draft, constant):
    """CHANGE B: a small run gives 'false'; a push always 'true'; a ready pull
    request 'true' unless the constant is exactly 'false'; in doubt 'true'
    (SPEC 2's tie-breaker, applied to every value that is not exactly one of
    the three ruled kinds)."""
    if event_name == 'pull_request' and is_draft == 'true':
        return 'false'
    if event_name == 'push':
        return 'true'
    if event_name == 'pull_request' and is_draft == 'false':
        return 'false' if constant == 'false' else 'true'
    return 'true'


TOKEN = re.compile(r"\s*(\(|\)|&&|\|\||==|!=|!|'[^']*'|[A-Za-z_][A-Za-z0-9_.-]*)")
FUNCTIONS = {'always': True, 'success': True, 'cancelled': False, 'failure': False}


def truthy(value):
    """GitHub Actions truthiness: null, false, '' and 0 are falsy."""
    return value not in (None, False, '', 0)


def tokenize(expression):
    tokens, rest = [], expression
    while rest.strip():
        match = TOKEN.match(rest)
        if not match:
            raise ValueError('unmodelled expression near: ' + rest.strip()[:40])
        tokens.append(match[1])
        rest = rest[match.end():]
    return tokens


class _Parser:
    """A documented Actions-expression subset; anything unmodelled raises
    instead of defaulting, so a silently wrong verdict is impossible."""

    def __init__(self, tokens, facts):
        self.tokens, self.pos, self.facts = tokens, 0, facts

    def take(self):
        token = self.tokens[self.pos]
        self.pos += 1
        return token

    def peek(self):
        return self.tokens[self.pos] if self.pos < len(self.tokens) else None

    def parse(self):
        value = self.or_expr()
        if self.peek() is not None:
            raise ValueError('unmodelled expression near: ' + self.peek())
        return value

    def or_expr(self):
        value = self.and_expr()
        while self.peek() == '||':
            self.take()
            other = self.and_expr()
            value = other if not truthy(value) else value
        return value

    def and_expr(self):
        value = self.eq_expr()
        while self.peek() == '&&':
            self.take()
            other = self.eq_expr()
            value = other if truthy(value) else value
        return value

    def eq_expr(self):
        value = self.unary()
        while self.peek() in ('==', '!='):
            op = self.take()
            other = self.unary()
            equal = value == other
            value = equal if op == '==' else not equal
        return value

    def unary(self):
        if self.peek() == '!':
            self.take()
            return not truthy(self.unary())
        return self.primary()

    def primary(self):
        token = self.take()
        if token == '(':
            value = self.or_expr()
            if self.take() != ')':
                raise ValueError('unmodelled expression: missing )')
            return value
        if token.startswith("'"):
            return token[1:-1]
        if token in ('true', 'false'):
            return token == 'true'
        if token == 'null':
            return None
        if self.peek() == '(':
            self.take()
            if self.take() != ')':
                raise ValueError('unmodelled function arguments: ' + token)
            if token not in FUNCTIONS:
                raise ValueError('unmodelled function: ' + token)
            return FUNCTIONS[token]
        if token in self.facts:
            return self.facts[token]
        raise ValueError('unknown fact or literal: ' + token)


def evaluate(expression, facts):
    return _Parser(tokenize(expression), facts).parse()


EXPRESSION_SPAN = re.compile(r'\$\{\{(.*?)\}\}')


def render(template, facts):
    """Render an Actions expression template the way GitHub renders it into a
    string (env values, job names): booleans become 'true'/'false', null ''."""
    parts = EXPRESSION_SPAN.split(template)
    for index in range(1, len(parts), 2):
        value = evaluate(parts[index], facts)
        parts[index] = {True: 'true', False: 'false', None: ''}.get(value, str(value))
    return ''.join(parts)


NEEDS_RESULT_SPAN = re.compile(r"\$\{\{\s*needs\.([A-Za-z0-9_-]+)\.result\s*\}\}")
NEEDS_OUTPUT_SPAN = re.compile(r"\$\{\{\s*needs\.([A-Za-z0-9_-]+)\.outputs\.([A-Za-z0-9_]+)\s*\}\}")


def interpolate_needs(text, results, outputs, facts=None):
    """Fill needs results and changes outputs into a step's env value or bash
    body. Any other expression is evaluated only against the event facts the
    caller passes in; without facts, or with a construct or name the evaluator
    does not know, it raises instead of being guessed."""
    def result(match):
        if match[1] not in results:
            raise ValueError('unmodelled needs result: ' + match[1])
        return results[match[1]]

    def output(match):
        if match[1] not in outputs or match[2] not in outputs[match[1]]:
            raise ValueError('unmodelled needs output: ' + match[1] + '.' + match[2])
        return outputs[match[1]][match[2]]

    text = NEEDS_RESULT_SPAN.sub(result, text)
    text = NEEDS_OUTPUT_SPAN.sub(output, text)
    if facts is not None:
        text = render(text, facts)
    if '${{' in text:
        raise ValueError('unmodelled expression remains near: ' + text[text.index('${{'):][:60])
    return text


class EvaluatorControlTest(unittest.TestCase):
    """The instrument: the evaluator decides both ways and rejects everything
    it cannot model (the brief's required control test for the extension)."""

    def test_both_branches_and_value_semantics(self):
        facts = {'github.event_name': 'pull_request', 'github.event.pull_request.draft': True,
                 'needs.changes.outputs.full': 'false'}
        self.assertFalse(evaluate("needs.changes.outputs.full == 'true'", facts))
        self.assertTrue(evaluate("needs.changes.outputs.full != 'true'", facts))
        self.assertEqual(evaluate("github.event_name != 'pull_request' || "
                                  "github.event.pull_request.draft != true", facts), False)
        self.assertEqual(evaluate("github.event.pull_request.draft && '-draft' || ''", facts), '-draft')
        self.assertEqual(evaluate("github.event.pull_request.draft && '-draft' || ''",
                                  {'github.event.pull_request.draft': False}), '')
        self.assertEqual(evaluate("(github.event_name != 'pull_request' || "
                                  "github.event.pull_request.draft != true) && 'CI' || 'small'",
                                  {'github.event_name': 'push', 'github.event.pull_request.draft': None}), 'CI')
        self.assertEqual(evaluate("(github.event_name != 'pull_request' || "
                                  "github.event.pull_request.draft != true) && 'CI' || 'small'",
                                  {'github.event_name': 'pull_request', 'github.event.pull_request.draft': True}),
                         'small')
        self.assertIs(evaluate('always()', facts), True)
        self.assertIs(evaluate('!cancelled()', facts), True)
        self.assertIs(truthy('false'), True)      # a non-empty string is truthy
        self.assertIs(truthy(''), False)

    def test_unmodelled_constructs_raise(self):
        for expression, facts in (
                ('unexpected()', {}),
                ("contains(github.event.pull_request.labels.*.name, 'run-e2e')", {}),  # CHANGE A: no label facts
                ('github.unknown.fact', {}),
                ("needs.changes.outputs.full == 'true'", {}),   # a fact without a value
                ("matrix.os == 'windows-latest'", {}),
                ("needs.fast-tier.result == 'success'", {})):
            with self.subTest(expression=expression):
                with self.assertRaisesRegex(ValueError, '^(unmodelled|unknown)'):
                    evaluate(expression, facts)

    def test_render_and_interpolate_raise_on_leftovers(self):
        self.assertEqual(render('pr-${{ github.ref }}', {'github.ref': 'r'}), 'pr-r')
        with self.assertRaisesRegex(ValueError, '(unmodelled|unknown)'):
            render('pr-${{ github.workflow }}', {})
        with self.assertRaisesRegex(ValueError, 'unmodelled'):
            interpolate_needs('x=${{ matrix.shard }}', {}, {})

    def test_interpolate_with_event_facts_fills_them_and_still_rejects_the_rest(self):
        facts = {'github.event_name': 'push'}
        self.assertEqual(interpolate_needs(
            "${{ github.event_name }} ${{ github.event_name != 'pull_request' }} ${{ needs.a-b.result }}",
            {'a-b': 'skipped'}, {}, facts), 'push true skipped')
        for text in ('${{ github.actor }}', '${{ needs.absent.result }}', '${{ toJSON(needs) }}',
                     '${{ needs.changes.outputs.absent }}'):
            with self.subTest(text=text):
                with self.assertRaisesRegex(ValueError, '^(unmodelled|unknown)'):
                    interpolate_needs(text, {}, {'changes': {}}, facts)


class FullRunDecisionTest(unittest.TestCase):
    """SPEC 2 as amended by CHANGE A/B: the one `full` step of job `changes`
    decides both outputs from the two event facts plus the browser constant."""

    def changes_job(self):
        doc = yaml.load((WORKFLOW_DIR / 'pr.yml').read_text(), Loader=yaml.BaseLoader)
        return doc['jobs']['changes']

    def decision_step(self):
        steps = [s for s in self.changes_job()['steps'] if s.get('id') == 'full']
        self.assertEqual(len(steps), 1,
                         'SPEC 2: exactly ONE new step with id: full (found %d)' % len(steps))
        [step] = steps
        self.assertEqual(step['if'], 'always()', 'SPEC 2: the step runs with if: always()')
        return step

    def drive(self, event_name, is_draft, constant):
        step = self.decision_step()
        temp = tempfile.TemporaryDirectory(prefix='full-decision-')
        self.addCleanup(temp.cleanup)
        github_output = Path(temp.name) / 'github_output'
        result = bounded.run(
            ['bash', '-e', '-o', 'pipefail', '-c', step['run']], 120, 'the full step',
            cwd=ROOT, env=dict(os.environ, EVENT_NAME=event_name, IS_DRAFT=is_draft,
                               BROWSER_TESTS_BEFORE_LANDING=constant,
                               GITHUB_OUTPUT=str(github_output)))
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        written = dict(line.split('=', 1) for line in github_output.read_text().splitlines())
        return written

    def test_the_step_reads_only_the_two_facts_and_the_constant(self):
        # CHANGE A drops the label fact: the label is no way to a full run.
        self.assertEqual(self.decision_step()['env'], {
            'EVENT_NAME': '${{ github.event_name }}',
            'IS_DRAFT': '${{ github.event.pull_request.draft }}',
            # Decision of 2 January, 10:49Z: not before a landing any more.
            'BROWSER_TESTS_BEFORE_LANDING': 'false'})
        outputs = self.changes_job().get('outputs') or {}
        self.assertEqual(outputs['full'], '${{ steps.full.outputs.full }}',
                         'SPEC 2: the output must be wired from the new step')
        self.assertEqual(outputs['browser'], '${{ steps.full.outputs.browser }}',
                         'CHANGE B: the second output must be wired from the same step')

    def test_full_is_false_only_for_an_exactly_true_draft(self):
        # CHANGE A: any other or empty value gives 'true' (in doubt everything runs).
        for event_name, is_draft, expected in (
                ('pull_request', 'true', 'false'),     # the one small run
                ('pull_request', 'false', 'true'),
                ('pull_request', '', 'true'), ('pull_request', 'TRUE', 'true'),
                ('pull_request', 'yes', 'true'),
                ('push', '', 'true'), ('push', 'true', 'true'),
                ('', 'true', 'true'), ('workflow_dispatch', '', 'true')):
            with self.subTest(event=event_name, draft=is_draft):
                self.assertEqual(self.drive(event_name, is_draft, 'true')['full'], expected)

    def test_browser_follows_the_constant_rule(self):
        # CHANGE B, both constants: the shipped 'true' and the founder's
        # pending 'false' switch. In doubt stays true whatever the constant.
        for constant in ('true', 'false'):
            for event_name, is_draft, expected in (
                    ('pull_request', 'true', 'false'),
                    ('pull_request', 'false', 'false' if constant == 'false' else 'true'),
                    ('push', '', 'true'),
                    ('pull_request', '', 'true'),
                    ('', 'true', 'true')):
                with self.subTest(constant=constant, event=event_name, draft=is_draft):
                    self.assertEqual(self.drive(event_name, is_draft, constant)['browser'], expected)

    def test_a_draft_with_the_run_e2e_label_is_still_a_small_run(self):
        # CHANGE A: "A draft WITH the label stays a small run."
        for constant in ('true', 'false'):
            with self.subTest(constant=constant):
                written = self.drive('pull_request', 'true', constant)
                self.assertEqual((written['full'], written['browser']), ('false', 'false'))


# Audit of the small-run tests: what each big job needs and asks, as on release
# 5dcc4be75c. Only the `full`/`browser` clause is new; hermetic-build and
# chat-history-core had no condition, so they also gained `needs: changes`.
BIG_JOBS_ON_THE_RELEASE = {
    'design-system': (
        ('changes', 'setup'),
        "success() && needs.changes.outputs.code == 'true' && needs.changes.outputs.spa == 'true'"),
    'design-system-browser': (
        ('changes', 'setup', 'design-system'),
        "success() && needs.changes.outputs.code == 'true' && needs.changes.outputs.spa == 'true'"),
    'design-system-screenshot': (
        ('changes', 'setup', 'design-system'),
        "success() && needs.changes.outputs.code == 'true' && needs.changes.outputs.spa == 'true'"),
    'design-system-audit': (
        ('changes', 'setup', 'design-system', 'design-system-browser', 'design-system-screenshot'),
        "success() && needs.changes.outputs.code == 'true' && needs.changes.outputs.spa == 'true'"),
    'test-race-shards': (
        ('changes', 'setup', 'go-test-plan'),
        "success() && needs.changes.outputs.code == 'true' && needs.changes.outputs.go == 'true'"),
    'history-measurement': (
        ('changes',),
        "success() && needs.changes.outputs.code == 'true'"),
    'hermetic-build': (
        ('changes',),
        'success()'),
    'office-preview-real': (
        ('changes', 'setup'),
        "success() && needs.changes.outputs.code == 'true' && needs.changes.outputs.go == 'true'"),
    'perf-smoke': (
        ('changes', 'setup'),
        "success() && needs.changes.outputs.code == 'true' && needs.changes.outputs.go == 'true'"),
    'test-shards': (
        ('changes', 'setup', 'go-test-plan'),
        "success() && needs.changes.outputs.code == 'true' && needs.changes.outputs.go == 'true'"),
    'vitest': (
        ('changes', 'setup'),
        "success() && needs.changes.outputs.code == 'true' && needs.changes.outputs.spa == 'true'"),
    'chat-history-core': (
        ('changes',),
        'success()'),
    'go-test-plan': (
        ('changes',),
        "success() && needs.changes.outputs.code == 'true' && needs.changes.outputs.go == 'true'"),
    'e2e-plan': (
        ('changes',),
        "!cancelled() && needs.changes.outputs.code == 'true' && needs.changes.result == 'success'"),
    'history-e2e-fixtures': (
        ('changes',),
        "success() && needs.changes.outputs.code == 'true'"),
    'playwright': (
        ('changes', 'e2e-plan', 'setup', 'history-e2e-fixtures'),
        "!cancelled() && needs.changes.outputs.code == 'true' && needs.changes.result == 'success' && needs.e2e-plan.result == 'success' && needs.setup.result == 'success'"),
    'browser-e2e-parts': (
        ('changes', 'fast-tier', 'setup'),
        "!cancelled() && needs.changes.outputs.code == 'true' && needs.changes.result == 'success' && needs.fast-tier.result == 'success' && needs.setup.result == 'success'"),
    'browser-e2e': (
        ('changes', 'browser-e2e-parts'),
        'always()'),
    'browser-e2e-outside': (
        ('changes', 'fast-tier'),
        "!cancelled() && needs.changes.outputs.code == 'true' && needs.changes.result == 'success' && (needs.changes.outputs.go == 'true' || needs.fast-tier.result == 'success')"),
}
SMALL_RUN_CLAUSE = re.compile(r"\s*&&\s*needs\.changes\.outputs\.(?:full|browser) == 'true'")


class DraftRunJobGatingTest(unittest.TestCase):
    """SPEC 3 as amended: which jobs run in the four run kinds, evaluated from
    the parsed conditions with the spec's own decision rule."""

    def setUp(self):
        doc = yaml.load((WORKFLOW_DIR / 'pr.yml').read_text(), Loader=yaml.BaseLoader)
        self.jobs = doc['jobs']

    def runs(self, job_id, kind, constant='true'):
        _, event_name, is_draft = [(k, e, d) for k, e, d in RUN_KINDS if k == kind][0]
        outputs = {'full': spec_full(event_name, is_draft),
                   'browser': spec_browser(event_name, is_draft, constant)}
        facts = {'github.event_name': event_name,
                 'github.event.pull_request.draft': {'true': True, 'false': False}.get(is_draft),
                 'needs.changes.outputs.code': 'true', 'needs.changes.outputs.go': 'true',
                 'needs.changes.outputs.spa': 'true', 'needs.changes.outputs.dispatcher': 'true'}
        facts.update({'needs.changes.outputs.' + key: value for key, value in outputs.items()})
        for needed in self.jobs[job_id].get('needs', []):
            facts['needs.%s.result' % needed] = 'success'
        condition = self.jobs[job_id].get('if')
        if condition is None:
            return True  # an unconditional job runs wherever its needs ran
        return truthy(evaluate(condition, facts))

    def test_every_pr_job_is_classified(self):
        classified = (set(BIG_FULL_JOBS) | set(BIG_BROWSER_JOBS) | set(KEEP_ON_DRAFT_JOBS) |
                      set(COLLECTING_JOBS) | set(UNLISTED_INFRA_JOBS) | {'ci-required'})
        self.assertEqual(set(self.jobs), classified,
                         'a job in neither list of the spec was added without a decision')

    def test_big_full_jobs_run_only_on_a_full_run(self):
        for job_id in BIG_FULL_JOBS:
            with self.subTest(job=job_id):
                self.assertNotIn('needs.changes.outputs.browser', self.jobs[job_id].get('if') or '',
                                 'CHANGE B: only the six browser jobs switch on browser')
                for kind, _, _ in RUN_KINDS:
                    self.assertEqual(self.runs(job_id, kind), kind in ('ready', 'push'), kind)

    def test_browser_jobs_switch_on_browser_in_both_constants(self):
        for job_id in BIG_BROWSER_JOBS:
            with self.subTest(job=job_id):
                condition = self.jobs[job_id].get('if') or ''
                self.assertNotIn('needs.changes.outputs.full', condition,
                                 'CHANGE B: the six browser jobs use browser, not full')
                for constant in ('true', 'false'):
                    for kind, _, _ in RUN_KINDS:
                        expected = kind == 'push' or (kind == 'ready' and constant == 'true')
                        self.assertEqual(self.runs(job_id, kind, constant), expected,
                                         kind + ', constant ' + constant)

    def test_keep_on_draft_jobs_still_run_on_a_draft(self):
        for job_id in KEEP_ON_DRAFT_JOBS:
            with self.subTest(job=job_id):
                condition = self.jobs[job_id].get('if') or ''
                self.assertNotIn('needs.changes.outputs.full', condition)
                self.assertNotIn('needs.changes.outputs.browser', condition)
                for kind, _, _ in RUN_KINDS:
                    self.assertTrue(self.runs(job_id, kind), kind)

    def test_big_jobs_wait_and_filter_as_on_the_release(self):
        self.assertLessEqual(set(BIG_FULL_JOBS + BIG_BROWSER_JOBS), set(BIG_JOBS_ON_THE_RELEASE))
        for job_id, (needs, condition) in BIG_JOBS_ON_THE_RELEASE.items():
            with self.subTest(job=job_id):
                job = self.jobs[job_id]
                waits = job.get('needs', [])
                self.assertEqual(tuple([waits] if isinstance(waits, str) else waits), needs,
                                 'a job it now waits for can skip it')
                self.assertEqual(SMALL_RUN_CLAUSE.sub('', job.get('if', '')), condition,
                                 'only the full/browser clause may differ from the release')
                self.assertNotIn('continue-on-error', job, 'its failure would count as success')

    def test_the_collecting_jobs_run_in_both_kinds(self):
        for job_id in COLLECTING_JOBS:
            self.assertEqual(self.jobs[job_id]['if'], 'always()',
                             job_id + ': SPEC 3, the collectors must never be skipped')


class CollectingJobsSmallRunTest(unittest.TestCase):
    """SPEC 3 as amended by CHANGE 2 C: the three collecting jobs must be green
    on a small run with the big jobs skipped, and as strict as today on a full
    run. Their real checked-in step bodies are executed."""

    def setUp(self):
        doc = yaml.load((WORKFLOW_DIR / 'pr.yml').read_text(), Loader=yaml.BaseLoader)
        self.jobs = doc['jobs']

    def step(self, job_id, name_prefix):
        found = [s for s in self.jobs[job_id]['steps']
                 if (s.get('name') or '').startswith(name_prefix)]
        self.assertEqual(len(found), 1, '%s: step %r' % (job_id, name_prefix))
        return found[0]

    def race_plan(self):
        [plan] = [s for s in self.jobs['go-test-plan']['steps'] if s.get('id') == 'plan']
        output = Path(tempfile.mkdtemp(prefix='race-plan-')) / 'out'
        result = bounded.run(['bash', '-e', '-c', plan['run']], 120, 'the race plan', cwd=ROOT,
                             env=dict(os.environ, GITHUB_OUTPUT=str(output)))
        result.check_returncode()
        return dict(line.split('=', 1) for line in output.read_text().splitlines())['race_shards']

    def results(self, **overrides):
        results = {'changes': 'success', 'test-shards': 'skipped',
                   'browser-e2e-outside': 'skipped', 'design-system-locks': 'success',
                   'design-system-audit': 'skipped', 'test-race-shards': 'skipped',
                   'go-test-plan': 'skipped'}
        for key, value in overrides.items():
            job_id = key.replace('_', '-')   # job ids have hyphens, keywords cannot
            if job_id not in results:
                raise KeyError('not a collected job: ' + job_id)
            results[job_id] = value
        return results

    def outputs(self, full, browser, race_shards=None):
        outputs = {'changes': {'code': 'true', 'go': 'true', 'spa': 'true',
                               'dispatcher': 'true', 'full': full, 'browser': browser}}
        if race_shards is not None:
            outputs['go-test-plan'] = {'race_shards': race_shards}
        return outputs

    def drive(self, job_id, step, results, outputs):
        env = {key: interpolate_needs(value, results, outputs)
               for key, value in (step.get('env') or {}).items()}
        body = interpolate_needs(step.get('run') or '', results, outputs)
        result = bounded.run(['bash', '-e', '-o', 'pipefail', '-c', body], 120, job_id,
                             cwd=ROOT, env=dict(os.environ, **env))
        return result.returncode, result.stdout + result.stderr

    def test_test_job_is_green_on_a_small_run_and_strict_on_a_full_run(self):
        step = self.step('test', 'Require every Go test shard')
        for kind in ('draft', 'draft-with-run-e2e-label'):
            with self.subTest(kind=kind):   # CHANGE 2 C: the Go suites are left out
                code, log = self.drive('test', step, self.results(), self.outputs('false', 'false'))
                self.assertEqual(code, 0, log)
        for full, browser, shards, chrome in (
                ('true', 'true', 'success', 'success'),      # ready, constant true
                ('true', 'false', 'success', 'skipped'),     # CHANGE B: green without browser jobs
                ('true', 'true', 'success', 'success')):     # push
            code, log = self.drive('test', step,
                                   self.results(test_shards=shards, browser_e2e_outside=chrome),
                                   self.outputs(full, browser))
            self.assertEqual(code, 0, log)
        for result in ('skipped', 'failure', 'cancelled'):   # strict as today
            with self.subTest(full_run_result=result):
                code, log = self.drive('test', step,
                                       self.results(test_shards=result, browser_e2e_outside='success'),
                                       self.outputs('true', 'true'))
                self.assertNotEqual(code, 0, log)
                self.assertIn('Go test shards: %s (expected success)' % result, log)
            with self.subTest(full_run_chrome_result=result):
                code, log = self.drive('test', step,
                                       self.results(test_shards='success', browser_e2e_outside=result),
                                       self.outputs('true', 'true'))
                self.assertNotEqual(code, 0, log)
                self.assertIn('Chrome tests outside the browser package: %s (expected success)' % result, log)
        for result in ('failure', 'cancelled'):              # a failed small job is red in both
            with self.subTest(small_run_result=result):
                code, log = self.drive('test', step, self.results(test_shards=result),
                                       self.outputs('false', 'false'))
                self.assertNotEqual(code, 0, log)

    def test_test_race_is_green_on_a_small_run_and_strict_on_a_full_run(self):
        step = self.step('test-race', 'Require every Go race shard')
        plan = self.race_plan()
        for kind in ('draft', 'draft-with-run-e2e-label'):
            for planned in ('', plan):
                with self.subTest(kind=kind, plan='present' if planned else 'absent'):
                    code, log = self.drive('test-race', step, self.results(),
                                           self.outputs('false', 'false', planned))
                    self.assertEqual(code, 0, log)
        for full, browser in (('true', 'true'), ('true', 'true')):
            code, log = self.drive('test-race', step,
                                   self.results(test_race_shards='success', go_test_plan='success'),
                                   self.outputs(full, browser, plan))
            self.assertEqual(code, 0, log)                   # ready, constant true / push
        for result in ('skipped', 'failure', 'cancelled'):
            with self.subTest(full_run_result=result):
                code, log = self.drive('test-race', step, self.results(test_race_shards=result),
                                       self.outputs('true', 'true', plan))
                self.assertNotEqual(code, 0, log)
        for result in ('failure', 'cancelled'):
            with self.subTest(small_run_result=result):
                code, log = self.drive('test-race', step, self.results(test_race_shards=result),
                                       self.outputs('false', 'false', plan))
                self.assertNotEqual(code, 0, log)

    def test_design_system_summary_is_green_on_a_small_run_and_strict_on_a_full_run(self):
        [step] = self.jobs['design-system-audit-summary']['steps']
        for kind in ('draft', 'draft-with-run-e2e-label'):
            with self.subTest(kind=kind):   # locks stay in a small run; the audit is left out
                code, log = self.drive('design-system-audit-summary', step,
                                       self.results(), self.outputs('false', 'false'))
                self.assertEqual(code, 0, log)
        for full, browser in (('true', 'true'), ('true', 'false'), ('true', 'true')):
            code, log = self.drive('design-system-audit-summary', step,
                                   self.results(design_system_audit='success'),
                                   self.outputs(full, browser))
            self.assertEqual(code, 0, log)   # ready both constants / push: the audit is a full job
        for result in ('skipped', 'failure', 'cancelled'):
            with self.subTest(full_run_result=result):
                code, log = self.drive('design-system-audit-summary', step,
                                       self.results(design_system_audit=result),
                                       self.outputs('true', 'true'))
                self.assertNotEqual(code, 0, log)
        code, log = self.drive('design-system-audit-summary', step,
                               self.results(design_system_locks='failure'),
                               self.outputs('false', 'false'))
        self.assertNotEqual(code, 0, log)    # a failed small job is red in both
        outputs = self.outputs('true', 'true')
        outputs['changes']['code'] = outputs['changes']['spa'] = 'false'
        code, log = self.drive('design-system-audit-summary', step, self.results(), outputs)
        self.assertEqual(code, 0, log)       # no SPA change: skipped on purpose, as today


class CiRequiredCheckTest(unittest.TestCase):
    """SPEC 4 + CHANGE A/B: the name of the check, the refusal guard and the
    small-run summary, all decided from the same two event facts."""

    def setUp(self):
        doc = yaml.load((WORKFLOW_DIR / 'pr.yml').read_text(), Loader=yaml.BaseLoader)
        self.ci = doc['jobs']['ci-required']

    def event_facts(self, event_name, is_draft):
        """Exactly the two facts of CHANGE A; any third fact raises."""
        return {'github.event_name': event_name,
                'github.event.pull_request.draft': {'true': True, 'false': False}.get(is_draft)}

    def facts(self, event_name, is_draft):
        facts = self.event_facts(event_name, is_draft)
        facts['needs.changes.outputs.full'] = spec_full(event_name, is_draft)
        return facts

    def rendered_name(self, event_name, is_draft):
        return render(self.ci['name'], self.event_facts(event_name, is_draft))

    def test_the_name_depends_only_on_the_two_event_facts(self):
        # CHANGE A: the label is no way to a full run, so no label fact may appear.
        name = self.ci['name']
        self.assertNotIn('run-e2e', name)
        self.assertNotIn('labels', name)
        for kind, event, draft in RUN_KINDS:
            expected = FULL_CHECK_NAME if kind in ('ready', 'push') else SMALL_CHECK_NAME
            with self.subTest(kind=kind):
                self.assertEqual(self.rendered_name(event, draft), expected)
        for event, draft in (('pull_request', ''), ('pull_request', 'TRUE')):
            with self.subTest(event=event, draft=draft):   # in doubt: a full run, called CI
                self.assertEqual(self.rendered_name(event, draft), FULL_CHECK_NAME)

    def test_the_check_is_never_skipped(self):
        self.assertEqual(self.ci['if'], 'always()',
                         'SPEC 4: GitHub counts a skipped job as Success, so it always runs')

    def refusal_step(self):
        steps = [s for s in self.ci['steps']
                 if s.get('name') == 'Refuse a full run that left out the big jobs']
        self.assertEqual(len(steps), 1,
                         'SPEC 4: the guard step must exist (found %d)' % len(steps))
        [step] = steps
        self.assertEqual(step['if'], 'always()', 'SPEC 4: it must run with if: always()')
        return step

    def test_full_due_is_decided_by_the_name_condition(self):
        step = self.refusal_step()
        self.assertIn('FULL_DUE', step['env'])
        self.assertEqual(step['env']['FULL'], '${{ needs.changes.outputs.full }}',
                         'SPEC 4: FULL is needs.changes.outputs.full')
        for kind, event, draft in RUN_KINDS:
            with self.subTest(kind=kind):
                due = render(step['env']['FULL_DUE'], self.event_facts(event, draft))
                self.assertIn(due, ('true', 'false'), 'SPEC 4: FULL_DUE is true or false')
                self.assertEqual(due == 'true', self.rendered_name(event, draft) == FULL_CHECK_NAME,
                                 'SPEC 4: FULL_DUE is the same expression as for the name')

    def drive_refusal(self, kind, constant='true', full=None, browser=None, browser_results=None,
                      job_results=None, paths=None):
        step = self.refusal_step()
        _, event, draft = [(k, e, d) for k, e, d in RUN_KINDS if k == kind][0]
        full = spec_full(event, draft) if full is None else full
        browser = spec_browser(event, draft, constant) if browser is None else browser
        uniform = 'success' if browser == 'true' else 'skipped'
        # Every job "CI" needs has a result, as on GitHub: the big jobs follow
        # `full`, the browser jobs `browser`, the rest ran. Only jobs in `needs`
        # get one, so a step that reads any other job fails the test.
        results = {name: 'success' for name in self.ci['needs']}
        results.update({name: 'success' if full == 'true' else 'skipped'
                        for name in BIG_FULL_JOBS if name in results})
        results.update({name: uniform for name in BIG_BROWSER_JOBS if name in results})
        for override in (browser_results, job_results):
            if override is not None:
                self.assertLessEqual(set(override), set(results), 'a job "CI" does not need')
                results.update(override)
        changed = {'code': 'true', 'go': 'true', 'spa': 'true'}
        changed.update(paths or {})
        outputs = {'changes': dict(changed, full=full, browser=browser)}
        env = {key: interpolate_needs(value, results, outputs, self.event_facts(event, draft))
               for key, value in (step.get('env') or {}).items()}
        result = bounded.run(['bash', '-e', '-o', 'pipefail', '-c', step['run']], 120,
                             'the refusal step', cwd=ROOT, env=dict(os.environ, **env))
        return result.returncode, result.stdout + result.stderr

    def test_a_small_run_is_never_refused(self):
        for kind in ('draft', 'draft-with-run-e2e-label'):
            with self.subTest(kind=kind):
                code, log = self.drive_refusal(kind)
                self.assertEqual(code, 0, log)

    def test_a_ready_run_is_not_refused_with_or_without_the_browser_jobs(self):
        code, log = self.drive_refusal('ready')                        # constant true
        self.assertEqual(code, 0, log)
        code, log = self.drive_refusal('ready', constant='false')      # CHANGE B: green without them
        self.assertEqual(code, 0, log)

    def test_a_push_that_ran_everything_is_not_refused(self):
        code, log = self.drive_refusal('push')
        self.assertEqual(code, 0, log)

    def test_a_full_run_due_with_the_big_jobs_left_out_is_refused(self):
        # SPEC 4: it fails if FULL_DUE is not exactly 'false' and FULL is not exactly 'true'.
        for kind in ('ready', 'push'):
            for left_out in ('false', ''):
                with self.subTest(kind=kind, full=left_out):
                    code, log = self.drive_refusal(kind, full=left_out)
                    self.assertNotEqual(code, 0, log)

    def test_a_push_still_refuses_left_out_browser_tests(self):
        # CHANGE B: on a push browser must be 'true' and none of the browser
        # jobs may be skipped, whatever the constant says.
        code, log = self.drive_refusal('push', browser='false')
        self.assertNotEqual(code, 0, log)
        for job_id in BIG_BROWSER_JOBS:
            if job_id not in self.ci['needs']:
                continue   # browser-e2e-parts reaches "CI" through its gate browser-e2e
            with self.subTest(left_out=job_id):
                code, log = self.drive_refusal('push', browser_results={job_id: 'skipped'})
                self.assertNotEqual(code, 0, log)

    def test_a_due_big_job_that_was_skipped_is_refused(self):
        # Review F1: in a full run a big job that is due and did not run is red.
        for kind in ('ready', 'push'):
            for job_id in DUE_IN_EVERY_FULL_RUN + tuple(PATH_FILTERED_BIG_JOBS):
                with self.subTest(kind=kind, job=job_id):
                    code, log = self.drive_refusal(kind, job_results={job_id: 'skipped'})
                    self.assertNotEqual(code, 0, log)

    def test_another_paths_answer_does_not_excuse_a_due_job(self):
        for job_id, filters in PATH_FILTERED_BIG_JOBS.items():
            for other in sorted({'code', 'go', 'spa'} - set(filters)):
                with self.subTest(job=job_id, unrelated=other):
                    code, log = self.drive_refusal('ready', job_results={job_id: 'skipped'},
                                                   paths={other: 'false'})
                    self.assertNotEqual(code, 0, log)

    def test_a_big_job_its_path_filter_left_out_is_not_refused(self):
        for kind in ('ready', 'push'):
            for job_id, filters in PATH_FILTERED_BIG_JOBS.items():
                for name in filters:
                    with self.subTest(kind=kind, job=job_id, unchanged=name):
                        code, log = self.drive_refusal(kind, job_results={job_id: 'skipped'},
                                                       paths={name: 'false'})
                        self.assertEqual(code, 0, log)
        code, log = self.drive_refusal('ready', paths={'code': 'false'},
                                       job_results={job: 'skipped' for job in PATH_FILTERED_BIG_JOBS})
        self.assertEqual(code, 0, log)

    def test_no_green_summary_after_a_refusal(self):
        # Review F4: the step that reports "every gate passed" must not run
        # after the refusal failed, and must still run when it did not.
        steps = self.ci['steps']
        refusal = self.refusal_step()
        aggregates = [i for i, s in enumerate(steps)
                      if 'ci-quarantine.py aggregate' in (s.get('run') or '')]
        self.assertEqual(len(aggregates), 1, 'one step reports the result of all gates')
        [index] = aggregates
        self.assertLess(steps.index(refusal), index, 'the refusal decides before the report')
        expression = steps[index].get('if', '')
        self.assertNotRegex(expression, r'(success|failure|cancelled)\(\)',
                            'this test only models always()')

        def runs(outcome, event, draft):
            if 'always()' not in expression:
                if outcome != 'success':
                    return False      # implicit success()
                if not expression:
                    return True
            facts = self.facts(event, draft)
            if 'id' in refusal:
                facts['steps.%s.outcome' % refusal['id']] = outcome
            return truthy(evaluate(expression, facts))

        for kind, event, draft in RUN_KINDS:
            with self.subTest(kind=kind):
                self.assertFalse(runs('failure', event, draft),
                                 'a green summary would follow the refusal')
                self.assertTrue(runs('success', event, draft))

    def test_a_small_run_says_why_in_one_summary_line(self):
        lines = [s for s in self.ci['steps']
                 if 'GITHUB_STEP_SUMMARY' in (s.get('run') or '')
                 and SMALL_RUN_SUMMARY in (s.get('run') or '')]
        self.assertTrue(lines,
                        'SPEC 4/CHANGE A: a ci-required step must write the small-run summary line')
        [step] = lines
        small_kinds = ('draft', 'draft-with-run-e2e-label')
        for kind, event, draft in RUN_KINDS:
            with self.subTest(kind=kind):
                self.assertEqual(truthy(evaluate(step['if'], self.facts(event, draft))),
                                 kind in small_kinds,
                                 'the summary step must be gated to the small runs')
        temp = tempfile.TemporaryDirectory(prefix='small-summary-')
        self.addCleanup(temp.cleanup)
        summary = Path(temp.name) / 'summary'
        env = {key: interpolate_needs(value, self.results_for_summary(), {'changes': {'full': 'false'}})
               for key, value in (step.get('env') or {}).items()}
        body = interpolate_needs(step.get('run') or '', self.results_for_summary(),
                                 {'changes': {'full': 'false'}})
        result = bounded.run(['bash', '-e', '-o', 'pipefail', '-c', body], 120, 'the summary step',
                             cwd=ROOT, env=dict(os.environ, GITHUB_STEP_SUMMARY=str(summary), **env))
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(summary.read_text().strip(), SMALL_RUN_SUMMARY,
                         'SPEC 4: the summary says it in exactly one line')

    def results_for_summary(self):
        return {name: 'skipped' if name in BIG_FULL_JOBS + BIG_BROWSER_JOBS else 'success'
                for name in self.ci['needs']}

    def test_the_aggregate_stays_red_for_a_failed_small_job(self):
        case = fixtures.QuarantineTest('test_unlisted_job_failure_blocks_alongside_quarantine')
        case.setUp()
        self.addCleanup(case.doCleanups)
        case.needs = {name: {'result': result} for name, result in self.results_for_summary().items()}
        self.assertEqual(case.invoke(), 0, case.output)   # a small run is green
        case.needs['lint'] = {'result': 'failure'}        # a failed small job is red
        self.assertEqual(case.invoke(), 1, case.output)
        self.assertIn('| lint | failure |', case.summary)
        # The real-Chrome job is left out of a small run, so "failed" is no state
        # of one. Should it happen all the same, "CI" must not excuse it.
        case.needs['lint'] = {'result': 'success'}
        case.needs['browser-e2e-outside'] = {'result': 'failure'}
        self.assertEqual(case.invoke(), 1, case.output)
        self.assertIn('| browser-e2e-outside | failure |', case.summary)


class EveryFullRunJobIsCheckedForASkipTest(unittest.TestCase):
    """Chief Architect, review F1: a job that asks for full == 'true' must turn
    something red when it is skipped on a full run. The jobs, and the steps
    that watch them, are read from pr.yml; no list is copied here."""

    ASKS_FOR_FULL = re.compile(r"needs\.changes\.outputs\.full\s*==\s*'true'")

    def setUp(self):
        doc = yaml.load((WORKFLOW_DIR / 'pr.yml').read_text(), Loader=yaml.BaseLoader)
        self.jobs = doc['jobs']

    def needed_by(self, job_id):
        needs = self.jobs[job_id].get('needs') or []
        return [needs] if isinstance(needs, str) else needs

    def skipped_with(self, job_id):
        """The job and all that GitHub skips with it: a job that needs a
        skipped one is skipped too, unless its `if` says always()."""
        skipped, grew = {job_id}, True
        while grew:
            grew = False
            for name, job in self.jobs.items():
                if (name not in skipped and skipped.intersection(self.needed_by(name))
                        and 'always()' not in job.get('if', '')):
                    skipped.add(name)
                    grew = True
        return skipped

    def drive(self, watcher, step, skipped=()):
        """One step of a push, everything successful except the jobs `skipped`."""
        results = {name: 'skipped' if name in skipped else 'success'
                   for name in self.needed_by(watcher)}
        outputs = {'changes': {'code': 'true', 'go': 'true', 'spa': 'true',
                               'dispatcher': 'true', 'full': 'true', 'browser': 'true'},
                   'go-test-plan': {'race_shards': self.race_shards}}
        facts = {'github.event_name': 'push', 'github.event.pull_request.draft': None}
        env = {key: interpolate_needs(value, results, outputs, facts)
               for key, value in (step.get('env') or {}).items()}
        body = interpolate_needs(step['run'], results, outputs, facts)
        return bounded.run(['bash', '-e', '-o', 'pipefail', '-c', body], 120, watcher,
                           cwd=ROOT, env=dict(os.environ, **env)).returncode

    def test_no_full_run_job_can_be_skipped_unnoticed(self):
        full_jobs = [job_id for job_id, job in self.jobs.items()
                     if self.ASKS_FOR_FULL.search(job.get('if', ''))]
        self.assertIn('test-shards', full_jobs, 'the reading of pr.yml found nothing')
        self.race_shards = CollectingJobsSmallRunTest.race_plan(self)
        # "CI" itself and every job it needs can watch another job.
        watchers = ['ci-required'] + self.needed_by('ci-required')
        for job_id in full_jobs:
            with self.subTest(job=job_id):
                guards, skipped = [], self.skipped_with(job_id)
                for watcher in watchers:
                    seen = skipped.intersection(self.needed_by(watcher))
                    if not seen:
                        continue
                    for step in self.jobs[watcher].get('steps', []):
                        text = (step.get('run') or '') + ''.join((step.get('env') or {}).values())
                        if not any('needs.%s.result' % name in text for name in seen):
                            continue
                        if self.drive(watcher, step) == 0 and self.drive(watcher, step, skipped) != 0:
                            guards.append(watcher)
                self.assertTrue(guards, '%s is skipped on a full run and nothing turns red' % job_id)


class OtherWorkflowsSmallRunTest(unittest.TestCase):
    """SPEC 5 + CHANGE 2 D: build.yml and cross-platform.yml skip every job on
    a small run with a job-level if on the two facts; CodeQL and Shellcheck
    stay unchanged; only pr.yml's concurrency group knows the draft state."""

    def load(self, name):
        return yaml.load((WORKFLOW_DIR / name).read_text(), Loader=yaml.BaseLoader)

    def event_facts(self, event_name, draft_bool):
        return {'github.event_name': event_name, 'github.event.pull_request.draft': draft_bool}

    def test_every_job_of_build_and_cross_platform_skips_a_small_run(self):
        for name in ('build.yml', 'cross-platform.yml'):
            for job_id, job in self.load(name)['jobs'].items():
                with self.subTest(workflow=name, job=job_id):
                    condition = job.get('if')
                    self.assertIsNotNone(condition, 'SPEC 5: a job-level if is required')
                    # CHANGE A: the label is no way to a full run, here either.
                    self.assertNotIn('run-e2e', condition)
                    self.assertNotIn('labels', condition)
                    for kind, event, draft in RUN_KINDS:
                        runs = truthy(evaluate(condition, self.event_facts(
                            event, {'true': True, 'false': False}.get(draft))))
                        self.assertEqual(runs, kind in ('ready', 'push'), kind)

    def test_codeql_and_shellcheck_stay_unchanged(self):
        for name in ('codeql.yml', 'shellcheck.yml'):
            for job_id, job in self.load(name)['jobs'].items():
                condition = job.get('if') or ''
                with self.subTest(workflow=name, job=job_id):
                    self.assertNotIn('draft', condition)
                    self.assertNotIn('needs.changes.outputs.full', condition)
                    self.assertNotIn('needs.changes.outputs.browser', condition)

    def test_only_pr_ymls_concurrency_knows_the_draft_state(self):
        for name in ('build.yml', 'cross-platform.yml', 'codeql.yml', 'shellcheck.yml'):
            block = str(self.load(name).get('concurrency') or {})
            self.assertNotIn('draft', block, name + ': CHANGE 2 D touches pr.yml only')
        group = self.load('pr.yml')['concurrency']['group']
        self.assertIn('github.event.pull_request.draft', group,
                      'CHANGE 2 D: the draft state is part of the concurrency group')

    def test_the_concurrency_group_differs_between_draft_and_ready(self):
        doc = self.load('pr.yml')
        # CHANGE 2 D: pushes to the same pull request still cancel the older
        # run of the same kind. Chief Architect and PM, 2 January 11:23Z: only a
        # pull request does; a release run is never cancelled.
        self.assertEqual(doc['concurrency']['cancel-in-progress'],
                         "${{ github.event_name == 'pull_request' }}")
        group = doc['concurrency']['group']
        facts = {'github.event_name': 'pull_request', 'github.event.pull_request.draft': True,
                 'github.event.pull_request.number': '42', 'github.ref': 'refs/heads/work/lane'}
        draft_group = render(group, facts)
        facts['github.event.pull_request.draft'] = False
        ready_group = render(group, facts)
        self.assertNotEqual(draft_group, ready_group,
                            'CHANGE 2 D: ready must no longer cancel a running small run')
        facts['github.event.pull_request.draft'] = True
        self.assertEqual(draft_group, render(group, facts), 'two draft runs share the group')
        facts['github.event.pull_request.draft'] = False
        self.assertEqual(ready_group, render(group, facts), 'two ready runs share the group')
        push_facts = {'github.event_name': 'push', 'github.event.pull_request.draft': None,
                      'github.event.pull_request.number': None, 'github.ref': 'refs/heads/work/lane'}
        self.assertEqual(render(group, push_facts), render(group, push_facts),
                         'two pushes of the same draft share their own group')
        self.assertNotIn(render(group, push_facts), (draft_group, ready_group),
                         'a push has its own group, apart from the pull request')

    def test_only_a_pull_request_cancels_its_older_run(self):
        value = self.load('pr.yml')['concurrency']['cancel-in-progress']
        for label, facts, cancels in (
                ('draft', {'github.event_name': 'pull_request'}, 'true'),
                ('ready', {'github.event_name': 'pull_request'}, 'true'),
                ('push to release/v0.1.1', {'github.event_name': 'push',
                                            'github.ref': 'refs/heads/release/v0.1.1'}, 'false'),
                ('push to main', {'github.event_name': 'push', 'github.ref': 'refs/heads/main'}, 'false')):
            with self.subTest(label):
                self.assertEqual(render(value, facts), cancels)

class BrowserTestsAfterMergeTest(unittest.TestCase):
    """Decision of 2 January, 10:49Z: the browser tests without a paid model run
    only on a push to the release. On a pull request, draft or ready, they are
    left out and "CI" is still green; on a push they run, and a red one turns
    "CI" red. The checked-in switch and conditions are used, not chosen here."""

    PULL_REQUESTS = ('draft', 'draft-with-run-e2e-label', 'ready')

    def setUp(self):
        doc = yaml.load((WORKFLOW_DIR / 'pr.yml').read_text(), Loader=yaml.BaseLoader)
        self.jobs = doc['jobs']

    def shipped_outputs(self, kind):
        """Run the real `full` step with the constant the file ships."""
        _, event, draft = [(k, e, d) for k, e, d in RUN_KINDS if k == kind][0]
        steps = [s for s in self.jobs['changes']['steps'] if s.get('id') == 'full']
        self.assertEqual(len(steps), 1, 'no `full` step in job changes: nothing leaves the browser tests out')
        [step] = steps
        temp = tempfile.TemporaryDirectory(prefix='browser-after-merge-')
        self.addCleanup(temp.cleanup)
        written = Path(temp.name) / 'github_output'
        result = bounded.run(
            ['bash', '-e', '-o', 'pipefail', '-c', step['run']], 120, 'the full step', cwd=ROOT,
            env=dict(os.environ, EVENT_NAME=event, IS_DRAFT=draft, GITHUB_OUTPUT=str(written),
                     BROWSER_TESTS_BEFORE_LANDING=step['env']['BROWSER_TESTS_BEFORE_LANDING']))
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        return event, draft, dict(line.split('=', 1) for line in written.read_text().splitlines())

    def test_the_six_browser_jobs_run_only_on_a_push(self):
        for kind, _, _ in RUN_KINDS:
            event, draft, outputs = self.shipped_outputs(kind)
            facts = {'github.event_name': event,
                     'github.event.pull_request.draft': {'true': True, 'false': False}.get(draft),
                     'needs.changes.outputs.code': 'true', 'needs.changes.outputs.go': 'true',
                     'needs.changes.outputs.spa': 'true', 'needs.changes.outputs.dispatcher': 'true'}
            facts.update({'needs.changes.outputs.' + key: value for key, value in outputs.items()})
            for job_id in BIG_BROWSER_JOBS:
                with self.subTest(kind=kind, job=job_id):
                    for needed in self.jobs[job_id].get('needs', []):
                        facts['needs.%s.result' % needed] = 'success'
                    self.assertEqual(truthy(evaluate(self.jobs[job_id]['if'], facts)), kind == 'push')

    MAY_NEED_A_BROWSER_JOB = ('test', 'ci-required') + BIG_BROWSER_JOBS

    @classmethod
    def forbidden_needs(cls, jobs):
        """Jobs that would be skipped along with a left-out browser job."""
        found = []
        for job_id, job in jobs.items():
            needs = job.get('needs', [])
            needs = [needs] if isinstance(needs, str) else needs
            if job_id not in cls.MAY_NEED_A_BROWSER_JOB and set(needs) & set(BIG_BROWSER_JOBS):
                found.append(job_id)
        return sorted(found)

    def test_only_test_and_ci_may_need_a_browser_job(self):
        # GitHub skips a job whose needed job was skipped, and "CI" counts a
        # skip as passed: a job could then fall away with everything still green.
        self.assertEqual(self.forbidden_needs(self.jobs), [])
        for job_id in ('test', 'ci-required'):
            with self.subTest(always_runs=job_id):
                self.assertEqual(self.jobs[job_id]['if'], 'always()')

    def test_the_needs_check_finds_a_planted_case(self):
        for needs in (['changes', 'playwright'], 'browser-e2e'):
            with self.subTest(needs=needs):
                planted = dict(self.jobs, lint=dict(self.jobs['lint'], needs=needs))
                self.assertEqual(self.forbidden_needs(planted), ['lint'])
        for job_id in BIG_BROWSER_JOBS:
            with self.subTest(left_out=job_id):
                planted = dict(self.jobs, security=dict(self.jobs['security'], needs=[job_id]))
                self.assertEqual(self.forbidden_needs(planted), ['security'])

    def aggregate(self, failed=None, left_out=()):
        """The real "CI" aggregate over exactly the jobs it declares."""
        case = fixtures.QuarantineTest('test_unlisted_job_failure_blocks_alongside_quarantine')
        case.setUp()
        self.addCleanup(case.doCleanups)
        case.manifest = []   # no open quarantine may excuse anything here
        needs = self.jobs['ci-required']['needs']
        case.needs = {name: {'result': 'skipped' if name in left_out else 'success'} for name in needs}
        case.needs['changes']['outputs'] = {'code': 'true', 'spa': 'true'}
        # One selected shard, whose job the fake GitHub reports as failed: a red
        # "playwright" result comes with that evidence.
        case.needs['e2e-plan']['outputs'] = {'matrix': '{"include": [{"group": "llm-conformance-chat"}]}'}
        if failed:
            case.needs[failed]['result'] = 'failure'
        return case.invoke(), case.output + case.summary

    def test_ci_is_green_on_a_pull_request_that_left_them_out(self):
        code, log = self.aggregate(left_out=BIG_BROWSER_JOBS)
        self.assertEqual(code, 0, log)

    def test_a_red_browser_job_turns_ci_red_on_the_push(self):
        needed = [job for job in BIG_BROWSER_JOBS if job in self.jobs['ci-required']['needs']]
        # browser-e2e-parts reaches "CI" through its gate browser-e2e, which needs it.
        self.assertEqual(sorted(set(BIG_BROWSER_JOBS) - set(needed)), ['browser-e2e-parts'])
        self.assertIn('browser-e2e-parts', self.jobs['browser-e2e']['needs'])
        for job_id in needed:
            with self.subTest(red=job_id):
                code, log = self.aggregate(failed=job_id)
                self.assertEqual(code, 1, log)
                self.assertIn(job_id, log)


if __name__ == '__main__':
    unittest.main(verbosity=2)
