#!/usr/bin/env python3
"""Tests the script inside .github/workflows/close-linked-issues.yml.

The script is taken from the workflow file, so what is tested is what runs.
The closing part runs as its own process against a local fake of the GitHub
API; no real issue is read or closed.

GitHub's own rendering of every text the script submits here is recorded in
close-linked-issues.rendered.json, so the tests run offline. The script marks
the issue lines with a word that is random in every run; the recordings hold a
fixed one, WORD. After adding or
changing a description, record again and look at the diff (needs `gh`, logged
in; it only calls POST /markdown, about once a second):

    python3 scripts/close-linked-issues.test.py --record
"""
import copy
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
import re
from pathlib import Path
import shlex
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from unittest import mock
from urllib.parse import parse_qs, urlsplit

import yaml

ROOT = Path(__file__).resolve().parent.parent
# BaseLoader keeps the key 'on' a string (YAML 1.1 would read it as a boolean).
WORKFLOW = yaml.load(
    (ROOT / '.github/workflows/close-linked-issues.yml').read_text(encoding='utf-8'),
    Loader=yaml.BaseLoader)
JOB = WORKFLOW['jobs']['close']
SCRIPT = JOB['steps'][0]['run']

# The repository the descriptions are rendered for.
REPO = 'elicify-ai/omnipus'
os.environ.update(GITHUB_SERVER_URL='https://github.com', GITHUB_REPOSITORY=REPO)

FIXTURE = ROOT / 'scripts/close-linked-issues.rendered.json'
RECORD = '--record' in sys.argv
RENDERED = {} if RECORD else json.loads(FIXTURE.read_text(encoding='utf-8'))


# Starts every marker in the recorded texts.
WORD = 'line0123456789abcdefn'


def render(text):
    """Return GitHub's rendering of a text."""
    if RECORD and text not in RENDERED:
        time.sleep(1)
        RENDERED[text] = subprocess.run(
            ['gh', 'api', '-X', 'POST', '/markdown', '--input', '-'], check=True, text=True,
            input=json.dumps({'text': text, 'mode': 'gfm', 'context': REPO}),
            stdout=subprocess.PIPE).stdout
    if text not in RENDERED:
        raise AssertionError(f'no recorded rendering, run with --record: {text!r}')
    return RENDERED[text]


parser = {'__name__': 'parser'}
exec(compile(SCRIPT, 'close-linked-issues.yml', 'exec'), parser)
issues_to_close = parser['issues_to_close']


