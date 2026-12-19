#!/usr/bin/env python3
"""One-time clean-up for issue #1931: clear legacy session-kind labels.

Older builds stored a session's KIND in its stored place (`channel`): Main
chats got "main", scheduled chats "scheduled", verifier chats "verifier",
engine task chats "system" and old heartbeat chats "heartbeat". The new build
stores an empty place for those sessions and reads `type` for the kind. This
script clears exactly those five labels, once, on an instance's stored data.
The product never calls it and has no upgrade logic of its own.

Usage (Python 3.8 or newer, standard library only):

    python3 -I scripts/oneoff-1931-clear-session-kind-labels.py --home <home>
    python3 -I scripts/oneoff-1931-clear-session-kind-labels.py --home <home> \\
        --apply --backup-dir <new empty folder outside <home>/sessions>

<home> is the instance's Omnipus home; the script scans every
<home>/sessions/<id>/meta.json one level deep, in ascending <id> order. A file
is changed only when it is a JSON object whose `type` is not "channel" and
whose `channel` is exactly one of: main, scheduled, verifier, system,
heartbeat. Only `channel` changes (to ""); every other key, value and the key
order stay. Connector conversations (type "channel") are never touched.

Without --apply it is a dry run and writes nothing. With --apply it first
copies every file it will change to <backup-dir>/sessions/<id>/meta.json
(same bytes, same mode), then writes <backup-dir>/manifest.txt LAST. Only a
backup folder holding manifest.txt is complete; never restore from one
without it. Then each file is rewritten atomically (temporary file in the same
folder, then rename), indented with two spaces, UTF-8, ending in a newline.

Exit codes:
    0  done, no unparseable file
    1  done, but at least one meta.json could not be processed and was left
       untouched, listed by session id: unparseable, not a regular file (a
       symlinked meta.json or session folder is refused, never followed), or
       not re-encodable
    2  refused, no session identity file changed (bad arguments, missing home
       or sessions folder, --apply not run as the owner of <home> or root,
       backup folder not empty, backup copy failed; after
       a failed backup copy an incomplete folder without manifest.txt may
       remain: use a new empty folder next time)
    3  --apply failed part-way (see "If --apply exits 3" below)

RUNBOOK (live Mac instance; Fly test gateway too if <home>/sessions holds any
session, otherwise record "no data")

  Rollout order (FR-026). Run as the instance user (the user that owns <home>
  and runs the instance); --apply refuses any other non-root user, and rewritten
  files and backups keep their original owner and mode. Never run this script
  while the instance runs: a running build writes its in-memory value back on
  its next save.
    1. Stop the instance.
    2. Dry run; save the output.
    3. --apply with a NEW backup folder outside <home>/sessions; save output.
    4. Dry run again; save the output.
    5. Install the new build, ONLY if step 4 reports 0 "would change" AND
       exits 0. A zero change count alone is never enough.
    6. Start the instance.
  Exit 1 at step 2, 3 or 4 (an unparseable identity file) is NOT permission
  to start: the instance cannot boot with that file on either build. Stop,
  copy the file aside unchanged, record the session ids in the run note and
  tell the chief; the chief decides with the data owner how it is repaired or
  removed (this script never edits or deletes it). Then run step 4 again and
  continue only on 0 "would change" and exit 0. Exit 2 at any step, exit 3, or
  any other step-4 result: stop, do not start the new build.

  Offline recovery (FR-027), ONLY while no build has run since the script
  (between steps 3 and 6, or after an exit 3 you decide not to finish):
    cp -Rp <backup-dir>/sessions/. <home>/sessions/
  using the FIRST COMPLETE backup folder of this rollout (the first one that
  holds manifest.txt); then install or keep the previous build and start.
  Every file the script changed is then byte-identical to before.

  Rollback after the new build has run (FR-029): stop the instance, install
  the previous build, start. Restore NO backup and put no label back: the
  previous build routes an empty place to the web chat, and restoring whole
  identity files would lose later changes (title, model, effort, owner, ...)
  and could bring back deleted sessions. Rolling forward again repeats the
  rollout order above.

  If --apply exits 3 (FR-030): a rewrite failed after every backup was made.
  The script stopped at that file and printed the changed ids, the failed id
  with its cause and how many were not attempted; that file and every later
  one are unchanged and the backup folder is kept. Do not start the instance:
  fix the cause, then re-run --apply with a new empty backup folder (files
  already changed are not selected again; keep both backup folders). To
  abandon instead, use the offline recovery above with the FIRST complete
  backup folder, which holds the original of every selected file.
"""
import argparse
import json
import os
import stat
import sys
import re
import tempfile

LEGACY_LABELS = ("main", "scheduled", "verifier", "system", "heartbeat")
_LONE_SURROGATE = re.compile("[\ud800-\udfff]")

EXIT_DONE = 0
EXIT_UNPARSEABLE = 1
EXIT_REFUSED = 2
EXIT_PARTIAL = 3


