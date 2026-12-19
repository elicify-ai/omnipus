---
name: omnipus-visual-qa
description: Look at the rendered UI and judge it by common sense. Use after any change to a screen, component, menu, picker, dialog or layout, and when asked to "check how it looks", "visual check", "take screenshots", "does anything look wrong", or "verify the UI". Covers the three widths (375, 768, 1280 px), opening every menu and error state, comparing neighbouring controls of the same kind, and the "looks unusual?" checklist. Works with the Playwright MCP browser tools and, for headless workers with no MCP, with a plain Playwright script run through heavy --local.
---

# Visual QA

Last reviewed: 2026-12-02 — created for the frontend visual check (founder, 2026-12-02)

Process version: 2026-10-29.1

Source: adapted from the founder's user-level `visual-qa` skill (Playwright MCP browser validation); this copy adds the headless route, the three widths, the open-menus rule and the "looks unusual?" checklist.

## Why this exists

On 2026-12-02 the founder found defects that passed every automated check: an effort selector with a different height and style than the model selector beside it, its open list running out of the window, and chat connection notices left-aligned outside the centred chat column. Tests and type checks cannot see these. A person (or agent) looking at the screen can. This skill is how you look.

It does not replace the independent visual check by a different model than the developer (founder, 2026-12-02); the developer's own look comes first and does not stand in for it.

Token values, component rules and the catalog are in `omnipus-design-system`. This skill never restates them: when a look-check raises a design-system question (is this height, radius or colour the right one?), read that skill and cite its rule.

## Which route to use

| Situation | Route |
|---|---|
| The Playwright MCP browser tools are connected in your session (tool names start `mcp__playwright__`) | Route A, MCP |
| Headless CLI worker, empty MCP config, or the MCP tools are not listed | Route B, plain Playwright script |

If neither route can run (app will not start, no browser installed), the visual check is **not done**. Report it as blocked with the exact error. Never write "skipped" and carry on, and never claim a look you did not take.

## Start the app first

1. Start the app as your brief and `omnipus-shared-rules` describe. The Vite dev server proxies `/api` to a gateway on `127.0.0.1:5000` (`vite.config.ts::server.proxy`), so the gateway must be running for real data and sign-in.
2. Check it answers before opening a browser: `curl -s -o /dev/null -w '%{http_code}' <url>`. Record the URL and the commit you are looking at.
3. Reach each changed screen by its real route, signed in the way a user would be. Where a state is hard to reach (an error, a lost connection, an empty list), force it the cheapest honest way (stop the gateway, return an error from a route with a Playwright `route` handler, use a fresh workspace). Say how in the note.

## What to capture

For every changed screen, at each of three widths:

| Width | Size | Stands for |
|---|---|---|
| 375 | 375 x 812 | phone |
| 768 | 768 x 1024 | tablet |
| 1280 | 1280 x 720 | desktop |

At each width take:

- the screen at rest;
- **every menu, picker, dropdown list, popover, tooltip, dialog and error state open**, one screenshot per open state. A closed menu hides the overflow bug. Open the longest list you can (many models, long names);
- the screen with long real-looking text and an empty and a full list where the change touches lists.

Save every screenshot under a folder you name in the report (on a pod, for example `/workspace/scratch/visual-<branch>/<screen>-<width>-<state>.png`; on the Mac, the project folder in the AI-Agent-Workspace) and keep the absolute paths. Screenshots are evidence; the screenshot paths go into the evidence table.

### Route A: Playwright MCP

```
1. mcp__playwright__browser_resize to 375x812, then 768x1024, then 1280x720
2. mcp__playwright__browser_navigate to {url}/{route}
3. mcp__playwright__browser_wait_for the screen's main element
4. mcp__playwright__browser_take_screenshot (rest state, saved to a named file)
5. mcp__playwright__browser_click each trigger (menu, picker, dialog) and take a screenshot per open state
6. mcp__playwright__browser_console_messages: note errors
```

Repeat per width. Look at each screenshot yourself.

### Route B: plain Playwright script (no MCP)

Write a short script outside the repo tree (scratch folder, not a committed test) and run it through the slot runner. A browser needs a real run, so use `--local` (the app is on this pod's localhost):

```bash
/usr/local/bin/heavy --local npx playwright test /workspace/scratch/visual-<branch>/shots.spec.ts --config /workspace/scratch/visual-<branch>/playwright.config.ts
```

The script, per width in `[375, 768, 1280]`: `page.setViewportSize`, `page.goto`, wait for the main element, `page.screenshot({ path, fullPage: false })`, click each trigger, `page.screenshot` again per open state, and `page.on('console')` to collect errors. Keep the script small and parameterised by route list. If the browser is not installed, run `npx playwright install chromium` once and say so. Then open each saved PNG with the Read tool, which shows images; looking at the files is the point.

Do not commit the script or screenshots unless the brief asks. Never put credentials into them.

## Compare like with like

Put the control you changed next to its neighbours of the same kind (the effort selector next to the model selector, one button next to the other buttons in the row, a new input next to the existing inputs) and compare, in the same screenshot where possible:

- height, padding and border thickness;
- corner radius, background, border colour and text size;
- icon size and position, chevron placement;
- hover, focus and disabled looks if the change touches them.

Two controls of one kind that differ without a reason are a defect, even when each passes its own test. Check the right answer in `omnipus-design-system` and cite the rule.

## "Looks unusual?" checklist

Answer each for every screen and width. "Nothing unusual" is a valid answer only after you looked.

| Check | Look for |
|---|---|
| Alignment | Items on the same row sharing a baseline and height; left, right and centre edges lining up; no stray indent |
| Like controls | Same height, border, radius, font and spacing as neighbours of the same kind |
| Overflow | Open lists, popovers, dialogs and tooltips fully inside the window at 375, 768 and 1280 (not cut off at an edge, not needing a page scroll to reach); no clipped, truncated or overlapping text; no sideways page scroll |
| Readability | Text legible against its background, not tiny, not wrapped one word per line |
| Column | Content sits in the centred column wherever the layout centres it (chat messages, composer, connection and system notices alike); nothing hugs the left edge outside the column |
| Touch | At 375, targets are comfortably tappable and not crowded. Tap sizes measured with touch emulation on; a count taken with touch off is not evidence |
| States | Empty, loading, error and full states each look finished, not like a stub or leftover text |
| Console | No new errors while opening each state |
| Anything else | Does anything look unusual or wrong to a person seeing it for the first time? If so, say what |

## What to report

One row per screen and width in the evidence table:

| Claim | Evidence | Certainty | 
|---|---|---|
| `<screen>` at `<width>`: looks unusual? `<nothing unusual / what you saw>`; alignment, like-control heights and borders, overflow with menus open, readability, centred column checked | screenshot paths (rest and each open state), URL, commit | Verified (you looked at the images) |

Any defect found goes into the report with its screenshot path, and is fixed before the report if it is in your change; a defect elsewhere is a note, never a side fix. No screenshots means the work is not done.