class RuleTest(unittest.TestCase):
    def check(self, cases):
        for text, expected in cases:
            with self.subTest(text=text):
                self.assertEqual(issues_to_close(text, render, WORD), expected)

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

    def test_code_stays_code_whatever_its_fence_looks_like(self):
        self.check([
            ('```text\n    ```\n\nCloses #5\n\n```', []),
            ('~~~text\n\t~~~\n\nCloses #5\n\n~~~', []),
            ('```text\n\xa0```\n\nCloses #5\n\n```', []),
            ('    ```\n\ntext\n\n```\n\nCloses #5\n\n```', []),
            ('```\n   ```\n\nCloses #5', [5]),
            ('````\n```\n\nCloses #5\n\n````', []),
            ('The literal `\nCloses #5\n` is an example, not an instruction.', []),
            ('Do not use ``example\nCloses #5\nexample`` yet.', []),
        ])

    def test_a_list_item_counts_whole(self):
        self.check([
            ('- Closes #5\n\n  only after #6 lands; do not close this yet.', []),
            ('- Closes #5\n\n  - example only, not a closing instruction', []),
            ('- Closes #5\n\n  ```text\n  only an example, do not close\n  ```', []),
            ('- Closes #5\n\n  > only after #6 lands', []),
            ('- Closes #5\n\n\tonly after #6 lands', []),
            ('- Closes #5\n\n  only after #6 lands\n- Closes #7', [7]),
            ('- Closes #5\n\n- Closes #6', [5, 6]),
            ('- Closes #5\n\n  Part of #6', [5]),
            ('- Closes #5\n* Closes #6', [5, 6]),
            ('- Parent\n  - Closes #5', []),
        ])

    def test_text_a_reader_cannot_see_closes_nothing(self):
        self.check([
            ('<![CDATA[\n\nCloses #5\n\n]]>', []),
            ('<?example\n\nCloses #5\n\n?>', []),
            ('<?\n\nCloses #5\n\n?>', []),
            ('<!DOCTYPE\n\nCloses #5\n>', []),
            ('<!DOCTYPE\n\nCloses #5\n\n>', []),
            ('<script>\n\nCloses #5\n\n</script>', []),
            ('<style>\n\nCloses #5\n\n</style>', []),
            ('[example]: /relative "Closes #5"\n\n[example]', []),
            ('[example]: /relative "a literal\nCloses #5\nnot an instruction"\n\n[example]', []),
            ('<details>\n\n`</details>`\n\nCloses #5\n\n</details>', []),
            # GitHub shows these as ordinary paragraphs.
            ('<iframe>\n\nCloses #5\n\n</iframe>', [5]),
            ('[example]: https://example.invalid/ "\n# Sample only\nCloses #5\n# End sample\n"\n\n[example]', [5]),
            ("[example]: /relative '\n# Sample only\nCloses #5\n# End sample\n'\n\n[example]", [5]),
        ])

    def test_unusual_spaces_and_characters(self):
        self.check([
            ('Closes #5\n\xa0\nonly after #6 lands; do not close yet.', []),
            ('Closes #5\n\x0b\nonly after #6 lands; do not close yet.', []),
            ('Closes #5\n#\xa0only after #6 lands; do not close yet.', []),
            ('Closes #5\n#\tonly after #6 lands', [5]),  # a tab does make a heading
            ('This does not\u2028Closes #5', []),
            ('Closes\xa0#5', []),
            ('Closes\t#5', []),
            ('Closes #\uff15', []),
            ('Clo\u017fes #5', []),
            ('\u200bCloses #5', []),
            ('Closes #5\u200b', []),
            ('Closes #5\t', [5]),
            ('Closes #5\rCloses #6\r', [5, 6]),
            ('- Closes #5\r\n- Closes #6\r\n', [5, 6]),
        ])

    def test_only_plain_issue_lines_count(self):
        self.check([
            ('close #1, closes #2. closed #3, fix #4. fixes #5, fixed #6. resolve #7, resolves #8. resolved #9.',
             [1, 2, 3, 4, 5, 6, 7, 8, 9]),
            ('Closes #5. Refs #6 (closes #7). Part of #8 (fixes #9).', [5]),
            ('Part of #1125 (stays open)\nCloses #5', [5]),
            # Doubt or formatting in the reference next to it.
            ('Closes #5\nRefs #6 and only after it lands', []),
            ('Closes #5\nRefs #6 (~~done~~)', []),
            ('- Closes #5\n\n  ---', []),
            ('Closes #5\n===', []),
            ('Closes #5\n---', []),
            ('Example | Meaning\n--- | ---\nCloses #5', []),
            ('| Example |\n| --- |\n| Closes #5 |', []),
            ('> Literal example, not instructions:\nCloses #5', []),
            ('> [!NOTE]\n> Closes #5', []),
            ('Closes **#5**', []),
            ('Closes #5 @octocat', []),
            ('Closes #5[^1]\n\n[^1]: Not yet.', []),
            ('Closes #5 ![not yet](x.png)', []),
            ('<div>\n\nCloses #5\n\n</div>', []),
            # A number GitHub does not link: the API answers for it later.
            ('Closes #99999', [99999]),
        ])

    def test_a_closing_line_must_be_written_out_in_the_text(self):
        # GitHub renders each of these exactly like "Closes #5".
        self.check([
            ('Closes &#35;5', []),
            ('Closes \\#5', []),
            ('Closes https://github.com/elicify-ai/omnipus/issues/5', []),
            ('<p align="center">Closes #5</p>', []),
            ('+ Closes #5', []),
            ('- Closes #5\n\n  Closes #6', []),
        ])

    def test_a_sample_elsewhere_does_not_make_another_line_count(self):
        # GitHub renders each last paragraph like "Closes #5", but it is not
        # written that way; the line that is written that way closes nothing.
        sample = '```\nCloses #5\n```\n\n'
        self.check([
            (sample + 'Closes &#35;5', []),
            (sample + '  Closes #5', []),
            (sample + 'Closes elicify-ai/omnipus#5', []),
            (sample + 'Closes https://github.com/elicify-ai/omnipus/issues/5', []),
            ('Closes #5 by hand, not by this merge.\n\nCloses &#35;5', []),
            (sample + '<p align="center">Closes #5</p>', []),
            ('- * Closes #5\n\nCloses &#35;5', []),
            (sample + 'Closes #[5](https://github.com/elicify-ai/omnipus/issues/5)', []),
            (sample + '1. Closes #5', []),
            # GitHub does not link this number, so only the text could tell.
            (sample + 'Closes &#35;99999', []),
            # A link target takes no space, so the item's text is the next line.
            ('1. [example]: /relative\nCloses #5', []),
            (sample + 'Closes #5', [5]),
        ])

    def test_a_reference_counts_only_as_plain_text(self):
        self.check([
            ('Closes #5\n  Refs #6', [5]),
            ('- Closes #5\n  Part of #6', [5]),
            ('- Closes #5\n  Closes #6', []),
            ('Closes #5\nRefs #6 (`)\nRefs #7 (`)', []),
            ('Closes #5\nRefs #6 (<!--)', []),
            ('Closes #5\nRefs #6 (*later*)', []),
            ('Closes #5\nRefs elicify-ai/omnipus#6', []),
        ])

    def test_a_marker_written_by_somebody_else_closes_nothing(self):
        other = WORD.replace('0', '1')
        self.check([(f'{other}0\n\n```\nCloses #5\n```', []), (f'{other}0\nCloses #5', [])])

    def test_only_a_bare_marker_counts(self):
        for html, expected in ((f'<p dir="auto">{WORD}0</p>', [5]),
                               (f'<p dir="auto">{WORD}1</p>', []),
                               (f'<p dir="auto">{WORD}0 x</p>', []),
                               (f'<p dir="auto"><a href="/x">{WORD}0</a></p>', []),
                               ('<p dir="auto">Closes <a href="https://github.com/'
                                'elicify-ai/omnipus/issues/5">#5</a></p>', [])):
            with self.subTest(html=html):
                self.assertEqual(issues_to_close('Closes #5', lambda text: html, WORD), expected)

    def test_html_that_is_no_rendered_description_is_an_error(self):
        for html in ('<!DOCTYPE html><html><body><p>Closes #5</p></body></html>',
                     '<p>Closes #5', '<p>Closes #5</li></p>', '</p><p>Closes #5</p>'):
            with self.subTest(html=html), self.assertRaises(ValueError):
                issues_to_close('Closes #5', lambda text: html, WORD)