class Refusal(Exception):
    """A refusal before any session identity file changed (exit 2)."""


class _Parser(argparse.ArgumentParser):
    def error(self, message):
        raise Refusal(message)


def _parse_args(argv):
    parser = _Parser(
        prog="oneoff-1931-clear-session-kind-labels.py",
        description="Clear legacy session-kind labels once (#1931). Dry run unless --apply.")
    parser.add_argument("--home", required=True, help="the instance's Omnipus home")
    parser.add_argument("--apply", action="store_true", help="change files (default: dry run)")
    parser.add_argument("--backup-dir", help="new empty folder outside <home>/sessions (required with --apply)")
    args = parser.parse_args(argv)
    if args.apply and not args.backup_dir:
        raise Refusal("--apply needs --backup-dir <new empty folder>")
    if args.backup_dir and not args.apply:
        raise Refusal("--backup-dir is only used with --apply")
    return args


def _byte_order(name):
    return os.fsencode(name)


def _scan(sessions_dir):
    """Classify every <sessions>/<name>/meta.json in ascending byte order."""
    report = {"scanned": 0, "connector": 0, "selected": [], "unparseable": []}
    for name in sorted(os.listdir(sessions_dir), key=_byte_order):
        session_dir = os.path.join(sessions_dir, name)
        if not os.path.isdir(session_dir):
            continue  # a plain file under sessions/ is not a session
        path = os.path.join(session_dir, "meta.json")
        if not os.path.lexists(path):
            continue  # a folder without meta.json is not a session
        report["scanned"] += 1
        if os.path.islink(session_dir) or not stat.S_ISREG(os.lstat(path).st_mode):
            # A symlinked session folder or meta.json (or anything that is not a
            # regular file) is never followed or replaced: listed, untouched.
            report["unparseable"].append((name, "not a regular file (symlinks are refused)"))
            continue
        try:
            with open(path, "rb") as handle:
                raw = handle.read()
            data = json.loads(raw.decode("utf-8"))
        except (OSError, UnicodeDecodeError, ValueError) as exc:
            report["unparseable"].append((name, str(exc)))
            continue
        if not isinstance(data, dict):
            report["unparseable"].append((name, "not a JSON object"))
            continue
        if data.get("type") == "channel":
            report["connector"] += 1
            continue
        label = data.get("channel")
        if isinstance(label, str) and label in LEGACY_LABELS:
            data["channel"] = ""
            try:
                encoded = _encode(data)
            except Exception as exc:  # never fail later, after the backup
                report["unparseable"].append((name, "cannot be rewritten: %s" % exc))
                continue
            report["selected"].append((name, label, path, encoded))
    return report


def _escape_lone_surrogate(match):
    return "\\u%04x" % ord(match.group(0))


def _encode(data):
    """The new identity file: two-space indent, UTF-8, trailing newline. A lone
    surrogate (valid JSON as a \\uXXXX escape, but not encodable as UTF-8) is
    written back as the same escape, so its value is unchanged. Only string
    contents can hold one, so the substitution never touches JSON syntax."""
    text = json.dumps(data, ensure_ascii=False, indent=2) + "\n"
    return _LONE_SURROGATE.sub(_escape_lone_surrogate, text).encode("utf-8")


def _print_summary(report, apply):
    verb = "changed" if apply else "would change"
    print("Session-kind label clean-up (#1931): %s" % ("APPLY" if apply else "dry run, nothing written"))
    print("  scanned: %d" % report["scanned"])
    print("  connector sessions skipped: %d" % report["connector"])
    for label in LEGACY_LABELS:
        count = sum(1 for _, old, _, _ in report["selected"] if old == label)
        print("  %s %s: %d" % (verb, label, count))
    print("  %s total: %d" % (verb, len(report["selected"])))
    print("  unparseable: %d" % len(report["unparseable"]))
    for name, cause in report["unparseable"]:
        print("    unparseable session %s (left untouched): %s" % (name, cause))


def _check_backup_dir(backup_dir, sessions_dir):
    real_backup = os.path.realpath(backup_dir)
    real_sessions = os.path.realpath(sessions_dir)
    if real_backup == real_sessions or real_backup.startswith(real_sessions + os.sep):
        raise Refusal("the backup folder must be outside %s" % sessions_dir)
    if os.path.lexists(backup_dir):
        if not os.path.isdir(backup_dir):
            raise Refusal("backup folder %s exists and is not a folder" % backup_dir)
        if os.listdir(backup_dir):
            raise Refusal("backup folder %s is not empty: use a new empty folder" % backup_dir)


def _copy_mode(target, source):
    """Give target the mode of source and, when it differs, its owner. A failed
    owner change is an error, never a silent owner change."""
    info = os.stat(source)
    os.chmod(target, stat.S_IMODE(info.st_mode))
    _copy_owner(target, info)


