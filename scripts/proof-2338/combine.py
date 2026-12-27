"""One result line per job and side, and the combined verdict over all of them.

Seven jobs run the proof, each once for "today" (the release without the
change) and once for "changed". The today side is a comparison: its red rows
are printed and do not decide. The verdict is red when a job or a row is
missing, when a row was judged on one side only, and for every red row on the
changed side, a red control (sandbox off) included. A missing piece is named.
"""

import re

LABELS = ("today", "changed")
LANES = {
    "release-enforce": "release",
    "release-default": "release",
    "openat2": "release",
    "heavy-enforce": "heavy",
    "heavy-default": "heavy",
    "heavy-extra": "heavy",
    "ports": "release",
}
# The changed image starts in enforce, so its enforce job already is the
# image-default run. Its default job says so instead of repeating the rows.
COVERED_BY = {"release-default": "release-enforce", "heavy-default": "heavy-enforce"}

FAILED = "failed"
CONTROL_RED = "control-red"
RECORDED = "recorded"
NOT_JUDGED = "not-judged"
JUDGED = "judged"
RED = (FAILED, CONTROL_RED)

_GIT_AND_TEMP = ("git-own-workdir", "git-own-workdir-chain", "tmp-direct", "tmp-mktemp")
# The smallest set that must be judged. The hosted run passes the complete
# table (run.py expected_rows) instead. A normal temp file (tmp-mktemp) is
# here because the refusal of a direct write alone proves nothing.
CORE_ROWS = {
    "release-enforce": {name: False for name in _GIT_AND_TEMP + ("remove-time",)},
    "release-default": {name: False for name in _GIT_AND_TEMP},
    "openat2": {"openat2": False},
    "ports": {"port-blocked": False},
    "heavy-enforce": {name: False for name in _GIT_AND_TEMP},
    "heavy-default": {name: False for name in _GIT_AND_TEMP},
    "heavy-extra": {name: False for name in ("mcp-npx-start", "mcp-npx-answer", "dev-server")},
}


def format_result(image, label, sha, passed, failed, not_judged, judged,
                  void=False, off_red=0, rows=None, role="", covered_by=""):
    """One result line. rows is (name, state) in run order: state is False for
    judged and green, True for not judged, or one of the state words. Each name
    is written with the image it ran in, so the line names every row's image."""
    which = "changed" if label == "changed" else "release"
    parts = [f"RESULT image={image} set={which} label={label} sha={sha} "
             f"passed={passed} failed={failed} not_judged={not_judged} "
             f"off_red={off_red} "
             f"judged_git={'yes' if 'git' in judged else 'no'} "
             f"judged_npm={'yes' if 'npm' in judged else 'no'} "
             f"judged_python={'yes' if 'python' in judged else 'no'}"]
    if rows:
        named = []
        for name, state in rows:
            token = f"{name}@{image}"
            if state:
                token += ":" + (NOT_JUDGED if state is True else state)
            named.append(token)
        parts.append(" rows=" + ",".join(named))
    if role:
        parts.append(f" role={role}")
    if covered_by:
        parts.append(f" covered_by={covered_by}")
    if void:
        parts.append(" void=yes")
    return "".join(parts)


def parse_result_line(line):
    if not line or not line.startswith("RESULT "):
        return None
    fields = {}
    for token in line.split():
        if "=" not in token:
            continue
        key, value = token.split("=", 1)
        if key in fields:
            return None
        fields[key] = value
    if "failed" not in fields or "image" not in fields:
        return None
    return fields


def _row_states(fields):
    """Row name to state, or None when the list cannot be trusted."""
    states = {}
    for token in filter(None, (fields.get("rows") or "").split(",")):
        name, at, rest = token.partition("@")
        image, _colon, state = rest.partition(":")
        if (not at or image != fields["image"] or name in states
                or state not in ("", NOT_JUDGED, RECORDED, *RED)):
            return None
        states[name] = state or JUDGED
    return states


def _kind(state):
    return JUDGED if state in RED else state


