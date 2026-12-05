# P8 fixtures

`documents/` is a tiny fake `documents` release component for unit tests (P8 design section 7,
"Fixture for WP-1 tests"). It has the agreed layout and a manifest the
component resolver accepts, but no real Python:

| Path in `documents/` | What it is |
|---|---|
| `manifest.json` | component manifest (`component: "documents"`, `trust: "packaged"`, `executable: "bin/python3"`), every regular file fingerprinted |
| `bin/python3` | a shell stub that prints an error and exits 97 |
| `bin/python` | a relative link to `python3`, inside the root |

Regenerate the manifest after changing a file:

    python3 scripts/office-pack/documents-manifest.py tests/p8/fixtures/documents p8-fixture linux_amd64

Copy the folder into a temporary directory before a test changes it: the
fixture is shared and checked in.

The repository's `.gitignore` ignores every `bin/` folder, so a changed stub
must be added with `git add -f`.