BOT = {'login': 'github-actions[bot]'}
MERGED = '2026-12-25T10:00:00Z'
AFTER = '2026-12-25T10:00:05Z'
COMMENT = 'Closing this issue: #77 was merged into `release/v0.1.1`.'


class FakeGitHub:
    """Answers the calls the script makes, records the writes and keeps the
    state of the issues, so that a second run sees what the first one did.

    refuse: calls that fail and change nothing; (method, number) means all of
    them, (method, number, 'events') only that list. lost: calls that do their
    work but whose answer never arrives. rendering: replaces the recorded one.
    words: the random word of each submitted text, WORD in all that is kept.
    """

    def __init__(self, issues, refuse=None):
        self.issues = {number: copy.deepcopy(issue) for number, issue in issues.items()}
        self.refuse, self.lost = refuse or {}, set()
        self.comments, self.events, self.rendering, self.words = {}, {}, None, []
        self.writes, self.headers, self.rendered = [], [], []
        fake = self

        class Handler(BaseHTTPRequestHandler):
            def answer(self):
                size = int(self.headers.get('Content-Length') or 0)
                body = json.loads(self.rfile.read(size)) if size else None
                if self.path == '/markdown':
                    word = re.search(r'line[0-9a-f]{16}n(?=[0-9])', body['text'])[0]
                    fake.words.append(word)
                    body['text'] = body['text'].replace(word, WORD)
                    fake.rendered.append(body)
                    status, kind, html = fake.rendering or (
                        200, 'text/html;charset=utf-8', render(body['text']))
                    self.send(status, kind, html.replace(WORD, word))
                    return
                fake.headers.append(dict(self.headers))
                if self.command != 'GET':
                    fake.writes.append((self.command, self.path, body))
                url = urlsplit(self.path)
                prefix = f'/repos/{REPO}/issues/'
                assert url.path.startswith(prefix), self.path
                number, _, rest = url.path[len(prefix):].partition('/')
                number = int(number)
                reply = fake.issues.get(number, 404)
                reply = fake.refuse.get((self.command, number), reply)
                reply = fake.refuse.get((self.command, number, rest), reply)
                if isinstance(reply, dict):
                    status, reply = fake.act(self.command, number, rest, parse_qs(url.query), body)
                else:
                    status, reply = reply, {'message': 'refused'}
                if (self.command, number) in fake.lost:
                    status = 502
                self.send(status, 'application/json; charset=utf-8', json.dumps(reply))

            def send(self, status, kind, text):
                data = text.encode()
                self.send_response(status)
                if status == 301:
                    self.send_header('Location', f'/repos/{REPO}/issues/1')
                self.send_header('Content-Type', kind)
                self.send_header('Content-Length', str(len(data)))
                self.end_headers()
                self.wfile.write(data)

            do_GET = do_PATCH = do_POST = answer

            def log_message(self, *args):
                pass

        self.server = HTTPServer(('127.0.0.1', 0), Handler)
        threading.Thread(target=self.server.serve_forever, daemon=True).start()

    def act(self, command, number, rest, query, body):
        issue, comments = self.issues[number], self.comments.setdefault(number, [])
        events = self.events.setdefault(number, [])
        if command == 'PATCH':
            issue.update(body)
            events.append({'event': 'closed', 'created_at': AFTER})
        elif command == 'POST':
            comments.append({'user': BOT, 'body': body['body'], 'updated_at': AFTER})
            return 201, comments[-1]
        elif rest:
            entries = {'events': events, 'comments': [
                c for c in comments if c['updated_at'] >= query.get('since', [''])[0]]}[rest]
            size, page = int(query['per_page'][0]), int(query['page'][0])
            return 200, entries[size * (page - 1):size * page]
        return 200, issue

    def reopen(self, number, at='2026-12-25T11:00:00Z'):
        """A person reopens the issue."""
        self.issues[number]['state'] = 'open'
        self.events.setdefault(number, []).append({'event': 'reopened', 'created_at': at})

    def stop(self):
        self.server.shutdown()
        self.server.server_close()


