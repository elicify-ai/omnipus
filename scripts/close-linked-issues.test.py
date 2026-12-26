#!/usr/bin/env python3
"""Tests the script inside .github/workflows/close-linked-issues.yml.

The script is taken from the workflow file, so what is tested is what runs.
The closing part runs as its own process against a local fake of the GitHub
API; no real issue is read or closed.
"""
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
import shlex
import subprocess
import tempfile
import threading
import unittest
from unittest import mock

import yaml

ROOT = Path(__file__).resolve().parent.parent
# BaseLoader keeps the key 'on' a string (YAML 1.1 would read it as a boolean).
WORKFLOW = yaml.load(
    (ROOT / '.github/workflows/close-linked-issues.yml').read_text(encoding='utf-8'),
    Loader=yaml.BaseLoader)
JOB = WORKFLOW['jobs']['close']
STEP = JOB['steps'][0]
SCRIPT = {'__name__': 'script'}
exec(compile(STEP['run'], 'close-linked-issues.yml', 'exec'), SCRIPT)

REPO = 'elicify-ai/omnipus'
ISSUES = f'/repos/{REPO}/issues/'
OPEN = {'state': 'open'}
WARNING = '::warning::Not closed, because only references at the top of the description count: '


class RuleTest(unittest.TestCase):
    def check(self, cases):
        """Each case: description, numbers to close, numbers in the warning."""
        for text, closes, warns in cases:
            with self.subTest(text=text):
                self.assertEqual(SCRIPT['issues_named'](text), (closes, warns))

    def test_the_top_lines_close(self):
        self.check([
            ('Closes #5', [5], []),
            ('Closes #1, closes #2', [1, 2], []),
            ('Closes #1\nFixes #2\n\nresolves #3', [1, 2, 3], []),
            ('Refs #1\nPart of #2, #3\n\nCloses #4\n\nText', [4], []),
            ('\n \t\nCLOSES #5  \t\n \nText.', [5], []),
            ('Closes #5\r\nCloses #6\r\n\r\nText\r\n', [5, 6], []),
            ('Closes #5\rCloses #6', [5, 6], []),
            ('Closes #5.\nPart of #6.', [5], []),
            ('Closes #5\ncloses #5\n\nText, fixes #5', [5], []),
            ('Closes #2332, closes #1234567890\nRefs #2333', [2332, 1234567890], []),
            ('Closes #5\n\nonly after #6 has landed', [5], []),
        ])
        for keyword in ('close', 'closes', 'closed', 'fix', 'fixes', 'fixed',
                        'resolve', 'resolves', 'resolved'):
            self.check([(f'{keyword} #5', [5], [])])

    def test_text_directly_below_the_top_lines_closes_nothing(self):
        self.check([
            ('Closes #5\nonly after #6 has landed.', [], [5]),
            ('Closes #5\n\nCloses #6\nRefs #7\nby hand', [], [5, 6]),
            ('Closes #5\r\nby hand', [], [5]),
            ('Closes #5\n## What', [], [5]),
        ])

    def test_the_first_other_line_ends_the_reading(self):
        self.check([(before + '\n\nCloses #5', [], [5]) for before in (
            'Text.', '<!-- note -->', '<!--', '```', '- a list', '# Heading', '[label]:', '> quote',
            'Closes #', 'See #4', '\xa0', '\u2028', '\ufeff')])
        self.check([
            ('Closes #4\n\nText.\n\nCloses #5, fixes #6', [4], [5, 6]),
            ('```\nCloses #5\n```', [], [5]),
            ('This closes #5 for good.', [], [5]),
        ])

    def test_a_line_that_is_not_exactly_a_reference_ends_the_reading(self):
        self.check([(line, [], [5]) for line in (
            ' Closes #5', '\tCloses #5', '- Closes #5', '* Closes #5', '1. Closes #5', '> Closes #5',
            '**Closes #5**', '`Closes #5`', 'Closes: #5', 'Closes  #5', 'Closes #5 by hand', 'Closes #5?',
            'Closes #5..', 'Closes #5,', 'Closes #5 .', 'Closes #5 (later)', 'Closes #5, #6',
            'Closes #5. Refs #6', 'Closes #5 <!-- x -->', 'Closes #5\x0b', 'Closes #5\xa0', 'Does not close #5',
            'Refs #6 (closes #5)')])
        self.check([(line + '\n\nText', [], []) for line in (
            '', 'Refs #5', 'Closes PR #5', 'Closes #5a', 'Encloses #5', 'Closes other/repo#5',
            f'Closes https://github.com/{REPO}/issues/5', 'Closes GH-5', 'Closes &#35;5',
            'Closes #\uff15', 'Clo\u017fes #5', 'Closes #12345678901')])
        # Eleven digits are no issue number: not closed, and no shorter number is named.
        self.check([('Closes #12345678901', [], []),
                    ('Closes #12345678901\n\nCloses #5', [], [5]),
                    ('Text.\n\nCloses #2332, closes #1234567890, closes #12345678901', [], [2332, 1234567890])])
        # Not a valid number, but somebody meant something by it.
        self.check([('Closes #007', [], [7]), ('Closes #0', [], [0])])
        # A line that only refers follows the same rule.
        self.check([(line + '\n\nCloses #5', [], [5]) for line in (
            'Refs #6 (later)', '  Refs #6', 'Part of #6 and #7', 'Refs #6, refs #7')])

    def test_the_pull_request_template(self):
        template = (ROOT / '.github/pull_request_template.md').read_text(encoding='utf-8')
        self.check([(template, [], []),
                    (template.replace('Closes #', 'Closes #5', 1), [5], [])])


