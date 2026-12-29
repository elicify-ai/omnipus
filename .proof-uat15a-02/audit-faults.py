#!/usr/bin/env python3
"""Apply one independent audit fault in the build-machine copy of the tests.

Runs only inside the disposable cache copy on the build machine, never in the
pod worktree. Writes a unified diff and edits the copy in place.
"""
from pathlib import Path
import difflib
import sys

SPEC = Path("tests/e2e/uat-browser-panel.spec.ts")
FIXTURE = Path("tests/e2e/fixtures/old-live-panel.ts")

DBL_HEAD = """      await page.evaluate(() => {
        const send = RTCDataChannel.prototype.send;
        RTCDataChannel.prototype.send = function (this: RTCDataChannel, data: Parameters<RTCDataChannel['send']>[0]) {
          const bytes = data instanceof ArrayBuffer ? new Uint8Array(data) : ArrayBuffer.isView(data) ? new Uint8Array(data.buffer, data.byteOffset, data.byteLength) : null;
          if (this.label === 'input-reliable' && bytes && bytes.length > 4 && bytes[0] === 79 && bytes[1] === 66 && bytes[2] === 73 && bytes[3] === 2 && (bytes[4] === 5 || bytes[4] === 6 || bytes[4] === 7)) {
            window.setTimeout(() => Reflect.apply(send, this, [data]), 2000); // AUDIT FAULT: keys are held 2 s and arrive in a burst
            return;
          }
          Reflect.apply(send, this, [data]);
        };
      });
"""

DROP_WHILE_AGENT = """      await page.evaluate(() => {
        const send = RTCDataChannel.prototype.send;
        RTCDataChannel.prototype.send = function (this: RTCDataChannel, data: Parameters<RTCDataChannel['send']>[0]) {
          if (this.label !== 'input-reliable' && this.label !== 'input-hover') { Reflect.apply(send, this, [data]); return; }
          if (document.querySelector('[data-testid="stop-btn"]')) return; // AUDIT FAULT: person input is dropped only while the agent turn is active
          Reflect.apply(send, this, [data]);
        };
      });
"""


def section_bounds(s: str, selector: str) -> tuple[int, int]:
    marker = f"  test('{selector} —"
    if s.count(marker) != 1:
        raise SystemExit(f"{selector}: expected one test declaration, found {s.count(marker)}")
    start = s.index(marker)
    end = s.index("\n  });\n});", start)
    return start, end


def replace_once(text: str, anchor: str, replacement: str, where: str) -> str:
    if text.count(anchor) != 1:
        raise SystemExit(f"{where}: anchor found {text.count(anchor)} times, expected 1")
    return text.replace(anchor, replacement)


