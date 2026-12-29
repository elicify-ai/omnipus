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
        for path in sorted((ROOT / '.github/workflows').glob('*.yml')):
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
        workflow = yaml.load((ROOT / '.github/workflows/pr.yml').read_text(), Loader=yaml.BaseLoader)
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
        workflow = yaml.load((ROOT / '.github/workflows/pr.yml').read_text(), Loader=yaml.BaseLoader)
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
        jobs = yaml.safe_load((ROOT / '.github/workflows' / workflow).read_text(encoding='utf-8'))['jobs']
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
        self.assertEqual(shard['if'], "success() && needs.changes.outputs.code == 'true' && needs.changes.outputs.go == 'true'")
        self.assertEqual(chrome['needs'], ['changes', 'fast-tier'])
        # The Go condition must be sufficient even after an unrelated fast-tier failure.
        self.assertEqual(' '.join(chrome['if'].split()),
                         "!cancelled() && needs.changes.outputs.code == 'true' && needs.changes.result == 'success' && "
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
        self.jobs = yaml.load((ROOT / '.github/workflows/pr.yml').read_text(), Loader=yaml.BaseLoader)['jobs']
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
        self.assertEqual((job['needs'], job['if']), (['changes', 'browser-e2e-parts'], 'always()'))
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


if __name__ == '__main__':
    unittest.main(verbosity=2)