class FakeGitHub:
    """Answers the calls the script makes and keeps the state of the issues.

    issues: number to issue, or to the status that every call on it gets.
    refuse: (method, number) to the status only that call gets.
    """

    def __init__(self, issues, refuse):
        self.issues = {n: dict(i) if isinstance(i, dict) else i for n, i in issues.items()}
        self.calls, self.tokens = [], set()
        fake = self

        class Handler(BaseHTTPRequestHandler):
            def answer(self):
                body = self.rfile.read(int(self.headers.get('Content-Length') or 0))
                fake.calls.append((self.command, self.path, json.loads(body) if body else None))
                fake.tokens.add(self.headers['Authorization'])
                assert self.path.startswith(ISSUES), self.path
                number = int(self.path[len(ISSUES):].partition('/')[0])
                reply = refuse.get((self.command, number), fake.issues.get(number, 404))
                if isinstance(reply, dict):
                    if self.command == 'PATCH':
                        reply.update(fake.calls[-1][2])
                    self.send_response(200)
                else:
                    self.send_response(reply)
                    if reply == 301:
                        self.send_header('Location', f'{ISSUES}1')
                self.end_headers()
                self.wfile.write(json.dumps(reply).encode())

            do_GET = do_PATCH = do_POST = answer

            def log_message(self, *args):
                pass

        self.server = HTTPServer(('127.0.0.1', 0), Handler)
        threading.Thread(target=self.server.serve_forever, daemon=True).start()

    @property
    def writes(self):
        return [call for call in self.calls if call[0] != 'GET']


def writes_for(*numbers):
    return [write for number in numbers for write in (
        ('POST', f'{ISSUES}{number}/comments',
         {'body': 'Closing this issue: #77 was merged into `release/v0.1.1`.'}),
        ('PATCH', f'{ISSUES}{number}', {'state': 'closed', 'state_reason': 'completed'}))]