OPEN = {'state': 'open'}


class ScriptCase(unittest.TestCase):
    """Runs the script as its own process against the fake."""

    def start_fake(self, issues, refuse=None):
        fake = FakeGitHub(issues, refuse)
        self.addCleanup(fake.stop)
        return fake

    def run_script(self, body, issues, refuse=None):
        fake = self.start_fake(issues, refuse)
        return self.run_against(fake, body), fake

    def run_against(self, fake, body, pull=77):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        script, event = Path(folder.name, 'step.py'), Path(folder.name, 'event.json')
        script.write_text(SCRIPT, encoding='utf-8')
        event.write_text(json.dumps({'pull_request': {
            'number': pull, 'body': body, 'base': {'ref': 'release/v0.1.1'},
            'merged_at': MERGED}}), encoding='utf-8')
        # The same command line GitHub makes of the step's `shell`.
        command = [str(script) if part == '{0}' else part
                   for part in shlex.split(JOB['steps'][0]['shell'])]
        return subprocess.run(
            command, capture_output=True, text=True, timeout=60,
            env={**os.environ, 'GH_TOKEN': 'test-token', 'GITHUB_EVENT_PATH': str(event),
                 'GITHUB_API_URL': f'http://127.0.0.1:{fake.server.server_port}'})

    def writes_for(self, *numbers):
        return [write for number in numbers for write in (
            ('POST', f'/repos/{REPO}/issues/{number}/comments', {'body': COMMENT}),
            ('PATCH', f'/repos/{REPO}/issues/{number}',
             {'state': 'closed', 'state_reason': 'completed'}))]