def spec_fault(s: str, selector: str, fault: str) -> str:
    start, end = section_bounds(s, selector)
    sec = s[start:end]
    if fault == "freeze-1s-middle":
        if selector != "UAT-13":
            raise SystemExit("freeze-1s-middle belongs to UAT-13")
        anchor = ("      for (let i = 0; i < 50; i += 1) {\n"
                  "        await page.mouse.wheel(0, 120);\n"
                  "        await page.waitForTimeout(180);\n"
                  "      }")
        replacement = ("      for (let i = 0; i < 50; i += 1) {\n"
                       "        await page.mouse.wheel(0, 120);\n"
                       "        await page.waitForTimeout(180);\n"
                       "        if (i === 25) {\n"
                       "          await video.evaluate((el: HTMLVideoElement) => el.pause()); // AUDIT FAULT: picture frozen for 1 s mid-scroll\n"
                       "          await page.waitForTimeout(1000);\n"
                       "          await video.evaluate((el: HTMLVideoElement) => el.play());\n"
                       "        }\n"
                       "      }")
        sec = replace_once(sec, anchor, replacement, fault)
    elif fault == "fps-below":
        if selector != "UAT-13":
            raise SystemExit("fps-below belongs to UAT-13")
        anchor = ("      for (let i = 0; i < 50; i += 1) {\n"
                  "        await page.mouse.wheel(0, 120);\n"
                  "        await page.waitForTimeout(180);\n"
                  "      }")
        replacement = """      await page.evaluate(() => {
        const v = document.querySelector('video') as HTMLVideoElement | null;
        if (!v) throw new Error('audit fault: no video');
        const pulse = window.setInterval(() => {
          v.pause();
          window.setTimeout(() => { void v.play(); }, 40);
        }, 200);
        (window as unknown as { __auditPulse?: number }).__auditPulse = pulse;
      }); // AUDIT FAULT: decoded picture drops to about 6 frames a second while scrolling
      for (let i = 0; i < 50; i += 1) {
        await page.mouse.wheel(0, 120);
        await page.waitForTimeout(180);
      }
      await page.evaluate(() => {
        clearInterval((window as unknown as { __auditPulse?: number }).__auditPulse);
        const v = document.querySelector('video') as HTMLVideoElement | null;
        void v?.play();
      });"""
        sec = replace_once(sec, anchor, replacement, fault)
    elif fault == "click-off-12":
        if selector != "UAT-14":
            raise SystemExit("click-off-12 belongs to UAT-14")
        sec = replace_once(sec, "      await clickRemotePoint(page, target);",
                           "      await clickRemotePoint(page, { x: target.x + 12, y: target.y }); // AUDIT FAULT: click lands 12 remote CSS px off target centre", fault)
    elif fault == "keys-double":
        if selector != "UAT-14":
            raise SystemExit("keys-double belongs to UAT-14")
        sec = replace_once(sec, "      await page.keyboard.type('UATUATUAT');", """      for (const ch of 'UATUATUAT') {
        await page.keyboard.type(ch);
        await page.keyboard.type(ch); // AUDIT FAULT: every key arrives twice
      }""", fault)
    elif fault == "typing-burst-2s":
        if selector != "UAT-14":
            raise SystemExit("typing-burst-2s belongs to UAT-14")
        anchor = "      const typedAt = Date.now();\n      await page.keyboard.type('UATUATUAT');"
        sec = replace_once(sec, anchor, DBL_HEAD + anchor, fault)
    elif fault == "drop-person-while-agent":
        if selector != "UAT-15 (human half)":
            raise SystemExit("drop-person-while-agent belongs to UAT-15 (human half)")
        anchor = "      await clickRemotePoint(page, rectCenter(field));"
        sec = replace_once(sec, anchor, DROP_WHILE_AGENT + anchor, fault)
    elif fault == "human-keys-double":
        if selector != "UAT-15 (human half)":
            raise SystemExit("human-keys-double belongs to UAT-15 (human half)")
        sec = replace_once(sec, "      await page.keyboard.type(HUMAN_TEXT);", """      for (const ch of HUMAN_TEXT) {
        await page.keyboard.type(ch);
        await page.keyboard.type(ch); // AUDIT FAULT: every person key arrives twice
      }""", fault)
    elif fault == "takeover-button":
        if selector != "UAT-15 (human half)":
            raise SystemExit("takeover-button belongs to UAT-15 (human half)")
        anchor = "      await expectNoExclusiveControls(page);"
        injection = """      await page.evaluate(() => {
        const panel = document.querySelector('[data-testid="browser-live-panel-docked"]');
        if (!panel) throw new Error('audit fault: no live panel');
        const button = document.createElement('button');
        button.textContent = 'Take over';
        panel.appendChild(button);
      }); // AUDIT FAULT: the retired takeover button appears in the panel
"""
        if anchor not in sec:
            raise SystemExit(f"{fault}: anchor missing")
        sec = sec.replace(anchor, injection + anchor, 1)
    elif fault == "agent-before-person":
        if selector != "UAT-15 (agent half)":
            raise SystemExit("agent-before-person belongs to UAT-15 (agent half)")
        anchor = "          await humanClicked.reached;\n          return agentButton;"
        sec = replace_once(sec, anchor, "          // AUDIT FAULT: the agent acts before the person clicked\n          return agentButton;", fault)
    else:
        raise SystemExit(f"unknown spec fault: {fault}")
    return s[:start] + sec + s[end:]


def fixture_fault(t: str, selector: str, fault: str) -> str:
    if fault == "wheel-ignored":
        if selector != "UAT-13":
            raise SystemExit("wheel-ignored belongs to UAT-13")
        anchor = "      target = Math.max(0, Math.min(document.body.scrollHeight - innerHeight, target + event.deltaY));"
        return replace_once(t, anchor, "      void event.deltaY; // AUDIT FAULT: wheel input reaches the page but moves nothing", fault)
    if fault == "agent-other-tab":
        if selector != "UAT-15 (agent half)":
            raise SystemExit("agent-other-tab belongs to UAT-15 (agent half)")
        anchor = "      document.querySelector('button')?.addEventListener('click', event => report('agent-click', event.target.id));"
        replacement = """      document.querySelector('button')?.addEventListener('click', () => {
        fetch('/event', { method: 'POST', body: JSON.stringify({ route: 'shared-b', kind: 'agent-click', value: 'agent-b' }) }); // AUDIT FAULT: the agent action reports on the other open tab
      });"""
        return replace_once(t, anchor, replacement, fault)
    raise SystemExit(f"unknown fixture fault: {fault}")


FIXTURE_FAULTS = {"wheel-ignored", "agent-other-tab"}


def main() -> None:
    selector, fault, diff_path = sys.argv[1:]
    if selector not in {"UAT-13", "UAT-14", "UAT-15 (human half)", "UAT-15 (agent half)"}:
        raise SystemExit(f"unknown selector: {selector}")
    spec = SPEC.read_text()
    fixture = FIXTURE.read_text()
    orig_spec, orig_fixture = spec, fixture
    if fault in FIXTURE_FAULTS:
        fixture = fixture_fault(fixture, selector, fault)
    else:
        spec = spec_fault(spec, selector, fault)
    diff = []
    if spec != orig_spec:
        diff.extend(difflib.unified_diff(orig_spec.splitlines(True), spec.splitlines(True),
                                         f"a/{SPEC}", f"b/{SPEC}"))
        SPEC.write_text(spec)
    if fixture != orig_fixture:
        diff.extend(difflib.unified_diff(orig_fixture.splitlines(True), fixture.splitlines(True),
                                         f"a/{FIXTURE}", f"b/{FIXTURE}"))
        FIXTURE.write_text(fixture)
    if not diff:
        raise SystemExit("no change produced")
    Path(diff_path).write_text("".join(diff))


if __name__ == "__main__":
    main()