def _copy_owner(target, info):
    current = os.lstat(target)
    if (current.st_uid, current.st_gid) != (info.st_uid, info.st_gid):
        os.chown(target, info.st_uid, info.st_gid)


def _check_owner(home):
    """--apply runs as the instance user (the owner of <home>), or as root, which
    keeps every owner. Anyone else would leave rewritten files owned by the
    wrong user."""
    euid = os.geteuid()
    owner = os.stat(home).st_uid
    if euid != 0 and euid != owner:
        raise Refusal("run --apply as the instance user (uid %d owns %s; you are uid %d)" % (owner, home, euid))


def _backup(selected, sessions_dir, backup_dir):
    """Copy every selected file (bytes and mode), then write manifest.txt LAST.
    Backup folders take the live folders' modes (set after their contents are
    written), so a restore by copy leaves every live mode as it was."""
    if not os.path.isdir(backup_dir):
        os.mkdir(backup_dir, 0o700)
    backup_sessions = os.path.join(backup_dir, "sessions")
    os.mkdir(backup_sessions, 0o700)
    for name, _, path, _ in selected:
        target_dir = os.path.join(backup_sessions, name)
        os.mkdir(target_dir, 0o700)
        with open(path, "rb") as handle:
            raw = handle.read()
        target = os.path.join(target_dir, "meta.json")
        with open(target, "xb") as handle:
            handle.write(raw)
            handle.flush()
            os.fsync(handle.fileno())
        _copy_mode(target, path)
        _copy_mode(target_dir, os.path.dirname(path))
    _copy_mode(backup_sessions, sessions_dir)
    lines = ["# #1931 complete backup set: session id <TAB> old channel label"]
    lines.extend("%s\t%s" % (name, label) for name, label, _, _ in selected)
    with open(os.path.join(backup_dir, "manifest.txt"), "x", encoding="utf-8") as handle:
        handle.write("\n".join(lines) + "\n")
        handle.flush()
        os.fsync(handle.fileno())


def _rewrite(path, encoded):
    """Atomically write the encoded file (temp file in the same folder, the
    original mode and owner, then rename). The temp file is removed on any
    failure."""
    info = os.stat(path)
    fd, tmp = tempfile.mkstemp(prefix=".meta.json.1931-", dir=os.path.dirname(path))
    try:
        with os.fdopen(fd, "wb") as handle:
            handle.write(encoded)
            handle.flush()
            os.fsync(handle.fileno())
        os.chmod(tmp, stat.S_IMODE(info.st_mode))
        _copy_owner(tmp, info)
        os.replace(tmp, path)
    except BaseException:
        if os.path.lexists(tmp):
            os.unlink(tmp)
        raise


def main(argv):
    try:
        args = _parse_args(argv)
        home = args.home
        sessions_dir = os.path.join(home, "sessions")
        if not os.path.isdir(home):
            raise Refusal("home %s does not exist" % home)
        if not os.path.isdir(sessions_dir):
            raise Refusal("%s does not exist" % sessions_dir)
        if args.apply:
            _check_owner(home)
            _check_backup_dir(args.backup_dir, sessions_dir)
        report = _scan(sessions_dir)
    except Refusal as exc:
        print("REFUSED (nothing written): %s" % exc, file=sys.stderr)
        return EXIT_REFUSED
    except OSError as exc:
        print("REFUSED (nothing written): %s" % exc, file=sys.stderr)
        return EXIT_REFUSED

    selected = report["selected"]
    if args.apply and selected:
        try:
            _backup(selected, sessions_dir, args.backup_dir)
        except OSError as exc:
            print("REFUSED: the backup failed, no session identity file was changed: %s" % exc,
                  file=sys.stderr)
            print("The backup folder %s is incomplete (no manifest.txt): never restore from it; "
                  "use a new empty folder for the next attempt." % args.backup_dir, file=sys.stderr)
            return EXIT_REFUSED
        changed = []
        for index, (name, _, path, encoded) in enumerate(selected):
            try:
                _rewrite(path, encoded)
            except Exception as exc:  # any failure after the backup takes the exit-3 path
                _print_summary(dict(report, selected=[s for s in selected if s[0] in changed]), True)
                print("APPLY FAILED PART-WAY.")
                print("  changed: %s" % (", ".join(changed) if changed else "none"))
                print("  failed: %s: %s" % (name, exc))
                print("  not attempted: %d" % (len(selected) - index - 1))
                print("  backup kept (complete, holds manifest.txt): %s" % args.backup_dir)
                print("Do not start the instance: fix the cause, then re-run --apply "
                      "with a new empty backup folder")
                return EXIT_PARTIAL
            changed.append(name)
        print("Backup (complete, holds manifest.txt): %s" % args.backup_dir)

    _print_summary(report, args.apply)
    return EXIT_UNPARSEABLE if report["unparseable"] else EXIT_DONE


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
