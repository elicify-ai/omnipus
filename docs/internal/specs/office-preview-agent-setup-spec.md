# Feature Specification: Office preview wording that matches how Omnipus is installed (epic #2034, landing 2; work item #2035)

Status: Draft

> **Superseded 2026-12-06 (#2054 Stage 3).** The wording in this spec was about setting up the LibreOffice component. That component no longer exists, so there is nothing left to set up for Office previews: Word, Excel and PowerPoint are drawn by the person's browser or the built-in Chrome. The `--without-office` option and `omnipus office register` are gone. Kept as history only. Current behaviour: [office-preview-stage3-spec.md](office-preview-stage3-spec.md) and `docs/documents.md`.

| | |
|---|---|
| **Created** | 2026-12-01 (Team C lead, plan-spec). Rewritten the same day as wording-only after founder Q60 |
| **Status** | Draft. Chief Architect short check: fits with these changes (1 Dec 2026), applied; next freeze, then the failing tests. No build before the check (Q38 rule 4) |
| **Epic** | elicify-ai/omnipus#2034, landing 2. Work item elicify-ai/omnipus#2035 "Omnipus agent cannot set up document preview components itself (LibreOffice, PDF renderer); person must run a terminal command" |
| **Founder decisions** | Q56 A, 1 Dec 2026: the wording items ride on an already planned landing, no separate landing. Q57, 1 Dec 2026: "If it can not do it now it needs to be fixed, it is a bug." Q58, 1 Dec 2026: "It does not matter, omnipus needs the capability." Q60, 1 Dec 2026 09:04Z: the agent-setup action is **parked** in #2035; the install and update path is fixed instead; a follow-up on further limits of the setup tool is epic #2042 (Later, no work yet) |
| **Chief Architect** | Brief https://github.com/elicify-ai/omnipus/issues/2035#issuecomment-7305911593. Ruling 1 Dec 2026: no text may promise "Ask Omnipus to set it up" while the action is parked; items 2 and 3 point to the installer (re-run it, without `--without-office`) or to `omnipus office register <folder>` |
| **Baseline** | `release/v0.1.1` at `e04061b4c` |

## 1. What this landing does (plain words)

Documents preview because LibreOffice and the PDF renderer are installed next to Omnipus. They ship with every documented install route (`scripts/install.sh` by default, the Docker image, deb and rpm). Some texts today suggest a person must register a program by hand, or leave out the folder. This landing makes every sentence a person or an agent reads tell the truth: how to get the programs (re-run the installer) and, only where the installer cannot help (Windows, a source build, an opt-out), the exact register command with its folder.

No new tool, no new action, no new screen, nothing that changes what runs. Wording and one test cleanup only.

## 2. Parked: the agent "register" action (not built here)

Founder Q60 parked it. It stays a short section so nobody rebuilds it from scratch or promises it in a text:

- Idea: one more action of `environment_setup` that, after a person approves the folder, registers an already installed program by calling the same `RegisterOffice` and `RegisterRenderer` functions the command uses.
- Four points settled on 1 Dec 2026, kept for the day it is unparked: (1) the setup tool's write folders (`setupAllowRoots`) join `ConfiguredWriteRoots`, and a finished published shared generation is not eligible; (2) on Linux it can register only what the installer already placed inside Omnipus's own folder (OF-3), and says so; (3) registration after start needs a restart; the agent may offer it, a person confirms it; (4) the approval sentence names the folder and says the program runs outside the sandbox.
- Rule while parked (FR-002): no text may say or imply that Omnipus or its agent can register or set up Office preview itself.
- Unparking needs the founder's yes. Epic #2042 (Later) covers whether the setup tool has further limits.

## 3. Requirements

- FR-001. Every text in §4 is replaced exactly as written there. The "50 MB" wording stays.
- FR-002. No user-visible or agent-visible text promises that Omnipus or an agent sets up, installs or registers Office preview itself (§2).
- FR-003. Wherever the register command appears, it is written with its folder: `omnipus office register <folder>` and `omnipus pdf-renderer register <folder>`. The `<folder>` placeholder is shown literally.
- FR-004. Every new sentence passes the voice check (skill `omnipus-voice`) before this spec is frozen: plain words, no unexplained term, says what to do next.
- FR-005. The test `TestLibraryOfficePDF_RouteOwnsItsBudget504` ends cleanly: it cancels the request while the slot is held, waits for the handler with a bounded guard, and only then releases the holder (item 7).
- FR-006. Nothing outside the listed strings and that one test changes. No change to registration rules, tool policy, contracts or the route.
- FR-007. User documentation under `docs/` that repeats a changed sentence is updated in the same change; `docs-verifier` checks it against the code.

## 4. The sentences (old and new)

Old texts are copied from the code at the baseline. A row marked ❓ is not complete; the Chief Architect's check does not pass a spec with a ❓ row.

| Item | Where | Old | New |
|---|---|---|---|
| 5 | Error card and API message `pkg/preview/office_convert.go::OfficeNotSetUpMessage`; viewer texts that mirror it (`src/lib/api/library.office-pdf.test.ts`, `src/components/library/preview/LibraryPdfPreview.test.tsx`) | Tells the person to type `omnipus office register` without a folder | `Office preview is not set up. Re-run the Omnipus installer, or register LibreOffice with "omnipus office register <folder>".` |
| 3 | `omnipus doctor` preview notice, `pkg/app/internal/doctor/preview.go` (WARN-PREVIEW-002 and the not-installed notice) | No not-installed notice: the doctor says nothing when LibreOffice or the renderer is missing (a test pins that silence; GREEN replaces it). The doctor's damaged-component advice already carries `<folder>` | `Office preview is not installed. Re-run the Omnipus installer (without --without-office), or register LibreOffice with "omnipus office register <folder>". PDF preview works without it.` Same shape for the PDF renderer with `omnipus pdf-renderer register <folder>` |
| 2 | Agent-visible texts: the `preview_document` result when Office is missing (`pkg/preview/service.go`), the descriptions of `preview_document` (`pkg/tools/preview_document.go`, placeholder) and `show_to_user` (`pkg/tools/show_to_user.go`) | Missing-Office result: `Office preview is not installed. Re-run the Omnipus installer with the Office preview component, or register LibreOffice with "omnipus office register" (PDF preview works without it).` Descriptions: placeholder text | Missing-Office result: `Office preview is not installed. Ask the person to re-run the Omnipus installer, or to run "omnipus office register <folder>". PDF preview works without it.` Descriptions (Chief Architect brief): `read_file` reads a file's content (a PDF goes to the model as a PDF where the model supports it); `preview_document` checks how a .docx, .xlsx, .pptx or .pdf looks, page by page; `show_to_user` shows a file to the person; each names the other two in one line |
| 1a (F06) | The error line in the Library PDF error card, `src/components/library/preview/LibraryPdfPreview.tsx` (`data-testid="library-pdf-error"`). The line is made by `src/lib/api-error.ts` line 173 as `${status}: ${message}` | `503: Office preview is not installed…` (status number in front of the server's sentence) | The card shows the server's sentence **without** the status number. `api-error.ts` is **not** changed (every screen uses it; Chief Architect ruling 1 Dec 2026). Only the Library PDF card strips it |
| 1b (F07) | The card heading, `LibraryPdfPreview.tsx` line 1694 | `This PDF could not be displayed.` | **Office file only:** `This document could not be displayed.` A plain PDF keeps today's text |
| 1c (F08) | Download watchdog, `src/components/library/preview/LibraryPdfPreview.loadEffect.ts`, the `downloadTimedOut` branch (lines 316 to 319) | `This PDF did not finish downloading within <N> seconds. That is the network connection, not the PDF parser — check the connection and try again.` | **Office file only:** `This document did not finish loading within <N> seconds. Try again; if it keeps failing, check your connection.` (for an Office file the wait can be the conversion, so it does not blame the network). A plain PDF keeps today's text |
| 7 | Test only: `pkg/gateway/rest_library_office_pdf_test.go::TestLibraryOfficePDF_RouteOwnsItsBudget504` | The 150 s guard path fails without cancelling the request first | Cancel, bounded wait, then release (FR-005) |

## 5. Test plan (failing tests first)

| ID | Test | Level |
|---|---|---|
| T-01 | Each §4 new sentence is present exactly once in its code location, and each old sentence is gone from code, tests and docs | Unit |
| T-02 | `OfficeNotSetUpMessage` returns the item 5 sentence; the Library viewer shows it for `office_preview_not_set_up` | Unit and component |
| T-03 | The doctor notice and the not-installed notice carry the item 3 sentences, for Office and for the renderer | Unit |
| T-04 | The `preview_document` missing-Office result equals the item 2 sentence | Unit |
| T-05 | The three tool descriptions each name the other two (item 2) | Unit |
| T-06 | Dropped (Chief Architect, 1 Dec 2026: a scan for promise phrases is fuzzy and costly). FR-002 is proven for these texts by T-01 | n/a |
| T-07 | Every `omnipus office register` and `omnipus pdf-renderer register` mention carries `<folder>` (FR-003) | Unit |
| T-08 | Item 7: with the slot held and the request cancelled, the handler returns and no goroutine is left running; the 150 s guard path no longer fails the run | Unit |
| T-09 | Viewer: for an Office file the card shows the server sentence without the status number (1a), the Office heading (1b) and, after a stalled download, the Office timeout sentence (1c); for a plain PDF the card heading and the timeout sentence are unchanged. Includes the status-number case for a non-Office error | Component |

No real-LibreOffice test is added or removed; `scripts/office-preview-real/real-tests.txt` is unchanged.

## 6. Documentation

`docs/documents.md` (what previews need and how to get it), `docs/library.md` (not-set-up text), `docs/operations/` pages that quote the doctor notice. `docs-verifier` audits them against the code.

## 7. Reachability

Texts only; nothing new to register. A person or agent actually reads them: T-02 (Library viewer), T-03 (doctor), T-04 (tool result seen by the agent).

## 8. Open items

- None blocking. The Office-only viewer sentences (1b, 1c) are proposals; Team B (frontend) co-owns them with Team C.
- Voice check of the new sentences (FR-004): the lead runs `omnipus-voice`; the founder reviews the pattern, not each message (decision N3).

## 9. Corrections (Chief Architect ruling, 1 Dec 2026; clarify the frozen text, add no scope)

- **F1.** Item 2 no longer includes a line in `pkg/agent/context.go`: that file has only the `show_to_user` rule and none about the document tools; the three tool descriptions already carry the choice.
- **F2.** Item 3's Old column is corrected: the change is a new not-installed notice where the doctor says nothing today. Replacing the test that checks for that silence is expected.
- **F3.** FR-003 means sentences that tell a person to run the command, in code strings and in doc instructions. Prose that only names the command stays (`docs/docker.md` line 79, `docs/security.md` line 552). The instructing doc lines among the 9 found are fixed by the docs update (FR-007). T-07 checks code strings only.
- Contract text (`contracts/openapi.yaml` lines 11379 to 11381, "names `omnipus office register`") stays true; FR-006 holds.