class ClosingTest(ScriptCase):
    def test_closes_each_issue_once_and_comments(self):
        done, fake = self.run_script('Closes #5\nPart of #6\nCloses #5', {5: OPEN, 6: OPEN})
        self.assertEqual(done.returncode, 0, done.stdout + done.stderr)
        self.assertEqual(fake.writes, self.writes_for(5))
        self.assertEqual({h['Authorization'] for h in fake.headers}, {'Bearer test-token'})
        self.assertEqual(fake.rendered, [
            {'text': f'{WORD}0\n{WORD}1\n{WORD}2', 'mode': 'gfm', 'context': REPO}])

    def test_the_marker_is_new_in_every_run(self):
        fake = self.start_fake({5: OPEN})
        for _ in range(2):
            self.assertEqual(self.run_against(fake, 'Closes #5').returncode, 0)
        self.assertEqual(len(set(fake.words)), 2)

    def test_nothing_to_close_is_green_and_calls_nothing(self):
        for body in (None, '', 'Part of #5'):
            with self.subTest(body=body):
                done, fake = self.run_script(body, {5: OPEN})
                self.assertEqual(done.returncode, 0, done.stderr)
                self.assertIn('Issues to close: none', done.stdout)
                self.assertEqual(fake.headers + fake.rendered, [])

    def test_a_description_that_cannot_be_rendered_closes_nothing_and_is_red(self):
        good = f'<p>{WORD}0</p>'
        for rendering in ((500, 'text/html', good), (403, 'application/json', '{}'),
                          (200, 'application/json', json.dumps(good)),
                          (200, 'text/html', '<!DOCTYPE html>' + good),
                          (200, 'text/html', good + '<p>cut off')):
            with self.subTest(rendering=rendering):
                fake = self.start_fake({5: OPEN})
                fake.rendering = rendering
                done = self.run_against(fake, 'Closes #5')
                self.assertEqual(done.returncode, 1, done.stdout)
                self.assertIn('::error::Could not read the description', done.stdout)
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
        # The comment on #5 says what is true so far; the job is red.
        self.assertEqual(fake.writes, self.writes_for(5, 6))
        self.assertIn('::error::#5', done.stdout)
        self.assertIn('Failed: #5', done.stderr)

    def test_a_read_or_comment_that_fails_is_red_and_does_not_close(self):
        for refuse, status in (({('GET', 5): 403}, OPEN), ({('POST', 5): 403}, OPEN), ({}, 500),
                               ({('GET', 5, 'events'): 403}, OPEN),
                               ({('GET', 5, 'events'): 404}, OPEN),
                               ({('GET', 5, 'comments'): 403}, OPEN)):
            with self.subTest(refuse=refuse, status=status):
                done, fake = self.run_script('Closes #5\nCloses #6', {5: status, 6: OPEN}, refuse=refuse)
                self.assertEqual(done.returncode, 1, done.stdout)
                self.assertIn('::error::#5', done.stdout)
                self.assertNotIn(self.writes_for(5)[1], fake.writes)
                self.assertEqual(fake.issues[6]['state'], 'closed')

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


