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
import subprocess
import sys
import tempfile
import threading
import unittest

import yaml

ROOT = Path(__file__).resolve().parent.parent
# BaseLoader keeps the key 'on' a string (YAML 1.1 would read it as a boolean).
WORKFLOW = yaml.load(
    (ROOT / '.github/workflows/close-linked-issues.yml').read_text(encoding='utf-8'),
    Loader=yaml.BaseLoader)
JOB = WORKFLOW['jobs']['close']
SCRIPT = JOB['steps'][0]['run']

parser = {'__name__': 'parser'}
exec(compile(SCRIPT, 'close-linked-issues.yml', 'exec'), parser)
issues_to_close = parser['issues_to_close']


class RuleTest(unittest.TestCase):
    def check(self, cases):
        for text, expected in cases:
            with self.subTest(text=text):
                self.assertEqual(issues_to_close(text), expected)

    def test_issue_lines_close(self):
        self.check([
            # From real pull requests on the release branch.
            ('Closes #2205', [2205]),
            ('Closes #2213.', [2213]),
            ('Closes #2185, closes #1911', [2185, 1911]),
            ('Closes #2059, closes #2058, closes #2060', [2059, 2058, 2060]),
            ('Closes #2149. Refs #1044 (stays open).', [2149]),
            ('Closes #1666. Closes #1687.', [1666, 1687]),
            # One line per issue.
            ('Part of #1\nCloses #2\nRefs #3\nCloses #4', [2, 4]),
            ('Intro text.\n\nCloses #5\n\nMore text.', [5]),
            ('## Related issue\nCloses #5\n## Next', [5]),
            ('Closes #5\r\nCloses #6\r\n\r\nText', [5, 6]),
            ('Closes #5  ', [5]),
            # Upper and lower case, a colon, the same number twice.
            ('CLOSES #5', [5]),
            ('closes: #5', [5]),
            ('Closes #5\n\nfixes #5, closes #6', [5, 6]),
            # Text around a line that is not part of its paragraph.
            ('<!-- link the issue -->\nCloses #5 <!-- done -->', [5]),
            ('```\ncode\n```\nCloses #5', [5]),
            ('> quote\n\nCloses #5', [5]),
            ('<details>\n\nlog\n\n</details>\n\nCloses #5', [5]),
        ])

    def test_each_list_item_is_judged_on_its_own(self):
        self.check([
            ('- Closes #5', [5]),
            ('* Closes #5', [5]),
            ('- Closes #5\n- Part of #6\n- Closes #7, closes #8', [5, 7, 8]),
            ('Issues:\n- Closes #5\n\nMore text.', [5]),
            ('Closes #5\n- adds a filter', [5]),
            # An unclear item does not block a clear one next to it.
            ('- Closes #5 by hand\n- Closes #6\n- some text', [6]),
            # From a real pull request on the release branch.
            ('- P8: Closes #2149. Refs #1044 (stays open).', []),
            # The rest of an item belongs to it.
            ('- Closes #5\n  after #6 lands', []),
            ('- Closes #5\nafter #6 lands', []),
            ('- Closes #5\n  - after #6 lands', []),
            ('- This does not\n  closes #5', []),
            # No nesting, task boxes, other markers, code or quotes.
            ('- Later:\n  - Closes #5', []),
            ('- Later:\n\n  - Closes #5', []),
            ('- - Closes #5', []),
            ('- [ ] Closes #5', []),
            ('- [x] Closes #5', []),
            ('1. Closes #5', []),
            ('-Closes #5', []),
            ('-     Closes #5', []),
            ('- `Closes #5`', []),
            ('- > Closes #5', []),
            ('> - Closes #5', []),
            ('```\n- Closes #5\n```', []),
            ('<!--\n- Closes #5\n-->', []),
            ('<details>\n\n- Closes #5\n\n</details>', []),
        ])

    def test_every_github_keyword_closes(self):
        for keyword in ('close', 'closes', 'closed', 'fix', 'fixes', 'fixed',
                        'resolve', 'resolves', 'resolved'):
            self.check([(f'{keyword} #5', [5])])

    def test_references_and_mentions_close_nothing(self):
        self.check([
            ('', []),
            ('Part of #5', []),
            ('Refs #5', []),
            ('Refs #5 (closes #6)', []),
            ('#5', []),
            ('See #5 and #6.', []),
            ('Closes nothing', []),
            ('Closes #0', []),
            ('Closes #007', []),
            ('Closes #abc', []),
            ('Closes #5a', []),
            ('Closes #5.1', []),
            ('Closes #99999999999999999999', []),
            ('Encloses #5', []),
            ('Closes PR #5', []),
        ])

    def test_any_other_word_in_the_paragraph_closes_nothing(self):
        self.check([
            # From real pull requests on the release branch.
            ('Closes #2108? No: #2108 is already fixed on release', []),
            ('closes #2061 by hand after #2063 lands', []),
            ('fix #2107 (refs #2079, refs #2032)', []),
            ('Closes #1764 (closed by hand after landing).', []),
            ('Closes #1857, #1882', []),
            # Doubt before, after or around the line.
            ('Closes #5?', []),
            ('Closes #5. Only after #6 lands.', []),
            ('Closes #5, closes #6 by hand', []),
            ('Closes #5\nCloses #6 by hand', []),
            ('Does not close #5', []),
            ('This does not\ncloses #5.', []),
            ('Closes #5\nby hand, after #6 lands', []),
            ('  Closes #5', []),
            ('| Closes #5 |', []),
            ('~~Closes #5~~', []),
        ])

    def test_other_repositories_close_nothing(self):
        self.check([
            ('Closes other/repo#5', []),
            ('Closes elicify-ai/omnipus#5', []),
            ('Closes https://github.com/other/repo/issues/5', []),
            ('Closes [#5](https://github.com/other/repo/issues/5)', []),
            ('Closes GH-5', []),
        ])

    def test_code_quotes_and_hidden_text_close_nothing(self):
        self.check([
            ('`Closes #5`', []),
            ('    Closes #5', []),
            ('\tCloses #5', []),
            ('```\nCloses #5\n```', []),
            ('```\n\nCloses #5\n\n```', []),
            ('~~~text\n\nCloses #5\n\n~~~', []),
            ('````\n```\n\nCloses #5\n\n```\n````', []),
            ('```\n~~~\n\nCloses #5\n\n```', []),
            ('```\n```go\n\nCloses #5\n\n```', []),
            ('```\n\nCloses #5 in a block that never ends\n\nCloses #6', []),
            ('> Closes #5', []),
            ('> quoted\nCloses #5', []),
            ('<!-- Closes #5 -->', []),
            ('<!--\n\nCloses #5\n\n-->', []),
            ('<!-- never ends\n\nCloses #5', []),
            ('<!--\n```\n-->\n\n<!--\n\nCloses #5\n\n-->', []),
            ('<pre>\n\nCloses #5\n\n</pre>', []),
            ('<blockquote>\n\nCloses #5\n\n</blockquote>', []),
            ('<details>\n<details>\n\nx\n\n</details>\n\nCloses #5\n\n</details>', []),
        ])


