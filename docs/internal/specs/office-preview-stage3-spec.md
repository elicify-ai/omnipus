# Office preview #2054, Stage 3 (remove the old converter): spec section

Status: Approved
Approved 7 Dec 2026 (Chief Architect, 22:22Z). Rule R8: the spec lives in the repo. The body below is the Lane B spec part for Stages 2 and 3 as written 3 Dec 2026; the decisions below are later and win where they differ.

## Decisions since the body was written (all 2026)

- 4 Dec, founder: Windows choice C. On Windows, agents get no Office page pictures; the text is kept. Meets the Windows precondition (P1) when the 5-file Windows C change is on the Stage 3 base, its 4 tests are green there, and one run of the manual Windows workflow on the Stage 3 cut shows text kept, no picture and no old-converter guidance (Chief Architect, 6 Dec).
- 5 Dec, founder: 11 old tests retired; Stage 3 delete list of 56 rows (16 delete-with-replacement, 40 delete-without) approved. Matching file: reviews-teamc-2054-excel/stage3-delete-rows-matched-20261205.md in the coordination repo.
- AD-9: the Chrome page cache lands before the converter is removed.
- 6 Dec, Chief Architect (decisions/2026-12-06-ca-2054-stage3-map-and-spec-check.md): leftovers deleted by name (Manifest.Registry, RegistrySHA256, Component.Registry, foldersAbove and realRulePath once unused, MaxInputConverted; the native renderer keeps its own 200 MiB ceiling); GOOS=darwin and GOOS=windows go vet on pkg/preview, pkg/preview/component and pkg/app/internal/components before each push; --without-office is not kept (the release installer already refuses it); the one host-libs list stays, renamed to non-Office names with its sync check kept; socket_dir (makeSocketDir, the owner-record field and the recovery path that removes the recorded folder) is deleted.
- Greenfield rule: no upgrade path, no compatibility code.

---

# Office preview redesign #2054 — spec part: Stage 2 (agent page pictures) and Stage 3 (remove LibreOffice)

Lane B part. Written from the Chief Architect's design v5 (3 Dec 2026, sections 2, 2b, 5, 7), the epic #2054 text, and the code at `/workspace/wt-audit` (release commit `f5fa94e1d`, read-only). Scope: what stage 2 and stage 3 change, and what they must not change. Stage 1 (the Library viewers for people) is the other lane's part; stage 2 reuses its viewers, stage 4 (mark-and-ask) and stage 5 (open in Office app) are out of scope here.

Integrity: every claim about the code carries a `file::symbol` I opened in this task; anything I could not check is marked UNKNOWN or 🔶 (inferred). Requirement prefix: **R** (R2.* = stage 2, R3.* = stage 3). No code, test or repo file was changed.

Sources read for this part: design v5 (§1, §2, §2b, §2c, §3.1–§3.9, §5, §7); epic #2054 body; Chief Architect stage-1 brief (context); `pkg/tools/preview_document.go` (+`_result.go`, `_retry.go`, `_audit.go`); `pkg/preview/service.go`, `programs.go`, `office_convert.go`, `office_cache.go`, `confine*.go`, `scratch.go`, `protocol/protocol.go`, `component/*`, `launcher/*`; `pkg/gateway/rest_library_office_pdf.go`, `rest_preview_retry.go`; `pkg/app/internal/doctor/command.go`, `preview.go`; `pkg/app/internal/components/command.go`; `pkg/agent/loop_browser.go`; `pkg/tools/browser` (CLAUDE.md, `manager.go`, `capability.go`, `installer.go`, `package_chrome.go`, `exec_resolver.go` headers); `pkg/tools/filesystem.go::ReadFileTool.extractDocument`; `pkg/docextract/extract.go`; `pkg/skills/embedded/elicify-office/SKILL.md` + `knowledge/verify.md` + `knowledge/xlsx-create.md`; `pkg/documentruntime/converter_registry.go`; `scripts/install.sh`, `scripts/office-pack/*`, `scripts/office-preview-real/*`, `scripts/check-office-host-libs-sync.sh`, `scripts/release/check-release-contents.sh`; `.goreleaser.yaml`, `docker/Dockerfile.goreleaser`, `.github/workflows/{office-components,office-packaging-dryrun,office-preview-linux-limits,release,pr}.yml`; `contracts/openapi.yaml` (getLibraryOfficePdf), `contracts/components/schemas/MediaPreview.yaml`, `contracts/components/schemas/ErrorResponse.yaml`; the user docs listed in §3.7 of the design; the LibreOffice/soffice/`office_` sweep over the whole tree (164 files, method in the evidence table).

---

## Part A — Stage 2: agent page pictures

### A.1 What changes, in one paragraph