class RerunTest(ScriptCase):
    """The same merge processed again. Every run uses the state the last one left."""

    def rerun(self, fake, body, pull=77):
        """Run again; return the exit code and what this run wrote."""
        before = len(fake.writes)
        done = self.run_against(fake, body, pull)
        return done.returncode, fake.writes[before:]

    def test_a_finished_run_is_not_repeated(self):
        done, fake = self.run_script('Closes #5', {5: OPEN})
        self.assertEqual((done.returncode, fake.writes), (0, self.writes_for(5)))
        self.assertEqual(self.rerun(fake, 'Closes #5'), (0, []))

    def test_an_issue_reopened_afterwards_stays_open(self):
        _, fake = self.run_script('Closes #5', {5: OPEN})
        fake.reopen(5)
        self.assertEqual(self.rerun(fake, 'Closes #5'), (0, []))
        self.assertEqual(fake.issues[5]['state'], 'open')

    def test_an_issue_reopened_before_a_late_first_run_stays_open(self):
        # In the second of the merge the order is unknown: left open too.
        for at in ('2026-12-25T11:00:00Z', MERGED):
            with self.subTest(at=at):
                fake = self.start_fake({5: OPEN})
                fake.reopen(5, at)
                self.assertEqual(self.rerun(fake, 'Closes #5'), (0, []))

    def test_an_issue_reopened_after_a_failed_comment_stays_open(self):
        fake = self.start_fake({5: OPEN}, refuse={('POST', 5): 500})
        self.assertEqual(self.run_against(fake, 'Closes #5').returncode, 1)
        fake.reopen(5)
        fake.refuse = {}
        self.assertEqual(self.rerun(fake, 'Closes #5'), (0, []))

    def test_an_issue_reopened_after_its_comment_was_deleted_stays_open(self):
        _, fake = self.run_script('Closes #5', {5: OPEN})
        fake.comments[5] = []
        fake.reopen(5)
        self.assertEqual(self.rerun(fake, 'Closes #5'), (0, []))

    def test_a_reopening_before_the_merge_and_other_events_do_not_keep_it_open(self):
        fake = self.start_fake({5: OPEN})
        fake.reopen(5, '2026-12-25T09:59:59Z')
        fake.events[5].append({'event': 'labeled', 'created_at': AFTER})
        self.assertEqual(self.rerun(fake, 'Closes #5'), (0, self.writes_for(5)))

    def test_a_reopening_is_found_behind_many_other_events(self):
        fake = self.start_fake({5: OPEN})
        fake.events[5] = [{'event': 'labeled', 'created_at': AFTER}] * 100
        fake.reopen(5)
        self.assertEqual(self.rerun(fake, 'Closes #5'), (0, []))

    def test_the_own_comment_is_found_behind_many_others(self):
        fake = self.start_fake({5: OPEN}, refuse={('PATCH', 5): 500})
        self.assertEqual(self.run_against(fake, 'Closes #5').returncode, 1)
        other = {'user': {'login': 'someone'}, 'body': 'text', 'updated_at': AFTER}
        fake.comments[5][:0] = [other] * 100
        fake.refuse = {}
        self.assertEqual(self.rerun(fake, 'Closes #5'), (0, self.writes_for(5)[1:]))

    def test_only_the_own_account_and_this_pull_request_count(self):
        for user, body in (({'login': 'someone'}, COMMENT), (None, COMMENT),
                           (BOT, COMMENT.replace('#77', '#7'))):
            with self.subTest(user=user, body=body):
                fake = self.start_fake({5: OPEN})
                fake.comments[5] = [{'user': user, 'body': body, 'updated_at': AFTER}]
                self.assertEqual(self.rerun(fake, 'Closes #5'), (0, self.writes_for(5)))

    def test_a_failed_comment_or_close_is_made_up_for_once(self):
        body = 'Closes #5\nCloses #6'
        for refuse, lost, missing in (({('POST', 5): 500}, set(), self.writes_for(5)),
                                      ({('PATCH', 5): 500}, set(), self.writes_for(5)[1:]),
                                      ({}, {('POST', 5)}, self.writes_for(5)[1:]),
                                      ({}, {('PATCH', 5)}, [])):
            with self.subTest(refuse=refuse, lost=lost):
                fake = self.start_fake({5: OPEN, 6: OPEN}, refuse)
                fake.lost = lost
                self.assertEqual(self.run_against(fake, body).returncode, 1)
                fake.refuse, fake.lost = {}, set()
                self.assertEqual(self.rerun(fake, body), (0, missing))
                self.assertEqual([c['body'] for c in fake.comments[5]], [COMMENT])
                self.assertEqual(self.rerun(fake, body), (0, []))

    def test_an_issue_that_is_already_closed_gets_no_comment(self):
        def closed(by, at):
            return {'state': 'closed', 'closed_by': by, 'closed_at': at}

        cases = {
            'by a person': (closed({'login': 'someone'}, AFTER), []),
            'by a deleted account': (closed(None, AFTER), []),
            'before this merge': (closed(BOT, '2026-12-25T09:59:59Z'), []),
            'by another merge': (closed(BOT, AFTER), [COMMENT.replace('#77', '#78')]),
            'by the same account, nobody knows why': (closed(BOT, AFTER), []),
        }
        for name, (issue, comments) in cases.items():
            with self.subTest(name):
                fake = self.start_fake({5: issue})
                fake.comments[5] = [{'user': BOT, 'body': c, 'updated_at': AFTER} for c in comments]
                self.assertEqual(self.rerun(fake, 'Closes #5'), (0, []))

    def test_no_merge_claims_the_close_of_another(self):
        theirs = COMMENT.replace('#77', '#78')
        for refuse, lost, expected in (({('POST', 5): 500}, set(), [theirs]),
                                       ({}, {('PATCH', 5)}, [COMMENT])):
            with self.subTest(refuse=refuse, lost=lost):
                fake = self.start_fake({5: OPEN}, refuse)
                fake.lost = lost
                self.assertEqual(self.run_against(fake, 'Closes #5').returncode, 1)
                fake.refuse, fake.lost = {}, set()
                for pull in (78, 78, 77):
                    self.assertEqual(self.rerun(fake, 'Closes #5', pull)[0], 0)
                self.assertEqual([c['body'] for c in fake.comments[5]], expected)
                self.assertEqual(fake.issues[5]['state'], 'closed')