class _Review:
    def __init__(self, required, pins):
        self.required = required
        self.pins = pins
        self.reasons = []
        self.lines = []
        self.rows = {}
        self.fields = {}

    def red(self, reason, **where):
        self.reasons.append(reason)
        self.lines.append("combined-red reason=" + reason
                          + "".join(f" {key}={value}" for key, value in where.items()))

    def read(self, lane, label, line):
        """Accept a line only for the job and the side it names itself."""
        if not line:
            return self.red("job-result-missing", job=lane, label=label)
        fields = parse_result_line(line)
        states = _row_states(fields) if fields else None
        counts = ([fields.get(key, "") for key in ("passed", "failed", "not_judged", "off_red")]
                  if fields else [])
        if states is None or not all(re.fullmatch(r"\d+", value) for value in counts):
            return self.red("job-result-unreadable", job=lane, label=label)
        wrong = [key for key, want in (("role", lane), ("label", label), ("image", LANES[lane]))
                 if fields.get(key) != want]
        if wrong:
            return self.red("result-of-another-job", job=lane, label=label, differs="+".join(wrong))
        if self.pins.setdefault(label, fields.get("sha")) != fields.get("sha"):
            return self.red("wrong-commit", job=lane, label=label)
        if fields.get("void") == "yes":
            return self.red("job-void", job=lane, label=label)
        covered = (label == "changed" and lane in COVERED_BY
                   and fields.get("covered_by") == COVERED_BY[lane]
                   and fields["failed"] == fields["off_red"] == "0")
        if not states and not covered:
            return self.red("job-without-rows", job=lane, label=label)
        self.fields[lane, label] = fields
        if states:
            self.rows[lane, label] = states
        return None

    def check_required(self, lane, label, states):
        for name, gap_allowed in self.required[lane].items():
            state = states.get(name)
            if state is None:
                self.red("row-missing", job=lane, label=label, row=name)
            elif state in (NOT_JUDGED, RECORDED) and not gap_allowed:
                self.red("row-not-judged", job=lane, label=label, row=name)

    def check_changed_reds(self, lane, states, today_states):
        fields = self.fields[lane, "changed"]
        reds = [name for name, state in states.items() if state in RED]
        for name in reds:
            before = (today_states or {}).get(name)
            today = "red" if before in RED else ("green" if before == JUDGED else "unknown")
            reason = "changed-control-red" if states[name] == CONTROL_RED else "changed-row-red"
            self.red(reason, job=lane, row=name, today=today)
        # Counts and names come from the same run. If the counts say more
        # than the names, a red would otherwise pass without a name.
        counted = int(fields["failed"]) + int(fields["off_red"])
        if counted != len(reds):
            self.red("changed-red-without-a-name", job=lane, counted=counted, named=len(reds))

    def print_today_reds(self, lane, states):
        reds = [name for name, state in states.items() if state in RED]
        for name in reds:
            self.lines.append(f"combined-comparison job={lane} label=today row={name} result=red")
        fields = self.fields[lane, "today"]
        unnamed = int(fields["failed"]) + int(fields["off_red"]) - len(reds)
        if unnamed:
            self.lines.append(f"combined-comparison job={lane} label=today unnamed_red={unnamed}")

    def compare(self, lane):
        today = self.rows.get((lane, "today"))
        changed = self.rows.get((lane, "changed"))
        covered = changed is None and (lane, "changed") in self.fields
        if covered:
            changed = self.rows.get((COVERED_BY[lane], "changed"))
        if today is not None:
            self.check_required(lane, "today", today)
            self.print_today_reds(lane, today)
        if changed is not None:
            self.check_required(lane, "changed", changed)
            if not covered:
                self.check_changed_reds(lane, changed, today)
        if today is None or changed is None:
            return
        for name in sorted(set(today) | set(changed)):
            # A covering job may run more rows than the job it stands in for.
            if name not in today and covered:
                continue
            if name in today and name in changed:
                if _kind(today[name]) != _kind(changed[name]):
                    self.red("row-judged-on-one-side-only", job=lane, row=name)
            elif name not in self.required[lane]:  # a required one is already named
                self.red("row-on-one-side-only", job=lane, row=name,
                         missing="changed" if name in today else "today")


def review(results, required=None, pins=None):
    """results is (job, label, line) for each expected job and side. Returns
    (ok, reason, printed lines); reason is the first red's word."""
    look = _Review(required or CORE_ROWS, dict(pins or {}))
    given = {}
    for lane, label, line in results:
        if lane not in LANES or label not in LABELS:
            look.red("job-unknown")
        elif (lane, label) in given:
            look.red("job-result-twice", job=lane, label=label)
        else:
            given[lane, label] = line
    for lane in LANES:
        for label in LABELS:
            look.read(lane, label, given.get((lane, label), ""))
    for lane in LANES:
        look.compare(lane)
    for tool in ("git", "npm", "python"):
        if not any(fields.get("judged_" + tool) == "yes"
                   for (_lane, label), fields in look.fields.items() if label == "changed"):
            look.red("tool-row-not-judged", label="changed", tool=tool)
    return not look.reasons, (look.reasons[0] if look.reasons else "ok"), look.lines


def combine_verdict(lines, required=None, pins=None):
    """The verdict over bare result lines; each line names its own job."""
    results = []
    for line in lines:
        fields = parse_result_line(line)
        if fields is None:
            return False, "job-result-unreadable"
        results.append((fields.get("role"), fields.get("label"), line))
    return review(results, required, pins)[:2]


SIZE_LINE = re.compile(r"image-size image=(release|heavy) label=(today|changed) bytes=([1-9]\d*)")


def format_image_growth(lines):
    """Changed minus today for each image. Without both sizes it is not
    verified, never zero."""
    sizes = {}
    for line in lines:
        match = SIZE_LINE.fullmatch(line or "")
        if match:
            sizes.setdefault(match.group(1, 2), set()).add(int(match.group(3)))
    grown = []
    for image in ("release", "heavy"):
        today, changed = (sizes.get((image, label), set()) for label in LABELS)
        known = len(today) == 1 and len(changed) == 1
        value = min(changed) - min(today) if known else "not-verified"
        grown.append(f"image-growth image={image} bytes={value}")
    return grown
