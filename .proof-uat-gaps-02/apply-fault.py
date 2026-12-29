#!/usr/bin/env python3
"""Apply one proof fault to the hosted job's disposable source copy."""
import difflib
from pathlib import Path
import sys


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
          window.setTimeout(() => { void v.play(); }, 160);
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
    else:
        raise SystemExit(f"unknown proof fault: {fault}")
    return s[:start] + sec + s[end:]


def main():
    selector, fault, patch = sys.argv[1:]
    path = Path("tests/e2e/uat-browser-panel.spec.ts")
    original = path.read_text()
    modified = spec_fault(original, selector, fault)
    if modified == original:
        raise SystemExit("no fault was applied")
    diff = difflib.unified_diff(original.splitlines(True), modified.splitlines(True), f"a/{path}", f"b/{path}")
    with Path(patch).open("x") as output:
        output.writelines(diff)
    path.write_text(modified)


if __name__ == "__main__":
    main()