class CallTest(unittest.TestCase):
    def test_time_limit_pause_between_writes_and_size(self):
        events, sizes = [], []

        class Answer:
            headers = mock.Mock(get_content_type=lambda: 'application/json')
            read = staticmethod(lambda: b'{}')
            __enter__ = lambda self: self
            __exit__ = lambda *args: None

        def fake_open(request, timeout=None):
            events.append((request.method, timeout))
            sizes.append(len(request.data or b''))
            return Answer()

        with mock.patch.dict(os.environ, GITHUB_API_URL='http://unused', GH_TOKEN='x'), \
                mock.patch.object(parser['OPENER'], 'open', fake_open), \
                mock.patch('time.sleep', lambda seconds: events.append(('wait', seconds))):
            for method in ('GET', 'PATCH', 'POST'):
                # The longest description, in characters of four bytes each.
                parser['call'](method, '/x', None if method == 'GET' else {'text': '\U0001f600' * 65536})
        self.assertEqual(events, [
            ('GET', 30), ('wait', 1), ('PATCH', 30), ('wait', 1), ('POST', 30)])
        self.assertLess(max(sizes), 400_000)


class WorkflowTest(unittest.TestCase):
    def test_the_step_runs_with_isolated_python(self):
        self.assertEqual(JOB['steps'][0]['shell'], 'python3 -I {0}')

    def test_runs_only_for_merges_into_release_branches_of_this_repository(self):
        self.assertEqual(WORKFLOW['on'],
                         {'pull_request': {'types': ['closed'], 'branches': ['release/**']}})
        self.assertEqual(JOB['if'],
                         'github.event.pull_request.merged == true && '
                         'github.event.pull_request.head.repo.full_name == github.repository')

    def test_token_and_steps_stay_minimal(self):
        self.assertEqual(WORKFLOW['permissions'], {
            'issues': 'write', 'pull-requests': 'read', 'contents': 'read'})
        self.assertNotIn('permissions', JOB)
        # One step, no checkout, and nothing pasted into the script by GitHub.
        self.assertEqual(len(JOB['steps']), 1)
        self.assertNotIn('uses', JOB['steps'][0])
        self.assertNotIn('${{', SCRIPT)
        self.assertEqual(JOB['steps'][0]['env'], {'GH_TOKEN': '${{ github.token }}'})


if __name__ == '__main__':
    result = unittest.main(argv=[a for a in sys.argv if a != '--record'], verbosity=2, exit=False).result
    if RECORD:
        FIXTURE.write_text(json.dumps(RENDERED, indent=1, sort_keys=True, ensure_ascii=False) + '\n',
                           encoding='utf-8')
    sys.exit(not result.wasSuccessful())
