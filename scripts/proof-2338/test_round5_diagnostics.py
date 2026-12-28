#!/usr/bin/env python3
"""Exercise the runner's failure-only outputs through their actual entry points."""

import os
from pathlib import Path
import subprocess
import sys
import unittest
from unittest.mock import patch

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import container_rows

BUILD_LOG = '''#4 [internal] load build definition
#6 [spa-builder 3/5] COPY fixture directory
#7 [go-builder 4/6] RUN fixture private-command-language
#6 DONE 0.1s
#7 ERROR: process "fixture private-command-language" did not complete successfully: exit code: 23
Dockerfile.heavy:49
------
 > [go-builder 4/6] RUN fixture private-command-language:
------
ERROR: failed to solve: process "fixture private-command-language" did not complete successfully: exit code: 23
'''
EMPTY = 'Image build FAIL step=unknown line=unknown exit=unknown\n'

# A deterministic local fake of the browser and page boundary. The actual
# Settings script still performs the checks in its original order.
BROWSER = '''
const Module = require('node:module');
const realLoad = Module._load;
const fault = process.env.TEST_FAULT;
function rejected(step) {
  if (fault === step) throw new Error('do-not-print-fixture-error');
}
const mode = { waitFor: async () => {}, isChecked: async () => fault !== 'mode' };
const page = {
  setDefaultTimeout() {}, goto: async () => {},
  locator(sel) {
    if (sel !== 'p') return { pressSequentially: async () => rejected('sign-in'), waitFor: async () => {} };
    return { filter: ({hasText}) => ({
      waitFor: async () => rejected('sentence'),
      isVisible: async () => fault === 'opposite',
      innerText: async () => 'The kernel sandbox is on. The remainder is not a verdict.'
    }) };
  },
  getByRole(role) {
    if (role === 'heading') return { waitFor: async () => rejected('page') };
    if (role === 'radio') return mode;
    return { click: async () => {} };
  }, waitForURL: async () => {}, waitForLoadState: async () => {},
};
Module._load = function(path, ...args) {
  if (path === 'fixture-playwright') return { chromium: {
    launch: async () => ({ newPage: async () => page, close: async () => {} })
  } };
  return realLoad.call(this, path, ...args);
};
const script = process.argv[1];
process.argv = [process.execPath, script, '12345', 'A'];
require(script);
'''


class Diagnostics(unittest.TestCase):
    def build(self, logs):
        return subprocess.run([sys.executable, '-BI', str(HERE / 'build_failure.py')],
                              input=logs, capture_output=True, text=True, timeout=10)

    def test_build_failure_prints_only_checked_fields_for_the_failed_step(self):
        expect = 'Image build FAIL step=[go-builder 4/6] RUN line=49 exit=23\n'
        for log in (BUILD_LOG, BUILD_LOG.replace('Dockerfile.heavy:', 'Dockerfile.heavy.before:')):
            with self.subTest(control_image='.before:' in log):
                observed = self.build(log)
                self.assertEqual(observed.stdout, expect)
                self.assertEqual((observed.returncode, observed.stderr), (0, ''))

    def test_build_failure_refuses_ambiguous_or_unqualified_metadata(self):
        for logs, expect in (
            ('private fixture message\n', EMPTY),
            ('#7 0.1 [go-builder 4/6] RUN private fixture output\n#7 0.2 Dockerfile.heavy:49\n', EMPTY),
            (BUILD_LOG.replace('#7 ERROR:', '#9 ERROR:'), EMPTY),
            (BUILD_LOG.replace('Dockerfile.heavy:49', 'Dockerfile.heavy:49\nDockerfile.heavy:51'),
             'Image build FAIL step=[go-builder 4/6] RUN line=unknown exit=23\n'),
            (BUILD_LOG.replace('exit code: 23', 'exit code: 901'),
             'Image build FAIL step=[go-builder 4/6] RUN line=49 exit=unknown\n'),
            (BUILD_LOG.replace('[go-builder 4/6] RUN', '[private-key 4/6] PRINTSECRET'), EMPTY),
        ):
            with self.subTest(logs=logs):
                observed = self.build(logs)
                self.assertEqual(observed.stdout, expect)
                self.assertEqual((observed.returncode, observed.stderr), (0, ''))

    def test_settings_failure_returns_only_the_step_and_nonzero(self):
        for fault in ('sign-in', 'page', 'mode', 'sentence', 'opposite', ''):
            with self.subTest(fault=fault):
                observed = subprocess.run(['node', '-e', BROWSER, str(HERE / 'settings2338.cjs')],
                                          env={**os.environ, 'PROOF_PLAYWRIGHT': 'fixture-playwright', 'TEST_FAULT': fault},
                                          capture_output=True, text=True, timeout=20)
                expected = (1, f'step={fault}\n', '') if fault else (0, 'The kernel sandbox is on.\n', '')
                self.assertEqual((observed.returncode, observed.stdout, observed.stderr), expected)

    def test_settings_caller_only_repeats_a_fixed_failure_step(self):
        for stdout, line in (('step=mode\n', 'CASE A initial-settings step=mode'),
                             ('step=mode extra payload\n', None), ('step=unexpected\n', None)):
            with self.subTest(stdout=stdout), patch.dict(os.environ, {'PROOF_NODE': 'node'}), \
                 patch.object(container_rows.subprocess, 'run',
                              return_value=subprocess.CompletedProcess([], 1, stdout, 'private fixture')), \
                 patch.object(container_rows.driver, 'out') as out:
                self.assertIs(container_rows.check_settings('A', 12345), False)
                if line:
                    out.assert_called_once_with(line)
                else:
                    out.assert_not_called()


if __name__ == '__main__':
    unittest.main()