class FakeGitHub:
    """Answers the three calls the script makes and records the writes."""

    def __init__(self, issues, refuse):
        self.issues, self.refuse = issues, refuse
        self.writes, self.headers = [], []
        fake = self

        class Handler(BaseHTTPRequestHandler):
            def answer(self):
                size = int(self.headers.get('Content-Length') or 0)
                body = json.loads(self.rfile.read(size)) if size else None
                fake.headers.append(dict(self.headers))
                if self.command != 'GET':
                    fake.writes.append((self.command, self.path, body))
                prefix = '/repos/owner/repo/issues/'
                assert self.path.startswith(prefix), self.path
                number, _, rest = self.path[len(prefix):].partition('/')
                reply = fake.issues.get(int(number), 404)
                reply = fake.refuse.get((self.command, int(number)), reply)
                if isinstance(reply, dict):
                    status = 201 if rest else 200
                else:
                    status, reply = reply, {'message': 'refused'}
                data = json.dumps(reply).encode()
                self.send_response(status)
                if status == 301:
                    self.send_header('Location', '/repos/owner/repo/issues/1')
                self.send_header('Content-Length', str(len(data)))
                self.end_headers()
                self.wfile.write(data)

            do_GET = do_PATCH = do_POST = answer

            def log_message(self, *args):
                pass

        self.server = HTTPServer(('127.0.0.1', 0), Handler)
        threading.Thread(target=self.server.serve_forever, daemon=True).start()

    def stop(self):
        self.server.shutdown()
        self.server.server_close()


OPEN = {'state': 'open'}