Today, when an agent calls `preview_document` on a `.docx`, `.xlsx` or `.pptx`, the gateway converts the file to PDF with LibreOffice in a sandboxed child process, then renders page images from that PDF with pdfium and extracts text from it (`pkg/preview/service.go::Service.Preview`, Office branch at `IsOffice`). After stage 2, the same tool renders the file with the **same browser viewers the person sees in the Library** (stage 1's docx-preview, @aiden0z/pptx-renderer, react-xlsx-viewer plus the two Excel pieces), run inside Omnipus's **built-in Chrome** (ADR-052) on an internal render page, and returns **one screenshot per page or slide** instead of a converted PDF. The text still comes from the unchanged read path (`read_file`), thumbnails for the person are still stored, and a machine with no Chrome gets **text only, with a clear statement that pictures are unavailable**. LibreOffice stays installed in stage 2 as the rollback for a format whose Chrome pictures do not pass the gates. A fixed model test (20 slides, pictures-versus-PDF) decides whether stage 3 may start.

### A.2 User stories (priority)

| # | Story | Priority |
|---|---|---|
| U1 | As an agent, when I finish a Word report I want `preview_document` to show me pages that look like what the person will see, so my "looks right" check checks the real layout. | Must |
| U2 | As an agent, when I check a slide deck I want one picture per slide, in order, so I can verify each slide's content and layout. | Must |
| U3 | As an agent, when I check a workbook I want the sheets drawn with the calculated totals and colour rules the person sees (stage 1's Excel pieces), so my number check matches the person's view. | Must |
| U4 | As an agent on a machine without Chrome, I want an honest text-only answer that says pictures are unavailable, so I never claim a visual check I did not do. | Must |
| U5 | As a person, I want the page thumbnails in chat to keep working, so I can see what the agent saw. | Must |
| U6 | As an operator, I want `omnipus doctor` to tell me whether Chrome is available for document pictures, so I know why pictures might be missing. | Should |
| U7 | As the founder, I want a measured comparison (pictures vs the old PDF path) before LibreOffice is removed, so the agent's view never gets silently worse. | Must |

### A.3 Functional requirements — stage 2

- **R2.1** `preview_document` on `.docx`, `.xlsx`, `.pptx` produces its page pictures by opening an internal render page in Omnipus's built-in Chrome (ADR-052) that loads the same viewers stage 1 ships — docx-preview (Word), @aiden0z/pptx-renderer with `externalMedia: 'block'` (PowerPoint), react-xlsx-viewer plus the two in-house pieces and the chart placeholder (Excel) — and takes one screenshot per page (Word), per slide (PowerPoint) or per sheet (Excel). The LibreOffice→PDF→pdfium path is no longer the delivery path for Office files. (Design v5 §2 flow, §2b "Returns after". Today: `pkg/preview/service.go::Service.Preview` converts via `pkg/preview/programs.go::officeConversion.run` and renders with `protocolProgram`.)
- **R2.2** The viewers on the render page are the stage-1 implementation, reused, not a copy: one source, two hosts (the person's browser component and the Chrome render page). A rendering fix in stage 1's component automatically fixes the agent's pictures. (Design v5 §2: "with the SAME renderer".)
- **R2.3** Batching and the `pages` parameter keep today's syntax and limits — `"N"` or `"N-M"`, at most 20 per call, default first 10 (`pkg/tools/preview_document.go::parsePreviewPages`, `previewMaxPagesPerCall`) — mapped to pages for Word, slides for PowerPoint and sheets for Excel. The tool's `Description()` says so: "page by page (slides for PowerPoint, sheets for Excel)" (design §7 row 9; the text change goes through the prompt fast lane; `prometheus-prompt-engineer` owns product prompt text, backend wires it).
- **R2.4** The tool result still carries extracted text alongside the pictures (design §2b: "Page images … plus text"), and `read_file`'s Office text is unchanged (`pkg/tools/filesystem.go::ReadFileTool.extractDocument` → `pkg/docextract/extract.go::ExtractBytes`). Which extractor fills the tool result's text field in the new branch is an open question (Q1) with a recommendation; today's field comes from the converted PDF (`pkg/tools/preview_document_result.go::previewTextForm`).
- **R2.5** A machine with no usable Chrome gets a text-only result that **says pictures are unavailable** — the result text carries an explicit line in the shape of today's `page images unavailable: <reason>` (`pkg/tools/preview_document_result.go::buildResult`) and the preview record's `unavailable_reason` carries the no-browser reason (contract change, R2.9). No silent degrade, in line with the ADR-061 rule that a lost visual path must be visible.
- **R2.6** LibreOffice stays installed and registered through stage 2. Its role after stage 2 lands is a per-format rollback: if a format's Chrome pictures fail a gate (the stage-1 gate or the stage-2 comparison), that format can be switched back to today's conversion path by a plain code switch until it is fixed (design §1 Q97 row, §5 stage 1 gate; same shape as stage 1's "a format that fails the gate keeps today's LibreOffice path"). A Chrome failure on a single call is **not** silently routed to LibreOffice: it is reported with its reason (see BDD S8; per-call fallback is open question Q2).
- **R2.7** The render page is isolated: it is served from the separate preview origin (ADR-044 isolation; `/preview/` is registered on the gateway's main mux per `pkg/gateway` CLAUDE.md), has no network access, and has no access to the person's session, cookies or storage. An untrusted file parsed there can reach nothing but the pictures the tool collects. The concrete mechanism is the security-lead's review item (design §3.5; ❓ in the design itself).
- **R2.8** Page thumbnails for the person keep working and keep today's storage path: stored like browser screenshots through the media store (`pkg/tools/preview_document_result.go::storeThumbnails`, `storeThumbnail` → `media.StoreBytes`), never entering the model-media path. The pictures come from the same Chrome screenshots the model gets (design §2: "thumbnails (same)").
- **R2.9** Contract-first: the preview record's `unavailable_reason` enum (`contracts/components/schemas/MediaPreview.yaml`, mirrored in `contracts/asyncapi.yaml` ~line 2538 with a "keep in sync by hand" note) gains one new value for "no browser on this machine" before any code uses it, with the spec change and the regenerated `pkg/api/generated/` + `src/lib/api/generated/` diff in one atomic commit. Exact value name is open question Q3.
- **R2.10** `omnipus doctor` gains a "Chrome available for document pictures" line (design §3.1 doctor row, stage 2–3). It stays offline and read-only like the rest of doctor (`pkg/app/internal/doctor/command.go::checkConfig`, the package's stated posture); the line reports what the runtime's resolver can classify (bundled Chrome per `pkg/tools/browser/package_chrome.go`, download path per `pkg/tools/browser/installer.go`) and does not launch anything.
- **R2.11** The Office skill text lands with stage 2 (design §7: "The changes land with stage 2, because before that they would be untrue"): all ten rows of design §7 — the xlsx formula exception (row 1), the split of "what you actually received" into Office (page images plus text, or text only when no browser) and PDF (unchanged) (row 2), the refusal wording "page pictures unavailable (no browser)" (row 3), dropping the print-layout criteria for Excel with "the preview shows sheets, not printed pages" (row 4), the approximate Word page count (row 5), the per-format "may be missing in the preview" additions (row 6), "never open Office files in the browser tool" (row 7), "Never: recalculating or writing results back (Q3)" without a program name (row 8), the tool description slides/sheets wording (row 9, same as R2.3), and row 10 kept as is. Wording is `prometheus-prompt-engineer`'s through the prompt fast lane, checked with the voice skill; the skill evals gain one case each for rows 1 and 7 (design §7 process note).
- **R2.12** Office files stop being delivered to models as a converted PDF. Today a PDF-reading model can receive the whole converted PDF for an Office file (`pkg/preview/service.go::Result.PDF` "the source, or the converted PDF", consumed by `pkg/tools/preview_document_result.go::DocumentPreview.PDF` and the agent's PDF presenter). From stage 2, an Office file reaches the model as page images plus text only — the F-8 wording the founder agreed (design §1: "Real PDF files go to models as PDFs. Office files go as page images plus text"). Real PDFs are untouched.
- **R2.13** The stage-2 pictures path respects the existing input gates unchanged: 50 MiB limit (`pkg/preview/service.go::MaxInputBytes`, enforced twice in `pkg/tools/preview_document.go::precheck`/`readAll`), extension/signature and OOXML main-type checks (`pkg/tools/preview_document_result.go::signatureMatches`, `officeContentCheck`), password-protected refusal, and the read_file-identical source authorization (`pkg/tools/preview_document.go::openSource`). None of these may loosen.
- **R2.14** The 20-slide pictures-versus-PDF model test exists, runs on the agreed files, and its result is recorded and shown to the founder before stage 3 starts (design §5 stage 2 gate: "the 20-slide images-versus-PDF model test (moved here from the dropped test) confirms images plus text"; epic #2054 stage 2). It compares, for the same 20-slide deck, what a model can verify from the new page pictures + text against what it could verify from the old LibreOffice PDF path.
- **R2.15** The stage-2 security review of the render page happens on the exact cut commit, before the stage lands (design §5 stage 2 gate: "security-lead review of the render page"; design §3.5: no network, separate origin, Chrome's own sandbox as the containment layer).

### A.4 Acceptance scenarios (Given/When/Then) — stage 2

| ID | Given | When | Then |
|---|---|---|---|
| S1 | An agent on a machine with Chrome; a 10-page Word file in the workspace | calls `preview_document` with the file | the result carries page pictures, one per page the viewer breaks at, plus text; the person sees stored thumbnails in chat; no LibreOffice process starts |
| S2 | A 20-slide PowerPoint file | calls `preview_document` | the result carries 20 slide pictures in order (or the requested batch, ≤ 20 per call) |
| S3 | A workbook an agent wrote with `openpyxl` (formulas, no stored results) | calls `preview_document` | totals appear in the pictures because stage 1's formula piece calculated them for the draw; a formula the piece cannot calculate shows its formula text |
| S4 | A machine with no Chrome (for example a lite build or Termux) | calls `preview_document` on a `.docx` | the result is text only and carries an explicit "page pictures unavailable: no browser" line; the preview record's reason is the new enum value; the skill's honesty rule applies ("structure checked; rendered appearance not verified") |
| S5 | A file larger than 50 MiB, or a password-protected file, or a file whose content does not match its extension | any `preview_document` call | refused exactly as today, with today's sentences (R2.13) |
| S6 | A real PDF file | any `preview_document` call | unchanged: the PDF itself, pdfium images or text, by model (`pkg/preview/service.go::Service.Preview` PDF branch untouched) |
| S7 | `omnipus doctor` on a machine where Chrome is absent | operator runs doctor | the new "Chrome available for document pictures" line reports the absence; doctor stays read-only |
| S8 | Chrome is installed but the render page fails (crash, blank page, screenshot timeout) on one call | the tool call runs | the result reports pictures unavailable with the real reason plus the text; it does not silently fall back to LibreOffice for that call (per-call fallback policy is Q2) |
| S9 | A format's Chrome pictures failed the comparison test | stage 2 is in rollback for that format | that format's previews use the LibreOffice path again via the plain per-format switch, and the result states which path produced the pictures |

### A.5 BDD scenarios (each with traces)

- **S-B1 — Word pages come from the viewer.** Given a `.docx` with stored page breaks, when `preview_document` runs on a machine with Chrome, then the returned pictures correspond to the viewer's page elements (one picture per page), and the tool result states the page range it delivered. *Traces to: R2.1, R2.3.*
- **S-B2 — Slides, in order.** Given a `.pptx` with 20 slides, when the agent requests pages "1-20", then 20 slide pictures return in slide order, one per slide. *Traces to: R2.1, R2.3, R2.14.*
- **S-B3 — Excel totals match the person's view.** Given an agent-written `.xlsx` whose totals have no stored results, when `preview_document` runs, then the pictures show the calculated totals (stage 1's piece 1) and the colour-scale/greater-less rules as colours (piece 2), and a chart shows the placeholder. *Traces to: R2.1, R2.2.*
- **S-B4 — No Chrome, said so.** Given a machine where no Chrome can be resolved, when `preview_document` runs, then the result is text only, carries the explicit unavailable line and reason value, and makes no claim of a visual check. *Traces to: R2.5, R2.9, R2.11.*
- **S-B5 — Thumbnails still stored.** Given a successful Office preview, when the result is built, then one thumbnail per delivered picture is stored through the media store with today's captions and cleanup policy, and the preview record outcome is complete/partial/unavailable per today's rules. *Traces to: R2.8.*
- **S-B6 — The render page reaches nothing.** Given a malicious `.docx` that tries to fetch a URL or read DOM storage while rendering, when the render page runs in Chrome, then no network request leaves the page and no app session data is reachable; the attempt is contained by the page's isolation (verified in the security review). *Traces to: R2.7, R2.15.*
- **S-B7 — Text stays available.** Given any Office preview (with or without pictures), when the agent also needs the content, then `read_file` returns the extracted text exactly as today, and the skill says content questions go to `read_file` and "does it look right" goes to `preview_document`. *Traces to: R2.4, R2.11.*
- **S-B8 — PDF is untouched.** Given a real `.pdf`, when `preview_document` runs before and after the stage, then the delivery forms (PDF, pdfium images, text) and the tool's messages are identical. *Traces to: R2.12, R2.13.*

### A.6 Boundary and error cases — stage 2

| Case | Expected behaviour |
|---|---|
| Empty or corrupt `.docx`/`.xlsx`/`.pptx` | refused by today's signature/main-type checks before any render (R2.13; `officeContentCheck`) |
| Password-protected OOXML | today's `msgPreviewEncrypted` refusal (`pkg/tools/preview_document.go` MV-1 messages) |
| File > 50 MiB | today's `msgPreviewTooLarge` refusal, checked before admission |
| Word file with no stored page breaks | the viewer renders it as one continuous flow; the tool states the page count as the viewer shows it ("pages as the preview shows them; Word may break pages differently", design §7 row 5). Exact single-page behaviour: Q6 |
| Huge Excel sheet (60,000+ rows) | the viewer scrolls it, but a screenshot captures a viewport; the per-sheet picture rule and its cap are defined in stage 2 (Q5), with a clear note when truncating — never a silently cropped sheet |
| Sheet with a chart | chart placeholder as in the person's view (stage 1) |
| 20-page call, document has fewer pages | today's clamp behaviour (`pkg/preview/service.go::clamp`) |
| Chrome present but launch fails | honest per-call failure with reason (S8); no LibreOffice per-call fallback unless Q2 decides one |
| No Chrome on the machine | R2.5 text-only result with the new reason value |
| Chrome render exceeds time/size limits | the call is bounded (today's `preview.CallTimeout` shape, `pkg/preview/service.go`); the image size budget is defined in stage 2 (Q4) |
| Macro-enabled/legacy formats (`.docm`, `.xls`, …) | still unsupported, today's refusal (`previewExt`) |

### A.7 Test plan — stage 2

| Order | Test | Level | Traces to |
|---|---|---|---|
| T2.1 | Tool branch unit tests: batching map (pages/slides/sheets), clamp, default batch, `pages` syntax unchanged | unit | R2.3, R2.13 |
| T2.2 | No-Chrome classification unit tests: resolver outcomes → text-only result + reason value | unit | R2.5, R2.9 |
| T2.3 | Text-form unit tests: result text carries pictures + text, unavailable line wording | unit | R2.4, R2.5 |
| T2.4 | Thumbnail unit tests: storage path, captions, outcome complete/partial/unavailable | unit | R2.8 |
| T2.5 | Contract test: new `unavailable_reason` value in generated Go + TS types (regenerated, not hand-written) | unit (contract) | R2.9 |
| T2.6 | Integration: render page in real headless Chrome on fixture `.docx`/`.pptx`/`.xlsx` (the stage-1 fixture files), one picture per page/slide/sheet | integration | R2.1, R2.2 |
| T2.7 | Integration: render page isolation — no network from the page, no session storage reachable (automated part of the security review) | integration | R2.7 |
| T2.8 | Integration: Chrome-failure path reports reason + text, no silent fallback | integration | R2.6, S8 |
| T2.9 | PDF-unchanged regression: existing `preview_document` PDF tests pass untouched | unit/integration | R2.12 |
| T2.10 | Skill evals: one case for the formula-exception wording and one for "never open Office files in the browser tool" | eval | R2.11 |
| T2.11 | Browser checks of the render page on Windows, macOS, Linux (Windows: managed headless-shell download path; 🔶 its exact Windows status is unverified here — see Q7) | e2e | R2.1, R2.10 |
| T2.12 | The 20-slide pictures-versus-PDF model test, on the agreed files, result recorded and sent to the founder | e2e (model) | R2.14 |
| T2.13 | Security-lead review of the render page on the cut commit | review | R2.7, R2.15 |

### A.8 Stage-2 gate (design §5)

The comparison test passes on the agreed files; the 20-slide images-versus-PDF model test confirms images plus text; the security-lead review of the render page passes. LibreOffice is removed only if stage 2 passes (design §4 risk table).

---

## Part B — Stage 3: remove LibreOffice everywhere

### B.1 What changes, in one paragraph

Once stage 2's gates pass, every piece of LibreOffice leaves the product: the converter code and its sandbox rules, the `omnipus office register` command, the packaged LibreOffice component and its download, the Library office-pdf route and its contract operation, the release artifacts (`office_<os>_<arch>.tar.gz`), the packaging and CI that build and check them, the tests that need real LibreOffice, and every doc sentence that tells a person to install or register it. Real-PDF handling is untouched: pdfium, the PDF viewer, `read_file`, thumbnails, the 50 MB limit and the page batches all stay (`pkg/preview/service.go` PDF branch, design §3.9 "what stays as is"). Hard constraints hold: the single Go binary stays standalone and pure Go — LibreOffice was already the founder-approved exception, and stage 3 removes the exception's Office half (the root `CLAUDE.md`/`AGENTS.md` ADR-090 amendment text is updated in the same change). Any wire change is contract-first. No new server process: the pictures path uses the already-shipped built-in Chrome, and after stage 3 there is no converter process at all.

### B.2 User stories (priority)

| # | Story | Priority |
|---|---|---|
| U8 | As an operator, I want a smaller install with one fewer external program to patch, and no LibreOffice-shaped sandbox exceptions. | Must |
| U9 | As a person on Windows, I want the docs to stop telling me to install and register LibreOffice by hand. | Must |
| U10 | As a release manager, I want the release contents, packages and Docker image to ship only what the product uses, checked by the existing release gate. | Must |
| U11 | As the founder, I want the invalidated issues closed and the security exceptions LibreOffice required dropped, so the backlog tells the truth. | Must |

### B.3 Functional requirements — stage 3

- **R3.1** The LibreOffice converter is removed from `pkg/preview`: `office_convert.go::Service.ConvertOffice`/`convertOffice`/`classifyConvertFailure`, `office_cache.go` (the 64 MiB converted-PDF LRU), `programs.go::officeConversion` (+ `profileSettings`, `officeStartHooks`, `reseedOfficeProfile`, `readConvertedPDF`, `officeRestartExit`, `officeHelpers`), the office slot `maxOfficeRuns = 1` (`service.go`), `officeComponent`/`officeProblem`/`registrationIdentity` and the office texts (`officeAfterStartText`, `officeOutsideOwnText`, `officeAccessRefusedText`, `OfficeNotSetUpMessage`). The pdfium renderer and extract-text paths in the same files stay.
- **R3.2** The LibreOffice component trust layer is removed: `component.KindOffice` and its registration (`pkg/preview/component/register.go::SupportedOfficeSeries`, `officeLayout`, the `omnipus office register/unregister` commands in `pkg/app/internal/components/command.go` and the `pkg/app/app.go` help line), packaged-office support (`packaged.go::PackagedOfficeOptions`, `packagedOfficeApp`), the office entries in `protected.go`, `own_folder.go`, `startup_grants.go`, and the doctor office row `WARN-PREVIEW-002` (`pkg/app/internal/doctor/preview.go::checkDocumentPreview`). The pdf-renderer kind, its commands and its doctor row stay.
- **R3.3** The converter-only sandbox and confinement rules are removed: `officeFontFolders` (`confine_linux.go`, `confine_darwin.go`), the converter variant C additions and their disclosures (`pkg/preview/programs.go` Linux block; `pkg/sandbox/sandbox.go` converter comments/rules), the macOS socket-folder and filtered-registry plumbing (`scratch.go::makeSocketDir`, `confine.go::socketDir`), and the launcher's converter-only comments/fields (`launcher/launcher.go`, `launcher/proc_unix.go`). Shared launcher and scratch machinery used by pdfium stays.
- **R3.4** The Library office-pdf route is deleted with no alias: `pkg/gateway/rest_library_office_pdf.go::handleLibraryOfficePDF` and its registration branch (`handleLibraryReadRoute`'s `office-pdf` case), the five `office_preview_*` error codes from the `ErrorResponse` schemas, the `getLibraryOfficePdf` operation from `contracts/openapi.yaml` (line 11472), and the regenerated `pkg/api/generated/` + `src/lib/api/generated/` types, all in one atomic contract+code commit; `make verify-contracts` passes. The SPA's office-pdf client (`src/lib/api/library.ts` office-pdf fetch, `src/components/library/preview/LibraryPdfPreview.tsx` `source="office-pdf"` remnants) goes with it. (Stage 1 already stops the SPA calling the route; stage 3 deletes route + contract.)
- **R3.5** The protocol constant that exists only for converter output is removed: `pkg/preview/protocol/protocol.go::MaxInputConverted` ("a PDF LibreOffice produced"), with its uses in the office path.
- **R3.6** The build-time manifest tool for packaged LibreOffice is deleted: `internal/tools/office-manifest/main.go` (and its workflow setup step). The `filterMacSpellChecker` helper in `pkg/documentruntime/converter_registry.go` — a LibreOffice services-registry filter whose only remaining references are its own file and its test (rg across `pkg/` and `cmd/`, this task) — is deleted with it.
- **R3.7** Packaging stops shipping LibreOffice: `scripts/install.sh` loses the `office_<os>_<arch>.tar.gz` download, the `--without-office` flag and keeps its Chrome system-package list, renamed (CA 6 Dec 2026): the list (`OFFICE_DEB_LIBS`/`OFFICE_RPM_LIBS`, the `BEGIN/END libreoffice-host-libs` markers) is already Chrome-for-Testing's system packages plus fonts on release, so it is renamed with its markers and variables to non-Office names and NOT deleted; `.goreleaser.yaml` loses the office component blobs and the `/usr/share/omnipus/office` deb/rpm content but keeps the (renamed) library dependencies; `docker/Dockerfile.goreleaser` loses the office `COPY` but keeps the (renamed) library install; the Windows registration guidance for LibreOffice goes (Windows never had an office download — `docs/operations/platform-support.md` line 35 — so nothing else changes on Windows); macOS signing scope shrinks to Omnipus plus pdfium (design §3.4; 🔶 the macOS trim/sign work was tracked in #1506). `pdfium_<os>_<arch>.tar.gz` and `pdfium_windows_amd64.zip` stay.
- **R3.8** Release CI stops building and checking LibreOffice: `.github/workflows/office-components.yml` becomes pdfium-only (or is renamed; Q8), `office-packaging-dryrun.yml` loses its LibreOffice smoke and install-check legs, `release.yml` loses the office component lines, `pr.yml`'s "Office preview real programs" job loses its LibreOffice half, and `office-preview-linux-limits.yml` is retired or trimmed to renderer-only per design §3.6. `scripts/check-office-host-libs-sync.sh`, its test and the list file (`scripts/office-pack/libreoffice-host-libs.env`) are RENAMED to non-Office names and KEPT; the sync check stays, because it fails CI when install.sh, Docker and deb/rpm disagree about Chrome's packages (CA 6 Dec 2026).
- **R3.9** The release contents check stops requiring office artifacts: `scripts/release/check-release-contents.sh` drops the `office_*.tar.gz` entries and their `program/soffice` / `LibreOffice.app` requirements; the pdfium entries stay. The stage-3 gate requires this check green plus a green packaging dry run on all platforms (design §5 stage 3 gate).
- **R3.10** The real-LibreOffice test rig is retired: `scripts/office-preview-real/` (pins, provision, notice, real-tests list) loses every LibreOffice-only entry and either retires or keeps only the PDF-renderer entries, per design §3.6 ("pdfium's tests stay"); the `tests/officepreview/` helpers lose their LibreOffice fixture roots (`realprograms/roots.go::OMNIPUS_TEST_OFFICE_ROOT` office half) and keep the renderer half. The LibreOffice-specific test files listed in the inventory are deleted with the code they test; pdfium-only tests stay.
- **R3.11** Docs tell the truth the same week the code changes (root CLAUDE.md, Definition of Done): the eight user docs that mention Office preview or LibreOffice (design §3.7) — `docs/documents.md`, `docs/library.md`, `docs/getting-started.md`, `docs/docker.md`, `docs/security.md`, `docs/reference/built-in-tools.md` (0 LibreOffice matches today; checked for drift), `docs/operations/platform-support.md`, `docs/operations/sandbox-limitations.md` — are updated: no install/register-LibreOffice instructions, "What previews need" lists Chrome for Office pictures, the sandbox-limitations LibreOffice section is replaced by the render-page isolation summary, the security page's macOS registry exception goes. `docs-verifier` audits the update against the code before landing.
- **R3.12** The hard-constraint text is updated in the same change: the ADR-090 amendment paragraph in root `CLAUDE.md` and `AGENTS.md` (line 100) no longer names LibreOffice as an installer component; the office-preview spec gets a dated amendment (design §3.7); the `ADR-090` built-in-agents page's D5/native-component exception text is amended; the `office-library-pdf-route-spec.md` and `office-preview-agent-setup-spec.md` records get their superseded/amended markers (spec-sync).
- **R3.13** The invalidated issues are closed with a comment citing the landed commit, by the chief after landing (board conventions): #1877 and #1912 (fully invalidated), #1856 (founder decides; design §3.8), and the Office parts of #1876 and #1878 (the pdfium question each raises — "does pdfium hit the same problem?" — is checked before those close, design §3.8); #1910's LibreOffice part is invalidated and replaced by the Windows browser test of the renderers; #1911's viewer-test part moved to the new renderer components, its PDF-form part stays; #2042's parked "agent registers Office components" action is dropped; the #2034/#2035 wording overlap stays with the PM (design §3.8).
- **R3.14** Nothing user-visible regresses for real PDFs: the PDF viewer, pdfium pictures and text extraction, `read_file` for every format, the 50 MB limit, the batch of 10/20 pages, and thumbnail storage are all unchanged (design §3.9), proven by the unchanged PDF test suites staying green.
- **R3.15** After stage 3, a machine with no Chrome gets the R2.5 text-only behaviour with no LibreOffice fallback anywhere — there is no converter left to fall back to. The skill text (R2.11) already describes exactly this, so no further wording change is needed at stage 3 (design §7: the wording "lands with stage 2, because before that they would be untrue" — i.e. it is already stage-3-true).

### B.4 Acceptance scenarios (Given/When/Then) — stage 3

| ID | Given | When | Then |
|---|---|---|---|
| S10 | The landed stage-3 build | a fresh `scripts/install.sh` run | installs binary + pdfium only; no office download, no `--without-office` flag, no LibreOffice host-library installs |
| S11 | The landed deb/rpm and Docker image | the release contents check runs | green with no `office_*.tar.gz`, no `/usr/share/omnipus/office`, no `soffice` anywhere in the image or packages |
| S12 | A workspace with a `.docx` | the SPA opens the Library preview | the stage-1 viewers render it; no request to any office-pdf route exists (the route answers 404 like any unknown path) |
| S13 | An agent previews an Office file on a machine with Chrome | `preview_document` runs | pictures + text as in stage 2; no behavioural change from stage 2 to stage 3 (design: "No viewer change") |
| S14 | An agent previews an Office file on a machine with no Chrome | `preview_document` runs | text only, explicit unavailable reason (R3.15); no converter is started because none exists |
| S15 | An operator runs `omnipus office register <folder>` | the command runs | the command no longer exists (help lists only `pdf-renderer`); the docs no longer mention it |
| S16 | A real PDF workflow (agent or person) | anything before or after stage 3 | identical behaviour (R3.14) |

### B.5 BDD scenarios (each with traces)

- **S-B9 — Install shrinks.** Given the stage-3 release, when a person runs the one-line installer on Linux or macOS, then the install contains no LibreOffice folder and the doctor output has no LibreOffice warning. *Traces to: R3.7, R3.2.*
- **S-B10 — Route gone, contract gone.** Given the stage-3 contracts, when `make verify-contracts` and `make gen-contracts` run, then no `getLibraryOfficePdf` operation or `office_preview_*` error code exists in the spec, the generated Go/TS types, or the hand-synced AsyncAPI copy. *Traces to: R3.4.*
- **S-B11 — Renderer survives.** Given a PDF on a machine without the renderer, when `preview_document` runs, then today's renderer-missing behaviour and messages return unchanged. *Traces to: R3.1, R3.14.*
- **S-B12 — Docs match code.** Given the updated user docs, when `docs-verifier` audits them against the landed code, then no sentence tells a person to install or register LibreOffice, and every remaining claim about Office previews is TRUE with a code citation. *Traces to: R3.11, R3.12.*
- **S-B13 — Issues tell the truth.** Given the landed commit, when the chief closes the invalidated issues, then each closing comment cites the commit, and #1876/#1878 are closed only after their pdfium question is answered. *Traces to: R3.13.*
- **S-B14 — Tests tell the truth.** Given the stage-3 test tree, when CI runs, then no test requires real LibreOffice, the renderer-only tests still run in a named job, and no test was weakened to stay green (test-side changes stay with the feature's one test author, flagged for independent CHECK). *Traces to: R3.10.*

### B.6 Boundary and error cases — stage 3

| Case | Expected behaviour |
|---|---|
| An old install that still has `/usr/share/omnipus/office` on disk after upgrading | the component is simply never read (no `KindOffice` resolver left); the leftover folder is inert. An explicit cleanup step is Q9 (recommendation: installer removes the stale folder on upgrade) |
| An old operator registration under `$OMNIPUS_HOME/system/components/office/` | never resolved; `omnipus office unregister` is gone, so the stale record is inert. Same Q9 cleanup question |
| `config.json` or saved texts that still mention `office register` | no config key ever existed for it; doctor and help no longer name it |
| The Library "office" preview kind (`src/components/library/preview/libraryPreviewKind.ts`) | resolves to the stage-1 viewers; no LibreOffice path remains behind it |
| Concurrent Office previews after `maxOfficeRuns` disappears | bounded by the stage-2 Chrome-render admission decided in Q4/Q8 |
| A release build on a machine with stale `build/components/*/office/` from an earlier run | the packaging scripts ignore/delete the office folder; the contents check would fail if it shipped |
| `check-release-contents_test.bats` | updated with the script so the check's own tests match (R3.9) |

### B.7 Test plan — stage 3

| Order | Test | Level | Traces to |
|---|---|---|---|
| T3.1 | Compile + vet: no `KindOffice`/`officeConversion`/`ConvertOffice` references remain; `rg` sweep for `soffice\|libreoffice` in code returns only history docs | build/lint | R3.1–R3.6 |
| T3.2 | Contract tests: generated types regenerated; `verify-contracts` green; no office-pdf operation or codes | contract | R3.4 |
| T3.3 | Existing PDF preview suites unchanged and green (the renderer, extract-text, cache, clamp, encryption tests) | unit/integration | R3.14 |
| T3.4 | Stage-2 Office picture suites green without LibreOffice installed on the test machine | integration | R3.15 |
| T3.5 | Installer test (`scripts/install_test.bats`): office download and flag assertions removed; host-libs assertions renamed and kept (they prove Chrome's packages are installed); pdfium assertions keep passing | integration | R3.7 |
| T3.6 | Release contents check green on a build with no office artifacts (`check-release-contents_test.bats` updated) | integration | R3.9 |
| T3.7 | Packaging dry run green on all platforms (the stage-3 gate; Docker smoke becomes renderer-only) | e2e/packaging | R3.7, R3.8, R3.9 |
| T3.8 | Docs audit by `docs-verifier` against the landed code | review | R3.11, R3.12 |
| T3.9 | The stage-2 gates' evidence re-checked on the stage-3 cut (the pictures were already proven; stage 3 changes no viewer behaviour) | review | R3.15 |

### B.8 Stage-3 gate (design §5)

Founder yes; release contents check green; packaging dry run green on all platforms. Stage 3 starts only after the stage-2 gates pass (R2.14, R2.15).

---

## Part C — Inventory: every place that mentions LibreOffice/soffice (and the `office_`-only places)

Method: case-insensitive sweep for `soffice|libreoffice` over the tree at `f5fa94e1d` (140 files), plus a sweep for `office_` (24 further files that name only the artifacts/routes). Rows state what the place does and what stage 3 does with it. "Stage 2" rows are shown where the stage-2 wording change touches the file. Certainty: production files were read or grepped directly this task; test-file roles are stated from their names plus sampled headers (method noted in the evidence table).

### C.1 Product code (Go)

| File | What it does | Stage 3 action |
|---|---|---|
| `pkg/preview/service.go` | The preview service: admission slots, `IsOffice`, office branch of `Preview` (LibreOffice convert → pdfium), `officeComponent`, office refusal texts | Office branch + slot + texts removed; PDF branch, `rendererComponent`, clamp, caches stay |
| `pkg/preview/programs.go` | `officeConversion.run` — the LibreOffice command line (`--headless --convert-to pdf`, lines 372–376), profile pin (`profileSettings`, AD-7), exit-81 retry, confinement hooks, output validation; also the pdfium `protocolProgram` | All `office*` symbols deleted; `protocolProgram` and shared failure/limit helpers stay |
| `pkg/preview/office_convert.go` | `ConvertOffice` for the Library route + the fixed person-facing sentences (`OfficeNotSetUpMessage` names LibreOffice register) | Deleted with the route |
| `pkg/preview/office_cache.go` | 64 MiB LRU cache of converted PDFs, keyed by source SHA-256 | Deleted with the route |
| `pkg/preview/protocol/protocol.go` | Wire protocol with pdfium/extract-text; `MaxInputConverted` exists for LibreOffice output | `MaxInputConverted` removed; everything else stays |
| `pkg/preview/scratch.go` | Per-call scratch folders with owner records; macOS LibreOffice socket dir; LibreOffice helper identity; office output/settings paths | Office-specific fields/constants removed; scratch stays for pdfium |
| `pkg/preview/scratch_anchor.go` | Real-path anchor so a LibreOffice start cannot look up names outside it | Office-specific parts removed with the converter |
| `pkg/preview/confine.go` | Confinement description (read-only/read-write/socket folders, comments name LibreOffice) | `socketDir` (macOS converter) removed; shared fields stay |
| `pkg/preview/confine_linux.go` | `officeFontFolders` — the Linux font folders the converter reads | Deleted (or reduced to nothing) |
| `pkg/preview/confine_darwin.go` | `officeFontFolders` — macOS variant | Deleted |
| `pkg/preview/launcher/launcher.go` | The run-limited launcher for all preview programs (comments name LibreOffice; `Stdout` for converter output) | Stays; office-specific comments/uses cleaned |
| `pkg/preview/launcher/proc_unix.go` | Process-group setup; comment: soffice.bin inherits it | Stays; comment updated |
| `pkg/preview/component/component.go` | Component identity/trust for both kinds; soffice.bin in the fingerprint layout | `KindOffice` removed; renderer kind stays |
| `pkg/preview/component/register.go` | `omnipus office register` trust rules: `SupportedOfficeSeries = "26.8."`, officeLayout, macOS registry filtering | Office registration deleted; `pdf-renderer register` stays |
| `pkg/preview/component/packaged.go` | Packaged-component support; `PackagedOfficeOptions`, `LibreOffice.app` | Office packaging removed; pdfium packaging stays |
| `pkg/preview/component/protected.go` | Agent-write protection display names ("LibreOffice" for KindOffice) | Office case removed |
| `pkg/preview/component/own_folder.go` | Linux own-folder rule (OF) incl. the LibreOffice-outside-own-folder error text | Office branch removed; renderer branch stays |
| `pkg/preview/component/startup_grants.go` | Confined-Linux startup grants (BR-2.1) incl. the office root | Office entry removed |
| `pkg/gateway/rest_library_office_pdf.go` | The Library office-pdf route (`handleLibraryOfficePDF`): converts via `ConvertOffice`, returns PDF bytes, five `office_preview_*` codes | File deleted; registration branch removed |
| `pkg/gateway/rest_preview_retry.go` | The thumbnail Retry route; admits with `preview.IsOffice` | Office admission re-points at the stage-2 path (stage 2); no LibreOffice left by stage 3 |
| `pkg/app/app.go` | Root command help: "office Register or unregister LibreOffice…" | Office command line removed |
| `pkg/app/internal/components/command.go` | `omnipus office register/unregister` implementation | Office subcommand deleted; pdf-renderer subcommands stay |
| `pkg/app/internal/doctor/preview.go` | Doctor's component check; office row WARN-PREVIEW-002 names LibreOffice 26.8 | Stage 2 adds the Chrome line; stage 3 deletes the office row |
| `pkg/app/internal/doctor/command.go` | Doctor command; documents the ADR-052 package-Chrome checks (design cites lines 47–50) | Unchanged by stage 3 (Chrome checks stay); the doctor package gains the Chrome-for-pictures line in stage 2 |
| `pkg/documentruntime/converter_registry.go` | macOS LibreOffice spell-checker filter (`filterMacSpellChecker`); only its own tests reference it (rg, this task) | Deleted |
| `pkg/sandbox/sandbox.go` | Kernel sandbox policy; converter variant C reads and the converter real-path notes | Converter-only rules removed; renderer rules stay |
| `pkg/skills/embedded/elicify-office/SKILL.md` | Agent skill table; "Never: LibreOffice recalculation" | Stage 2 wording (design §7 row 8): "Never: recalculating or writing results back (Q3)" |
| `pkg/skills/embedded/elicify-office/knowledge/xlsx-create.md` | "Excel, LibreOffice and other calculating applications show the numbers…"; "preview_document calculates on open" (lines 35, 38–39) | Stage 2 wording (design §7 row 1): add the formula-text exception |
| `pkg/skills/embedded/elicify-office/knowledge/verify.md` | "the document itself, page images, or extracted text only"; print-layout criteria; page-count wording | Stage 2 wording (design §7 rows 2–7); no LibreOffice name to remove |
| `pkg/tools/preview_document.go` | The agent tool; `IsOffice`-shaped extension check, MV-1 messages | Stage 2 rewires the Office branch; stage 3 removes nothing here (no LibreOffice name) |

### C.2 Contracts and generated types

| File | What it does | Stage 3 action |
|---|---|---|
| `contracts/openapi.yaml` | `getLibraryOfficePdf` (line 11472); descriptions name LibreOffice | Operation deleted, no alias; regenerated |
| `contracts/components/schemas/ErrorResponse.yaml` | Documents the five `office_preview_*` codes for the route | Codes removed with the route |
| `contracts/components/schemas/MediaPreview.yaml` | `unavailable_reason` enum: renderer_missing/damaged/failed, storage_failed | Stage 2 adds the no-browser value (R2.9, contract-first) |
| `contracts/asyncapi.yaml` | Inline MediaPreview copy (~lines 2502–2541), "keep in sync by hand" | Same as MediaPreview.yaml, both stages |
| `pkg/api/generated/*`, `src/lib/api/generated/*` | Generated Go/TS types incl. `GetLibraryOfficePdfParams` | Regenerated at stage 2 (new enum value) and stage 3 (route removed); never hand-edited |

### C.3 Installer, packaging, release

| File | What it does | Stage 3 action |
|---|---|---|
| `scripts/install.sh` | Downloads `office_<os>_<arch>.tar.gz` by default, `--without-office`, places it in `share/omnipus/office`, installs LibreOffice's host libraries (apt/dnf, the `BEGIN/END libreoffice-host-libs` block) | Office download, flag, placement and host-libs block removed; pdfium path and Chrome host-libs block stay |
| `scripts/check-office-host-libs-sync.sh` (+ `.test.sh`) | CI check that install.sh, .goreleaser.yaml and the env file carry the same LibreOffice library list | Deleted with the list |
| `scripts/office-pack/build-components.sh` | Builds the release downloads: packs the pinned LibreOffice folder into `office_<os>_<arch>.tar.gz` (plus pdfium) | Office packing removed; pdfium packing stays |
| `scripts/office-pack/pins.env` | SHA-256 pins for the official LibreOffice builds (+ renderer pins) | Office pins removed |
| `scripts/office-pack/libreoffice-host-libs.env` | The shared host-library list | Deleted |
| `scripts/office-pack/unpack-linux.sh` | Lays out `office/` and `pdfium/` for the packaging jobs | Office entries removed |
| `scripts/office-pack/docker-smoke.sh` | Smoke: the image's own soffice converts a Word file | Office smoke removed; renderer smoke stays |
| `scripts/office-pack/install-check.sh` | Verifies an installed office folder converts a Word file | Office part removed; renderer part stays |
| `internal/tools/office-manifest/main.go` | Build-time tool writing the packaged LibreOffice manifest (and the macOS filtered services list) | Deleted |
| `.goreleaser.yaml` | Ships `office_<os>_<arch>.tar.gz` as release downloads; deb/rpm content `/usr/share/omnipus/office`; LibreOffice host-library package dependencies; `libreoffice-host-libs.env` in the file list | All office entries and dependencies removed; pdfium entries stay |
| `docker/Dockerfile.goreleaser` | Debian-slim image: installs LibreOffice's host libraries from the shared list, copies `build/components/<os>_<arch>/office` | Library install and office COPY removed; pdfium COPY stays |
| `scripts/release/check-release-contents.sh` (+ `_test.bats`) | Requires the office tarballs with `program/soffice`, `soffice.bin`, `main.xcd`, `LibreOffice.app/…`, and `/usr*/share/omnipus/office/manifest.json` in packages | Office requirements removed; pdfium requirements stay |
| `.github/workflows/office-components.yml` | Builds the per-platform office+pdfium components; installs LibreOffice's build-host libraries | LibreOffice build removed; workflow becomes pdfium-only (Q8 on the name) |
| `.github/workflows/office-packaging-dryrun.yml` | Dry run: components → unpack → package → docker smoke (soffice converts a doc) | LibreOffice legs removed; dry run keeps the pdfium gate |
| `.github/workflows/office-preview-linux-limits.yml` | Manual measurement of the preview memory limits (incl. converter tests) | Retired, or trimmed to renderer-only per design §3.6 (Q8) |
| `.github/workflows/release.yml` | Calls office-components, downloads/unpacks the components into the release | Office lines removed |
| `.github/workflows/pr.yml` | "Office preview real programs" job; hands real-LibreOffice tests to it; installs the host libraries | LibreOffice half removed; renderer half stays |

Correction (8 Dec 2026, Chief Architect 01:12Z, coord 0bf58e1a): the host-libs check script and its list were not deleted; they were renamed and kept (`scripts/check-chrome-host-libs-sync.sh`, `scripts/check-chrome-host-libs-sync.test.sh`, `scripts/office-pack/chrome-host-libs.env`), per the Chief Architect ruling of 6 Dec 2026.

### C.4 Tests and test helpers

| File(s) | What they do | Stage 3 action |
|---|---|---|
| `scripts/office-preview-real/pins.env`, `scripts/office-preview-real/provision.sh`, `scripts/office-preview-real/notice.sh`, `scripts/office-preview-real/real-tests.txt`, `scripts/office-preview-real/run-real-tests.sh`, `scripts/office-preview-real/run-real-tests.test.sh`, `scripts/office-preview-real/python-test-deps.sh`, `scripts/office-preview-real/requirements.txt`, `scripts/office-preview-real/verify-log.sh` | The real-program CI rig: pins LibreOffice 26.8.1.1, provisions it, routes "needs real LibreOffice or the real PDF renderer" tests to the dedicated job | LibreOffice-only entries retired; renderer entries keep a home (design §3.6) |
| `tests/officepreview/realprograms/roots.go`, `tests/officepreview/realprograms/roots_test.go` | Fixture roots helper; blocks unless `OMNIPUS_TEST_OFFICE_ROOT` is set for office tests | Office half removed; renderer half stays |
| `tests/officepreview/refusal.go`, `tests/officepreview/security.go`, `tests/officepreview/slow.go`, `tests/officepreview/stall.go`, `tests/officepreview/CLOSED-ENV-PINS.md` | Shared helpers for the office-preview test packs (a verified LibreOffice manifest fixture; soffice placeholder writes; the closed-env pins doc) | Office fixture helpers removed; renderer helpers stay; the pins doc retires with the rig |
| `pkg/preview/office_convert_test.go`, `pkg/preview/office_cache_test.go`, `pkg/preview/office_integration_test.go`, `pkg/preview/retry_office_test.go`, `pkg/preview/gatefix_cache_office_test.go`, `pkg/preview/registry_read_office_test.go`, `pkg/preview/regread_support_office_test.go`, `pkg/preview/converter_profile_office_test.go`, `pkg/preview/scratch_links_office_test.go`, `pkg/preview/turn_repeat_preview_office_test.go`, `pkg/preview/office_wording_2035_audit_test.go`, `pkg/preview/office_setup_wording_2035_test.go`, `pkg/preview/sf_r2_own_folder_permission_linux_test.go`, `pkg/preview/preview_own_folder_refusal_linux_test.go`, `pkg/preview/rs1_refused_read_linux_test.go`, `pkg/preview/real_boot_grants_linux_test.go` | Office-converter behaviour packs: conversion, cache, retry, registration read, macOS converter profile, scratch links, own-folder, RS-1, BR-2 grants, the #2035 wording audits | Deleted with the converter; any assertion that also guards renderer behaviour moves to a renderer-side test (one test author; independent CHECK) |
| `pkg/preview/functional_office_linux_test.go`, `pkg/preview/functional_q1b_linux_test.go`, `pkg/preview/functional_recorder_linux_test.go`, `pkg/preview/functional_boot_linux_test.go`, `pkg/preview/functional_boundary_scope_linux_test.go`, `pkg/preview/functional_data_linux_test.go`, `pkg/preview/functional_policy_linux_test.go` | The confined-Linux functional suite over the preview programs (converter + renderer; the recorder is the external-program telemetry harness) | Office/converter rows removed; renderer rows stay |
| `pkg/preview/programs_test.go` | Unit tests for the program layer incl. converter failure classification | Office cases removed; renderer cases stay |
| `pkg/sandbox/wu19_office_preview_contract_test.go`, `pkg/sandbox/wu19_office_preview_instrument_test.go`, `pkg/sandbox/wu19_office_preview_pins_test.go` | Closed-environment pins | CHANGED, not deleted: re-aimed onto the PDF renderer (CA ruling, 7 Dec 2026, corrects this row) |
| `pkg/sandbox/office_variant_c_scope_linux_test.go` | The converter variant C sandbox contract (FR-061) | KEPT as a regression guard (stops the old font and /etc/passwd reads from coming back); no delete row 57. The word sweep gets one named exemption for this file, reason "regression guard" (CA ruling, 7 Dec 2026 10:48Z, corrects this row) |
| `pkg/preview/component/component_test.go` (office cases), `pkg/preview/component/office_packaged_manifest_contract_test.go`, `pkg/preview/component/office_packaged_manifest_red_test.go`, `pkg/preview/component/registration_layout_office_test.go`, `pkg/preview/component/registration_security_office_test.go`, `pkg/preview/component/registration_recheck_office_test.go`, `pkg/preview/component/registration_own_folder_linux_test.go`, `pkg/preview/component/registration_own_folder_shapes_linux_test.go`, `pkg/preview/component/registration_pre9_outside_linux_test.go`, `pkg/preview/component/registration_nonlinux_guard_test.go`, `pkg/preview/component/confinement_startup_grants_linux_test.go` | Component trust packs for the office kind (packaged manifest contract, own-folder shapes, startup grants) | Office-kind cases deleted; renderer-kind cases stay |
| `pkg/app/internal/doctor/preview_office_test.go`, `pkg/app/internal/doctor/preview_config_acceptance_office_test.go`, `pkg/app/internal/doctor/preview_not_installed_notice_2035_test.go`, `pkg/app/internal/doctor/preview_own_folder_office_test.go` | Doctor packs: office warning texts, #2035 not-installed notice, own-folder refusal | Office cases deleted; the new Chrome line gets its own stage-2 pack |
| `pkg/app/internal/components/register_hint_linux_test.go`, `pkg/app/internal/components/register_hint_darwin_test.go`, `pkg/app/internal/components/register_hint_windows_test.go`, `pkg/app/internal/components/register_own_folder_command_linux_test.go`, `pkg/app/office_candidate_execution_test.go` | Register-hint and candidate-execution tests naming LibreOffice hints | Office command tests deleted |
| `pkg/gateway/rest_library_office_pdf_test.go`, `pkg/gateway/rest_library_office_pdf_gatefix_test.go`, `pkg/gateway/rest_library_office_pdf_cancel_premise_2035_test.go`, `pkg/gateway/d9_refusal_routes_office_test.go`, `pkg/gateway/preview_config_refusal_office_test.go`, `pkg/gateway/preview_mount_refusal_office_test.go`, `pkg/gateway/preview_publish_barrier_office_test.go`, `pkg/gateway/preview_security_office_test.go`, `pkg/gateway/rest_integrations_remove_key_office_refusal_test.go`, `pkg/gateway/office_uat_paths_test.go`, `pkg/gateway/inline_serving_test.go` (office rows), `pkg/gateway/library_source_read_test.go` (office rows) | Gateway packs around the office-pdf route and the office refusals (agent-write barriers, mount refusals, D9 routes, UAT paths) | Route tests deleted with the route; refusal/barrier tests that guard renderer behaviour keep their renderer cases |
| `pkg/agent/office_uat_b10_test.go` | Agent-side office preview UAT pack (B10) | Office cases re-point at the stage-2 path or deleted with the converter |
| `pkg/tools/preview_program_refusal_office_test.go`, `pkg/tools/preview_catalog_office_test.go`, `pkg/tools/preview_memory_disclosure_office_test.go`, `pkg/tools/preview_document_real_test.go`, `pkg/tools/tool_descriptions_cross_reference_2035_test.go` | Tool-level packs: refusals when the converter is missing, catalog wiring, memory disclosure, description cross-reference | Converter-refusal cases become no-browser cases in stage 2; deleted or rewritten with the branch (same test author; CHECK) |
| `pkg/providers/catalog/pdf_limits_office_test.go` | Provider catalog test touching the office path's PDF limits | Office fixture removed; PDF limits cases stay |
| `pkg/docextract/pdf_fix11_test.go` | docextract fix-11 tests using office text budgets | No change (read path, not the converter) |
| `pkg/skills/office_skill_structure_office_test.go`, `pkg/skills/inspector_contract_office_test.go` | Skill structure and inspector-contract packs quoting the skill table | Updated with the stage-2 wording; stage 3 trims any LibreOffice quote (row 8 removes the name) |
| `pkg/workspace/mount_test.go` | Mount refusal test deriving the packaged office slot locations | Office slot cases removed |
| `pkg/documentruntime/office_readiness_office_test.go` | Pins that the document runtime lost its soffice converter contract | Deleted with the converter registry helper |
| `pkg/api/generated/office_pdf_route_contract_test.go` | Generated-contract test for the route | Regenerated away with the operation |
| `src/components/library/preview/LibraryPdfPreview.test.tsx`, `src/components/library/preview/LibraryPdfPreview.office-wording-2035.test.tsx`, `src/components/library/preview/libraryPreviewKind.test.ts` | SPA preview tests incl. office wording | Stage 1 rewrites the office branch; stage 3 removes any remaining office-pdf wording |
| `src/lib/api/library.office-pdf.test.ts` | SPA office-pdf client tests | Deleted with the client (stage 3, after stage 1 stops using it) |
| `scripts/check-office-host-libs-sync.test.sh`, `scripts/release/check-release-contents_test.bats`, `scripts/install_test.bats` | The scripts' own test packs | Updated with their scripts (R3.7–R3.9); the host-libs sync script and its test are renamed and kept |

Correction (8 Dec 2026, Chief Architect 01:12Z, coord 0bf58e1a): `pkg/documentruntime/office_readiness_office_test.go` is kept, not deleted (round-3 list: KEEP; it asserts that LibreOffice is absent). Row 38, `tests/officepreview/workbook.go` `StaleWorkbook`, is KEEP: four new Chrome-path tests use it.

Correction (8 Dec 2026, Chief Architect 01:12Z, coord 0bf58e1a): row 41, `pkg/preview/office_integration_test.go`, and `pkg/preview/turn_repeat_preview_office_test.go` are left as empty files (a build tag and a package line) on purpose: rule R1 (no delete yet), recorded on the Chief Architect's debt list.

### C.5 Docs and records

| File | What it says today | Stage 3 action |
|---|---|---|
| `CLAUDE.md` (root), `AGENTS.md` (root) | The ADR-090 amendment (line 100): LibreOffice is a founder-approved optional component, `office_<os>_<arch>.tar.gz`, `--without-office`, Windows registers | Updated in the same change (brief requirement): the amendment no longer names LibreOffice; pdfium and the browser exception remain |
| `docs/documents.md` | "What previews need": agents need LibreOffice for Office files (27 mentions) | Rewritten: Office pictures need Chrome; no register instructions |
| `docs/getting-started.md` | Installer installs LibreOffice 26.8 + host libraries; `--without-office`; the not-installed refusal | Rewritten for pdfium-only install + the Chrome note |
| `docs/library.md` | Library converts Office via LibreOffice; error card names `office register` | Stage 1 already rewires the flow; stage 3 removes the LibreOffice sentences |
| `docs/docker.md` | The published image carries LibreOffice and its libraries | Rewritten: renderer-only image |
| `docs/security.md` | macOS registered-LibreOffice registry read exception; agent-write protection for component folders | LibreOffice exception removed; renderer protection text stays; render-page isolation summary added |
| `docs/operations/platform-support.md` | `office_<os>_<arch>.tar.gz` artifact rows; "Windows has no LibreOffice download: install and register it yourself" | Office rows and the Windows register text removed |
| `docs/operations/sandbox-limitations.md` | "Document preview programs": LibreOffice's allowed reads | LibreOffice section removed; renderer text stays; Chrome render-page isolation documented |
| `docs/reference/built-in-tools.md` | 0 LibreOffice matches today (checked) | Checked for drift with the stage-2 description change (R2.3) |
| `docs/internal/architecture/ADR-090-built-in-agents-skills-and-visual-reading.md` | D5: LibreOffice ships as an optional installer component; native-component exception | Dated amendment: the Office half of the exception is removed |
| `docs/internal/architecture/ADR-024-cli-minimization.md` | Documents the `office register/unregister` commands | Office command rows removed or marked retired |
| `docs/internal/architecture/ADR-067-omnipus-knowledge-base-and-render-first-preview.md` | Historical: rejected "LibreOffice → PDF" alternative | Unchanged (history) |
| `docs/internal/specs/office-preview-spec.md` | The governing spec for today's converter | Dated amendment recording the removal (design §3.7) |
| `docs/internal/specs/office-library-pdf-route-spec.md` | The route's spec | Marked superseded with the route (spec-sync) |
| `docs/internal/specs/office-preview-agent-setup-spec.md` | #2035 setup-wording spec (register sentences) | Marked amended; its LibreOffice register sentences are gone with stage 3 |
| `docs/internal/specs/adr-090-agent-configuration-and-skills-spec.md`, `docs/internal/specs/adr-090-environment-setup-spec.md`, `docs/internal/specs/adr-090-environment-setup-delivery-plan.md`, `docs/internal/specs/adr-090-environment-setup-fable-5-1-review.md`, `docs/internal/specs/adr-090-generic-install-spec-review.md`, `docs/internal/specs/adr-090-implementation-status.md`, `docs/internal/specs/adr-090-visual-file-reading-spec.md` | ADR-090 records naming LibreOffice as a skill-named dependency / converter diagnostics | Reviewed per design §3.7 ("the ADR-090 environment-setup text on agent Office rendering is reviewed"); history stays history, current-behaviour sentences are corrected |
| `docs/internal/specs/adr-090-document-package-inventory.json` | Checksum record of the pinned upstream document packages and their Omnipus adaptations (records `elicify-office/SKILL.md`, `knowledge/*` checksums) | Stage 2 touch: when R2.11 edits SKILL.md/verify.md/xlsx-create.md, the recorded adaptation checksums are updated in the same change; stage 3: no further change expected |
| `docs/internal/specs/library-improvements-requirements-2026-08-21.md`, `docs/internal/specs/t11-documents-and-3p-agents-spec.md`, `docs/internal/specs/t11-documents-and-3p-agents-spec-full.md` | Historical founder quotes and rejected alternatives | Unchanged (history) |
| `tests/officepreview/CLOSED-ENV-PINS.md` | Documents the closed-environment pins for the real tests | Retired with the rig (renderer pins keep a home) |

Correction, 8 Dec 2026 (Chief Architect, 00:09Z): the Stage 3 sweep edits `elicify-office/SKILL.md` and `knowledge/docx-edit.md`, `xlsx-create.md` and `pptx-edit.md`, so their recorded checksums in `docs/internal/specs/adr-090-document-package-inventory.json` change in the same change (R2.11); the "no further change expected" in the `adr-090-document-package-inventory.json` row above no longer holds.

### C.6 Files that mention only the `office_` artifacts/routes (no LibreOffice name)

| File | What it does | Stage 3 action |
|---|---|---|
| `pkg/tools/preview_document.go` | The tool; `preview.IsOffice`-shaped branch | Stage 2 rewires; no name to remove |
| `src/components/library/preview/libraryPreviewKind.ts` (+ test) | Maps extensions to the `office` preview kind | Stage 1 owns the change; stage 3: no change |
| `src/lib/api/library.ts` | The SPA office-pdf client | Client removed with the route (R3.4) |
| `contracts/components/schemas/ErrorResponse.yaml`, `pkg/gateway/inboundschemas/ErrorResponse.yaml` | The `office_preview_*` codes | Removed with the route (R3.4) |
| `pkg/api/generated/openapi_types.gen.go`, `pkg/api/generated/office_pdf_route_contract_test.go`, `src/lib/api/generated/openapi-types.ts`, `src/lib/api/generated/schemas.ts` | Generated types/tests for the route (Go and TS) | Regenerated (R3.4) |
| `pkg/gateway/rest_library_office_pdf_cancel_premise_2035_test.go`, `library_source_read_test.go`, `inline_serving_test.go` | Route-side test packs | Deleted/trimmed with the route |
| `pkg/preview/functional_{boot,boundary_scope,data,policy}_linux_test.go`, `office_cache_test.go` | Functional/cache packs | Office rows removed with the converter |
| `pkg/sandbox/wu19_office_preview_{contract,instrument,pins,digest,scope}_test.go` | Closed-environment pins | CHANGED, not deleted: re-aimed onto the PDF renderer after the production deletion is final (CA ruling, 7 Dec 2026, corrects this row) |
| `pkg/sandbox/office_variant_c_scope_linux_test.go` | Variant C sandbox pack | KEPT as a regression guard (stops the old font and /etc/passwd reads from coming back); no delete row 57. The word sweep gets one named exemption for this file, reason "regression guard" (CA ruling, 7 Dec 2026 10:48Z, corrects this row) |
| `pkg/skills/inspector_contract_office_test.go` | Inspector-contract pack | No change expected (inspectors stay); checked for office-path quotes |
| `pkg/docextract/pdf_fix11_test.go` | Text-extraction budget tests | No change |
| `scripts/release/check-release-contents_test.bats` | The contents check's own tests | Updated with the script |

(The rig runner `scripts/office-preview-real/run-real-tests.sh` + `.test.sh` and `tests/officepreview/CLOSED-ENV-PINS.md` are covered in C.4.)

---

## Part D — Open questions for the Chief Architect

- **Q1 — Where does the tool result's text come from in the new Office branch?** Today it is extracted from the converted PDF (`pkg/tools/preview_document_result.go::previewTextForm`). Options: (a) reuse the pure-Go Office extractor read_file uses (`pkg/docextract/extract.go::ExtractBytes`) — works with and without Chrome, survives stage 3 unchanged; (b) keep no text in the tool result and rely on `read_file` (the design's flow diagram draws text as read_file's job, but §2b's "Returns after" says the tool returns "page images … plus text"). Recommendation: (a) — it satisfies both sentences and makes the no-Chrome case honest.
- **Q2 — Is there a per-call LibreOffice fallback in stage 2?** The design keeps LibreOffice installed "as a fallback" (stage 2 row) and keeps a per-format rollback after a failed gate (§1). If Chrome fails on a single call on a machine that has Chrome: honest failure (recommended — simplest, matches "no silent degrade") or one LibreOffice conversion attempt? Recommendation: honest failure; LibreOffice only as the operator-visible per-format rollback.
- **Q3 — The new `unavailable_reason` value name.** Something like `browser_missing`. Contract-first; both the schema and the hand-synced AsyncAPI copy change together.
- **Q4 — Image budget.** Screenshot long-edge cap, per-image bytes, per-call total, and how they interact with `DocumentPreview.LiveBytes()` and the page cache. Today's pdfium caps (`pkg/preview/service.go::MaxLongEdge`, protocol limits) are the natural reference.
- **Q5 — Excel "one page" definition.** A screenshot is viewport-sized; a 60,000-row sheet cannot be one picture. Options: first N rows per sheet + a stated note; per-screen stitching; or a row cap mirroring the stage-1 measurement. Needs a defined rule before the 20-slide test protocol is fixed.
- **Q6 — Word files with no stored page breaks.** docx-preview breaks only at stored breaks (design §2 components table), so such a file is one long flow. One picture of the whole flow is neither a page nor bounded. Needs the same treatment as Q5.
- **Q7 — Windows.** Package Chrome is deferred to Phase 4 and the managed download selects headless-shell on Windows (`pkg/tools/browser/installer.go::headlessShellBuild`, `pkg/tools/browser/package_chrome.go` comment); I did not verify a working Windows headless-shell render in this task (UNKNOWN). Stage 2's browser checks must include Windows, and stage 3 must not remove LibreOffice register guidance on Windows before pictures are proven there (Windows never had an office download, so today's Windows Office previews already depend on a person registering LibreOffice — after stage 3 they depend on Chrome).
- **Q8 — What limits concurrent Office renders, and what the office CI jobs become.** `maxOfficeRuns = 1` disappears with the converter; stage 2 needs an admission rule for Chrome renders (own cap vs the renderer slot). The office-only workflows need names/dispositions: pdfium-only rename vs trim (R3.8, Q8 merged here for one decision).
- **Q9 — Stale installs.** Whether the installer should delete a leftover `office/` folder and stale `system/components/office` registration on upgrade, or leave them inert (recommendation: installer removes them; one line in install.sh's re-run logic).
- **Q10 — Guard.** The repo's retired-surface pattern uses a `scripts/check-*.sh` guard; should stage 3 add a LibreOffice guard so the converter cannot return silently? (Recommendation: yes, cheap and consistent with the pattern.)
- **Q11 — PM overlap.** #2034/#2035 wording landings overlap these doc/skill changes (design §3.8); the PM sequences them.

---

## Evidence table

| Claim | Evidence | Certainty |
|---|---|---|
| Worktree at the brief's release commit | `git rev-parse HEAD` → `f5fa94e1d72285c1e58be81aaaa6703c886f9a8a`; clean status | Verified |
| Design v5 text (§2, 2b, 2c, 3, 5, 7) | downloaded `…/Office-preview-design-v5/index.html`, tag-stripped to `/tmp/design-v5.txt`, read in full | Verified |
| Chief Architect stage-1 brief + epic #2054 text | `gh api repos/elicify-ai/omnipus/issues/comments/7369674290 --jq .body`; `gh api repos/elicify-ai/omnipus/issues/2054 --jq .body` | Verified |
| Today's Office preview path is LibreOffice→PDF→pdfium+text | `pkg/preview/service.go::Service.Preview` (office branch), `pkg/preview/programs.go::officeConversion.run` (LibreOffice args lines 372–376) | Verified |
| Office admission slot = 1 | `pkg/preview/service.go::maxOfficeRuns` (line 38) | Verified |
| Tool result carries PDF/Pages/Text/thumbnails; thumbnails stored like screenshots | `pkg/tools/preview_document_result.go::DocumentPreview`, `buildResult`, `storeThumbnail`→`media.StoreBytes` | Verified |
| read_file extracts Office text in pure Go | `pkg/tools/filesystem.go::ReadFileTool.extractDocument` (line 869) → `pkg/docextract/extract.go::ExtractBytes` | Verified |
| 50 MiB / signature / OOXML main-type / encrypted checks | `pkg/tools/preview_document.go::precheck`, `readAll`; `pkg/tools/preview_document_result.go::signatureMatches`, `officeContentCheck` | Verified |
| Batch rules (20/call, default 10) | `pkg/tools/preview_document.go::parsePreviewPages`, `previewMaxPagesPerCall`, `preview.DefaultPages` | Verified |
| Contract enums today | `contracts/components/schemas/MediaPreview.yaml::unavailable_reason`; `contracts/openapi.yaml` line 11472 `getLibraryOfficePdf`; `ErrorResponse.yaml` office codes | Verified |
| Built-in Chrome exists and is doctor-checked (ADR-052) | `pkg/app/internal/doctor/command.go::checkBrowserPackageChrome`; `pkg/tools/browser/package_chrome.go`; `scripts/install.sh` chromium block | Verified |
| One Chrome per browsing key, created on first use | `pkg/agent/loop_browser.go::BrowserManagerForKey` (FR-001 comment) | Verified |
| chromedp drives the browser | `pkg/tools/browser/manager.go` imports (`chromedp`, "pure Go CDP") | Verified |
| Screenshot mechanism exists (`browser_screenshot`) | `pkg/tools/browser/tools.go::ScreenshotTool` (line 701) | Verified |
| Windows package Chrome deferred; headless-shell download path | `pkg/tools/browser/package_chrome.go` comment (line 162); `pkg/tools/browser/installer.go::headlessShellBuild` (line 476 area); `capability.go::selectDownloadBuild` (line 142) | Verified (code); Windows render **works** = Unknown (Q7) |
| Doctor office row + not-installed notice | `pkg/app/internal/doctor/preview.go::checkDocumentPreview`, `notInstalledNotice` | Verified |
| office register/unregister commands | `pkg/app/internal/components/command.go` (lines 10, 59–66); `pkg/app/app.go` line 488 | Verified |
| Install/packaging surfaces | `scripts/install.sh` (office download lines 162, 251–253, placement 445, host-libs 541–591); `.goreleaser.yaml` (lines 117–120, 194–197, 239–268); `docker/Dockerfile.goreleaser` (lines 14–33); workflows greps | Verified |
| Release contents requirements | `scripts/release/check-release-contents.sh` lines 74, 151–156, 186, 201 | Verified |
| Real-LibreOffice rig | `scripts/office-preview-real/*` headers; `real-tests.txt` line 1; `pins.env` `LIBREOFFICE_ARCHIVE` | Verified |
| filterMacSpellChecker only referenced by its own file + test | `rg -rn 'filterMacSpellChecker' pkg/` → `converter_registry.go`, `converter_registry_test.go` only | Verified |
| Inventory completeness (164 files) | sweep 1 `rg -il 'soffice|libreoffice'` → 140 files (`/tmp/lo-strict-u.txt`); sweep 2 `rg -il 'office_'` adds 24 (`comm -13` count) | Verified (list); per-file one-line roles for the ~70 test files = name + sampled header (Inferred, method stated in C's preamble) |
| Install.sh embeds office_ in artifact names (`office_${GOOS}_${GOARCH}`) | `scripts/install.sh` line 162 | Verified |
| ADR-090 amendment text to update | root `CLAUDE.md` line 100 and `AGENTS.md` line 100 (read) | Verified |
| Stage-2 gate and stage-3 gate wording | design v5 §5 stage table; epic #2054 | Verified |
| R2.9/R3.4 contract changes are the only wire changes found | design §3.2; sweeps found no other Office wire surface besides MediaPreview + the route | Inferred (design-cited; a stage-2 design pass confirms) |
| Test-file stage-3 dispositions | file names + sampled first-match lines (two batch dumps, this task) | Inferred — each deletion lands with the code it tests and the one-test-author rule; per-file re-check at implementation |
| **Self-check** | Re-read the full diff of this document against the done-criteria: plan-spec format present (stories, Given/When/Then, BDD with traces, test tables, boundary/error cases, R-prefixed requirements, open questions); inventory covers all 164 swept files across C.1–C.6; every code claim carries a file::symbol opened this task; no repo file changed (`git status` clean besides nothing staged — worktree read-only); UNKNOWNs marked (Windows render, per-file test roles, contract-completeness inference) | Verified |