class StepTest(unittest.TestCase):
    def run_step(self, body, issues, refuse=None):
        """Run the step as its own process, with the command line GitHub uses."""
        fake = FakeGitHub(issues, refuse or {})
        self.addCleanup(fake.server.server_close)
        self.addCleanup(fake.server.shutdown)
        with tempfile.TemporaryDirectory() as folder:
            script, event = Path(folder, 'step.py'), Path(folder, 'event.json')
            script.write_text(STEP['run'], encoding='utf-8')
            event.write_text(json.dumps({'pull_request': {
                'number': 77, 'body': body, 'base': {'ref': 'release/v0.1.1'}}}), encoding='utf-8')
            done = subprocess.run(
                [str(script) if part == '{0}' else part for part in shlex.split(STEP['shell'])],
                capture_output=True, text=True, timeout=60,
                env={**os.environ, 'GH_TOKEN': 'test-token', 'GITHUB_REPOSITORY': REPO,
                     'GITHUB_EVENT_PATH': str(event),
                     'GITHUB_API_URL': f'http://127.0.0.1:{fake.server.server_port}'})
        return done, fake

    def test_comments_then_closes(self):
        done, fake = self.run_step('Closes #5, closes #6\nPart of #7', {5: OPEN, 6: OPEN, 7: OPEN})
        self.assertEqual(done.returncode, 0, done.stdout + done.stderr)
        self.assertEqual(fake.writes, writes_for(5, 6))
        self.assertEqual(fake.tokens, {'Bearer test-token'})
        self.assertEqual(done.stdout, 'Issues to close: #5, #6\n#5: closed\n#6: closed\n')

    def test_a_long_number_is_used_whole(self):
        done, fake = self.run_step('Closes #2332', {2: OPEN, 23: OPEN, 233: OPEN, 2332: OPEN})
        self.assertEqual(done.returncode, 0, done.stdout + done.stderr)
        self.assertEqual(fake.calls, [
            ('GET', '/repos/elicify-ai/omnipus/issues/2332', None),
            ('POST', '/repos/elicify-ai/omnipus/issues/2332/comments',
             {'body': 'Closing this issue: #77 was merged into `release/v0.1.1`.'}),
            ('PATCH', '/repos/elicify-ai/omnipus/issues/2332',
             {'state': 'closed', 'state_reason': 'completed'})])

    def test_nothing_at_the_top_calls_nothing(self):
        for body in (None, '', 'Part of #5'):
            with self.subTest(body=body):
                done, fake = self.run_step(body, {5: OPEN})
                self.assertEqual((done.returncode, done.stdout), (0, 'Issues to close: none\n'))
                self.assertEqual(fake.calls, [])

    def test_the_warning_holds_numbers_and_nothing_else_from_the_description(self):
        done, fake = self.run_step(
            '::error::a\n\ncloses #5::error::b\nfixes #6%0A::error::c\r::set-output name=x::y\n'
            'closes #7\u2028::error::d $(exit 9) `exit 9` ${{ github.token }}', {})
        self.assertEqual((done.returncode, done.stderr), (0, ''))
        self.assertEqual(done.stdout, f'{WARNING}#5, #6, #7\nIssues to close: none\n')
        self.assertEqual(fake.calls, [])

    def test_leaves_alone_what_is_no_open_issue(self):
        done, fake = self.run_step(
            'Closes #2, closes #3, closes #4, closes #5, closes #6, closes #7',
            {1: OPEN, 2: {'state': 'closed'}, 3: {'state': 'open', 'pull_request': {}},
             5: 301, 6: 410, 7: OPEN})
        self.assertEqual(done.returncode, 0, done.stdout + done.stderr)
        self.assertEqual(fake.writes, writes_for(7))
        self.assertIn('#2: already closed', done.stdout)
        self.assertIn('::warning::#3: is a pull request', done.stdout)
        for number in (4, 5, 6):
            self.assertIn(f'::warning::#{number}: no such issue', done.stdout)

    def test_a_failure_is_red_and_the_next_issue_still_closes(self):
        for method, status, written in (('GET', 500, 0), ('POST', 403, 1), ('POST', 404, 1),
                                        ('PATCH', 403, 2), ('PATCH', 301, 2)):
            with self.subTest(method=method, status=status):
                done, fake = self.run_step('Closes #5\nCloses #6', {5: OPEN, 6: OPEN}, {(method, 5): status})
                self.assertEqual(done.returncode, 1, done.stdout)
                self.assertEqual(fake.writes, writes_for(5)[:written] + writes_for(6))
                self.assertIn('::error::#5: ', done.stdout)
                self.assertIn('Failed: #5', done.stderr)

    def test_more_than_fifty_issues_closes_none_and_is_red(self):
        body = '\n'.join(f'Closes #{n}' for n in range(1, 52))
        done, fake = self.run_step(body, {})
        self.assertEqual((done.returncode, fake.calls), (1, []))
        self.assertIn('::error::51 issues named', done.stdout)
        done, fake = self.run_step(f'{body}\n'.replace('#51', '#50'), {})
        self.assertEqual((done.returncode, len(fake.calls)), (0, 50))

    def test_time_limit_and_pause_between_writes(self):
        events = []
        answer = mock.MagicMock()
        answer.__enter__.return_value.read.return_value = b'{}'

        def fake_open(request, timeout=None):
            events.append((request.method, timeout))
            return answer

        with mock.patch.dict(os.environ, GITHUB_API_URL='http://unused', GITHUB_REPOSITORY=REPO, GH_TOKEN='x'), \
                mock.patch.object(SCRIPT['OPENER'], 'open', fake_open), \
                mock.patch('time.sleep', lambda seconds: events.append(('wait', seconds))):
            for method in ('GET', 'POST', 'PATCH'):
                SCRIPT['call'](method, 5, {})
        self.assertEqual(events, [('GET', 30), ('wait', 1), ('POST', 30), ('wait', 1), ('PATCH', 30)])


class WorkflowTest(unittest.TestCase):
    def test_runs_only_for_merges_into_release_branches_of_this_repository(self):
        self.assertEqual(WORKFLOW['on'],
                         {'pull_request': {'types': ['closed'], 'branches': ['release/**']}})
        self.assertEqual(JOB['if'],
                         'github.event.pull_request.merged == true && '
                         'github.event.pull_request.head.repo.full_name == github.repository')

    def test_token_and_steps_stay_minimal(self):
        self.assertEqual(WORKFLOW['permissions'], {'issues': 'write', 'pull-requests': 'read'})
        self.assertNotIn('permissions', JOB)
        # One step, no checkout, and nothing pasted into the script by GitHub.
        self.assertEqual(len(JOB['steps']), 1)
        self.assertNotIn('uses', STEP)
        self.assertNotIn('${{', STEP['run'])
        self.assertEqual(STEP['shell'], 'python3 -I {0}')
        self.assertEqual(STEP['env'], {'GH_TOKEN': '${{ github.token }}'})


if __name__ == '__main__':
    unittest.main(verbosity=2)
