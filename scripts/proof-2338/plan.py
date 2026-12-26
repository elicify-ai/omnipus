# Reads the proof's commit list and prints GitHub Actions outputs:
#
#   commits.txt     one "label full-sha" pair per line; blank lines and
#                   #-comments allowed; at most 4 commits; duplicate labels
#                   or SHAs are refused
#
# (Adapted from scripts/proof-2292/plan.py, branch teama/2292-docker-proof;
# the real-model switch is gone — the #2338 proof runs the scripted model
# stand-in only, no key.)
#
# Outputs (KEY=VALUE lines on stdout, for "$GITHUB_OUTPUT"):
#   matrix       a strategy matrix {"include": [{"label", "sha"}, ...]}
#   has_commits  true/false

import json
import re
import sys
from pathlib import Path

MAX_COMMITS = 4
SHA_PATTERN = re.compile(r"[0-9a-fA-F]{40}")


def die(message):
    print(f"plan.py: {message}", file=sys.stderr)
    sys.exit(2)


def main():
    if len(sys.argv) != 2:
        die("usage: plan.py <proof-script-dir>")
    base = Path(sys.argv[1])

    commits_file = base / "commits.txt"
    if not commits_file.is_file():
        die(f"missing input file: {commits_file}")
    commits = []
    seen_labels = set()
    seen_shas = set()
    for line_no, raw in enumerate(commits_file.read_text(encoding="utf-8").splitlines(), start=1):
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        parts = line.split()
        if len(parts) != 2:
            die(f"commits.txt line {line_no} is not 'label sha': {raw!r}")
        label, sha = parts
        if not SHA_PATTERN.fullmatch(sha):
            die(f"commits.txt line {line_no}: {sha!r} is not a full 40-character SHA")
        if label in seen_labels:
            die(f"commits.txt line {line_no}: duplicate label {label!r}")
        if sha.lower() in seen_shas:
            die(f"commits.txt line {line_no}: duplicate SHA {sha!r}")
        seen_labels.add(label)
        seen_shas.add(sha.lower())
        commits.append({"label": label, "sha": sha.lower()})
        if len(commits) > MAX_COMMITS:
            die(f"commits.txt lists more than {MAX_COMMITS} commits")

    changed_file = base / "changed-sha.txt"
    changed = ""
    if changed_file.is_file():
        changed_text = ""
        for raw in changed_file.read_text(encoding="utf-8").splitlines():
            line = raw.strip()
            if line and not line.startswith("#"):
                changed_text = line
                break
        if changed_text and changed_text != "pending":
            if not SHA_PATTERN.fullmatch(changed_text):
                die("changed-sha.txt is not a full 40-character SHA or pending")
            changed = changed_text.lower()
            if changed in seen_shas:
                die("changed-sha.txt repeats a SHA already listed")
            if "changed" in seen_labels:
                die("changed-sha.txt repeats the label changed")
            commits.append({"label": "changed", "sha": changed})
            if len(commits) > MAX_COMMITS:
                die(f"commits.txt lists more than {MAX_COMMITS} commits")
    print(f"matrix={json.dumps({'include': commits})}")
    print(f"has_commits={'true' if commits else 'false'}")
    print(f"changed={changed or 'prepared'}")


if __name__ == "__main__":
    main()