class ClosingTest(unittest.TestCase):
    def run_script(self, body, issues, refuse=None):
        fake = FakeGitHub(issues, refuse or {})
        self.addCleanup(fake.stop)
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        script, event = Path(folder.name, 'step.py'), Path(folder.name, 'event.json')
        script.write_text(SCRIPT, encoding='utf-8')
        event.write_text(json.dumps({'pull_request': {
            'number': 77, 'body': body, 'base': {'ref': 'release/v0.1.1'}}}), encoding='utf-8')
        done = subprocess.run(
            [sys.executable, '-I', str(script)], capture_output=True, text=True, timeout=60,
            env={**os.environ, 'GH_TOKEN': 'test-token', 'GITHUB_EVENT_PATH': str(event),
                 'GITHUB_REPOSITORY': 'owner/repo',
                 'GITHUB_API_URL': f'http://127.0.0.1:{fake.server.server_port}'})
        return done, fake

    def writes_for(self, *numbers):
        return [write for number in numbers for write in (
            ('PATCH', f'/repos/owner/repo/issues/{number}',
             {'state': 'closed', 'state_reason': 'completed'}),
            ('POST', f'/repos/owner/repo/issues/{number}/comments',
             {'body': 'Closed by the merge of #77 into `release/v0.1.1`.'}))]

    def test_closes_each_issue_once_and_comments(self):
        done, fake = self.run_script('Closes #5\nPart of #6\nCloses #5', {5: OPEN, 6: OPEN})
        self.assertEqual(done.returncode, 0, done.stdout + done.stderr)
        self.assertEqual(fake.writes, self.writes_for(5))
        self.assertEqual({h['Authorization'] for h in fake.headers}, {'Bearer test-token'})

    def test_nothing_to_close_is_green_and_calls_nothing(self):
        for body in (None, '', 'Part of #5'):
            with self.subTest(body=body):
                done, fake = self.run_script(body, {5: OPEN})
                self.assertEqual(done.returncode, 0, done.stderr)
                self.assertIn('Issues to close: none', done.stdout)
                self.assertEqual(fake.headers, [])

    def test_skips_closed_pull_request_missing_moved_and_deleted(self):
        done, fake = self.run_script(
            'Closes #2\nCloses #3\nCloses #4\nCloses #5\nCloses #6\nCloses #7',
            {1: OPEN, 2: {'state': 'closed'}, 3: {'state': 'open', 'pull_request': {}},
             5: 301, 6: 410, 7: OPEN})
        self.assertEqual(done.returncode, 0, done.stdout + done.stderr)
        self.assertEqual(fake.writes, self.writes_for(7))
        self.assertIn('#2: already closed', done.stdout)
        self.assertIn('#3: is a pull request', done.stdout)
        for number in (4, 5, 6):
            self.assertIn(f'#{number}: no such issue', done.stdout)

    def test_one_refused_close_is_red_and_the_next_issue_still_closes(self):
        done, fake = self.run_script('Closes #5\nCloses #6', {5: OPEN, 6: OPEN},
                                     refuse={('PATCH', 5): 403})
        self.assertEqual(done.returncode, 1, done.stdout)
        # No comment on #5: it would claim a close that did not happen.
        self.assertEqual(fake.writes, self.writes_for(5)[:1] + self.writes_for(6))
        self.assertIn('::error::#5', done.stdout)
        self.assertIn('Failed: #5', done.stderr)

    def test_a_read_or_comment_that_fails_is_red(self):
        for refuse, status in (({('GET', 5): 403}, OPEN), ({('POST', 5): 403}, OPEN), ({}, 500)):
            with self.subTest(refuse=refuse, status=status):
                done, _ = self.run_script('Closes #5', {5: status}, refuse=refuse)
                self.assertEqual(done.returncode, 1, done.stdout)
                self.assertIn('::error::#5', done.stdout)

    def test_a_missing_issue_during_the_close_is_red(self):
        # Only the first look may find nothing; a close that finds nothing failed.
        done, _ = self.run_script('Closes #5', {5: OPEN}, refuse={('PATCH', 5): 404})
        self.assertEqual(done.returncode, 1, done.stdout)

    def test_too_many_issues_closes_none_and_is_red(self):
        numbers = range(1, 52)
        done, fake = self.run_script('\n'.join(f'Closes #{n}' for n in numbers),
                                     {n: OPEN for n in numbers})
        self.assertEqual(done.returncode, 1)
        self.assertIn('::error::51 issues named', done.stdout)
        self.assertEqual(fake.headers, [])

    def test_shell_text_in_the_description_is_only_text(self):
        done, fake = self.run_script(
            '$(exit 9)"; `exit 9`\n${{ github.token }}\n::error::x\n\nCloses #5', {5: OPEN})
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertNotIn('::error::', done.stdout)
        self.assertEqual(fake.writes, self.writes_for(5))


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
        self.assertNotIn('uses', JOB['steps'][0])
        self.assertNotIn('${{', SCRIPT)
        self.assertEqual(JOB['steps'][0]['env'], {'GH_TOKEN': '${{ github.token }}'})


if __name__ == '__main__':
    unittest.main(verbosity=2)
