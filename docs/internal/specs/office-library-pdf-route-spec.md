# Feature Specification: Office files open in the Library through the PDF route (epic #2034, landing 1)

Status: Draft

> **Superseded 2026-12-06 (#2054 Stage 3).** The Library no longer opens Office files through a PDF conversion. The route `getLibraryOfficePdf`, its `office_preview_*` error codes and the LibreOffice conversion behind it are deleted; Word, Excel and PowerPoint open in the person's browser. This spec is kept as history only. Current behaviour: [office-preview-stage3-spec.md](office-preview-stage3-spec.md) and `docs/library.md`.

| | |
|---|---|
| **Created** | 2026-11-30 (backend-lead, plan-spec) |
| **Status** | Draft — awaits the Chief Architect's spec check (his check comes before the failing tests, chief brief) |
| **Epic** | elicify-ai/omnipus#2034 — Office files open in the Library through the PDF route |
| **Founder decision** | OF1 A — "for the open source version we go with the PDF route" (30 Nov 2026, #cross-team, message 1576893768953630802) |
| **Binding brief** | Chief Architect brief, issue comment 7274387099 (contract shape, reuse list and traps are DECIDED there; this spec does not redesign them) |
| **Design page** | "Office preview: a better design" (Chief Architect, 30 Nov 2026) — https://elicify-pod-docs.fly.storage.tigris.dev/d/sd4tF6nECQ_PsHYGRjxaJCWZ/Office-preview-a-better-design.html |
| **Code base** | `origin/release/v0.1.1` at **ef6845a5d** (the build the founder runs; every `file::line` below was read at that revision) |
| **Size** | Standard (real but non-structural work, built with tests in the same step; 3-reviewer gate at the cut) |
| **Landing** | Landing 1 only. Landing 2 (tool texts, `show_to_user` prompt line, doctor notice) is OUT of scope — §2.4. |

---

## 0. Bottom line

Omnipus can already turn a `.docx`, `.xlsx` or `.pptx` into a PDF (`pkg/preview`, built for the agent's `preview_document` tool), and the Library can already show PDFs (`LibraryPdfPreview`, PDF.js in its own canvas). Landing 1 joins the two: **one new read-only route** returns the PDF version of an Office file from the workspace, **one new Library kind** `office` renders it through the existing `LibraryPdfPreview`, and **one error card** tells the truth when it cannot (the Office component is not set up, the type is not supported — by extension **or by actual content** — the file is too large, the conversion timed out, or it failed). Nothing is stored; the conversion code, its limits, the separate LibreOffice process and the component lookup are reused unchanged; the Download button stays.

---

## 1. Inputs and decisions log (binding)

| ID | Source | Decision (binding for this spec) |
|---|---|---|
| OF1 | Founder, 30 Nov 2026 | **A**: the open-source version goes with the PDF route. Supersedes office-preview spec row LB ("the Library gains no Office preview", `docs/internal/specs/office-preview-spec.md:39`) for this landing. |
| Chief brief | issue comment 7274387099 | Two landings under founder rule Q38 (one usable piece per landing); landing 1 = route + contract + screen kind + missing-component card. Contract shape, reuse list and traps decided there. |
| Q38 | founder rule | One piece per landing; the spec is frozen when the build starts; the chief's spec check comes before the failing tests. |
| Greenfield | chief brief | Nothing stored, nothing to upgrade — no migration, no compatibility shim. |
| Reuse | chief brief | Conversion, limits, separate LibreOffice process and component lookup: all `pkg/preview`. PDF viewer: `LibraryPdfPreview`. Cache: in-memory, keyed by the hash of the **source file** (addendum point 4 — a conversion is not byte-for-byte the same each time, so a key on the converted PDF would never hit; the tool's own page cache documents exactly this drift for Office input, `pkg/preview/service.go:249-253`), style of `pkg/preview/cache.go`, **no disk cache**. |
| Simplest path | chief brief | One route, one screen kind, one error card. The Download button stays. |
| macOS honesty | office-preview spec FQ1 r2 (`docs/internal/specs/office-preview-spec.md:40`, AD-6 at `:148`) | macOS memory limit is best effort; no claim of a hard memory cap in UI or docs. Landing 1 keeps the docs truthful. |
| Vault files | chief brief | In scope, no question. A vault is an ordinary knowledge folder inside the workspace. |
| Chief addendum | issue comment 7275787644 (30 Nov 2026, after the Mac fact sheet `handoffs/office-in-library-fact-sheet-20261130.md`, commit bf4138c, release ef6845a5d) | Eight binding points, folded into §§2-13 below: (1) content-versus-extension check → 415; (2) one shared file locator, not two; (3) the 120 s budget includes queue wait, so a busy slot is 504 — no new code; (4) cache key = hash of the **source** file; (5) the PDF renderer is not needed on this route; (6) read-only: no fill/sign/save, no version/ETag write logic — failing test written first; (7) mail is unaffected (verified); (8) audit and Range: exactly what `/download` does today — the viewer fetches the whole file, so no Range. **Not adopted:** a `preview_kind` field on `LibraryEntry`; the fact sheet's alternative error names (`preview_renderer_unavailable`, a 429 busy code). The contract shape is unchanged. |

**Out of scope (Landing 2, gets its own short brief later; founder OF2/OF3/OF4 pending):** the two tool descriptions (`pkg/tools/preview_document.go:88-93` is still placeholder text owned by prometheus-prompt-engineer), the `show_to_user` rule line in the system prompt (`pkg/agent/context.go:639`), and the "not set up" notice in `omnipus doctor` (doctor's component findings live at `pkg/app/internal/doctor/preview.go:44-47` — unchanged by this landing). Also out of scope: LibreOffice packaging or signing (#1506), any change to conversion limits or code, a disk cache, a page-image Library route, a browser-side Office viewer.

---

## 2. Existing codebase context

All symbols were read at ef6845a5d in this worktree. GitNexus impact analysis was not available in this checkout (no index present), so the blast-radius column is a Grep-based caller sweep, labelled Inferred.

### 2.1 Symbols the feature calls (unchanged)

| Symbol | Role | Evidence |
|---|---|---|
| `pkg/preview.Service.Preview` | The agent tool path; its Office branch (`service.go:253-275`) builds `officeConversion` and runs it — **this branch's shape is what the new wrapper mirrors, not copies** | `pkg/preview/service.go:259-275` (brief cites 259-276; `res.PDF = pdf` lands at 276) |
| `pkg/preview.officeConversion` (type + `run`) | The LibreOffice conversion itself — unchanged | `pkg/preview/programs.go:231-239`, `:295-442` |
| `pkg/preview.Service.Admit(ctx, office bool)` | Admission slots: `maxRendererRuns = 2`, `maxOfficeRuns = 1` (`service.go:37-38`); office input takes the office slot too | `pkg/preview/service.go:123-163` |
| `pkg/preview.Shared()` | Gateway-wide preview service singleton | `pkg/preview/shared.go:24`; gateway precedent `pkg/gateway/rest_preview_retry.go:131` |
| `pkg/preview.Service.officeComponent` | Component lookup; `nil` caller roots is the precedented no-agent call (`ComponentStatus` does it) | `pkg/preview/service.go:532`; `:650` |
| `pkg/preview` limits | `MaxInputBytes = protocol.MaxInputPDF` = 50 MiB (`service.go:43-44`, `protocol/protocol.go:60`); `CallTimeout = 120 s` (`service.go:46`); conversion output cap `MaxInputConverted` = 200 MiB (`protocol/protocol.go:61`) | as cited |
| `library.Root.OpenFileForDownload` + `library.CleanRelPath` | The workspace/path rules the new route inherits verbatim | `pkg/gateway/rest_library.go:728-744` |
| `pkg/tools.officeContentCheck` | The agent tool's content-versus-extension check (`officeOK` / `officeEncrypted` / `officeMismatch`): OLE-header + `EncryptedPackage` sniff, then the `[Content_Types].xml` main-type match — the route repeats this check (addendum point 1) | `pkg/tools/preview_document_result.go:136-176`; called from `previewSource.readAll` (`pkg/tools/preview_document.go:347-362`, switch at `:356`) |
| `LibraryPdfPreview` | The PDF.js canvas viewer — reused with one new prop | `src/components/library/preview/LibraryPdfPreview.tsx` |
| `downloadLibraryFileVersioned` | The SPA's versioned `/download` fetch — stays the `pdf` kind's path | `src/lib/api/library.ts:853-882` |

### 2.2 Symbols the feature modifies

| Symbol | Change | Risk | Callers (Grep sweep — Inferred, no GitNexus in this checkout) |
|---|---|---|---|
| `pkg/gateway/rest_library.go::HandleLibrary` (the `switch sub`) | +1 case: `"office-pdf"` → new handler, GET only | LOW | Registered under the existing `/api/v1/library/` prefix route (`pkg/gateway/rest.go:792`); no new registration |
| `src/components/library/preview/libraryPreviewKind.ts::classifyLibraryEntry` (+ `LIBRARY_PREVIEW_KINDS`) | +1 kind `office`, extension-only, placed after the `audio` check and before the `base` check | MEDIUM | The complete caller set (addendum point 7, verified by Grep sweep): `LibraryPreviewPane.tsx:137`, `LibraryEntryRow.tsx:112`, `LibraryExplorer.tsx:465` — all Library components; the mail viewer (`src/components/workspaces/mail/`, e.g. `MailAttachmentViewer.tsx`) carries **zero** references, so no mail surface can change; the exhaustiveness guard at `LibraryPreviewPane.tsx:264-272` (a new kind reaching the default branch is a compile error); `libraryPreviewVariant.ts` consumes kinds — checked, no `office` variant needed (pane default) |
| `src/components/library/LibraryPreviewPane.tsx::renderBody` | +1 case `office` → `LibraryPdfPreview` with the office source | LOW | `LibraryExplorer.tsx` mounts the pane (library `CLAUDE.md`: pane is framed, no standalone route); the exhaustiveness guard at `:268-277` turns an unhandled kind into a compile error |
| `src/components/library/preview/LibraryPdfPreview.tsx` | +1 optional prop `source`; `canEdit` gate; byte-fetch branch | MEDIUM | Pane (`:186-187`), embedded PDF pages (`KbPdfPageEmbedMount.tsx:3` mounts the same component, default source) — default behaviour must stay byte-identical |
| `src/lib/api/library.ts` | +1 fetch fn for the office route | LOW | New caller only |
| `contracts/openapi.yaml` + `contracts/components/schemas/ErrorResponse.yaml` | +1 path; +5 documented codes | LOW | Regeneration via `scripts/gen-contracts.sh` (Makefile target `gen-contracts`) |

### 2.3 Relevant execution flows

| Flow | Relevance |
|---|---|
| Library download (`pkg/gateway/rest_library.go:716-782::handleLibraryDownload`) | The route this feature clones the **auth/workspace/path/byte-serving** rules from: `workspace.Exists` → 404; `path` query → 400; `CleanRelPath` → 400; `openLibraryRoot`; `OpenFileForDownload` → `mapLibraryErr`; `serveLibraryContent(..., forceAttachment=true)` |
| Preview retry (`pkg/gateway/rest_preview_retry.go:131-150`) | The precedent for **a gateway route driving `preview.Shared()`**: `svc == nil` → 503 (`:131-135`); admission taken before the source is read; `preview.CallTimeout` deadline covers the wait for a free slot (`:136-147`). Its file locator is the one being shared (addendum point 2): `locatePreviewRetrySource` (`:276-316` — mounts, `fspolicy` carve-out, `OpenRoot`, `OpenFileForDownload`) plus the 50 MiB bounded read (`:318-335`). Two things stay retry-only and must **not** ride into the shared helper or the office route: the recorded-file→Library-path mapping (`libraryRelForPreviewSource`, `:288-291`) with its version check → 409 (`:328-331`), and the renderer-ready check → 503 (`:149-150`, addendum point 5's exact contrast: the retry route needs the renderer, this route must not) |
| `preview_document` tool (`pkg/tools/preview_document.go:199-226, 325, 348-352`) | The admission-sharing partner (same `preview.Shared()`, same slots) and the size-check pattern (`MaxInputBytes` stat check + `LimitReader` read guard) |
| SPA PDF load (`LibraryPdfPreview.loadEffect.ts:217, 304`) | Errors surface as `setError(err.message)` — the one error card reuses this surface |

### 2.4 Execution flows deliberately NOT touched

`preview_document`'s tool flow, its page-image cache (`pkg/preview/cache.go`, keyed by the converted PDF's digest for Office input, `cache.go:15-23` + `service.go:249-253` — the deliberate **contrast** that motivates addendum point 4: the tool's key drifts when LibreOffice output differs between runs, which is why the new office cache keys on the source digest instead), the doctor findings, the agent prompt texts, the preview-token inline path (`rest_library_preview.go`), and `serveLibraryContent`'s shared byte helpers (the ETag comment at `rest_library.go:747-760` forbids a second copy in shared helpers — the new route sets no ETag at all, §4.3).

---

## 3. Contract (decided shape; backend-lead edits the spec files and regenerates)

### 3.1 Route

```
GET /api/v1/library/{workspace_id}/office-pdf?path=<file>
```

- Same **auth** (the `withUploadAuth(withRateLimit(configLimiter, …))` wrapper the `/api/v1/library/` prefix already carries, `pkg/gateway/rest.go:792` — no new registration, no new middleware), same **workspace** and **path rules** as `GET /api/v1/library/{workspace_id}/download`.
- Success: `200`, `Content-Type: application/pdf` (fixed, declared — no sniffing, no host MIME registry, FR-015 discipline), `Content-Disposition: attachment` with the source file's name (forceAttachment, the same posture as `download` — the authenticated Library path never serves inline; the bytes travel to PDF.js via `fetch`, where a disposition header governs navigation, not fetch — `LibraryPdfPreview.tsx:5-11`).
- **No ETag** and no conditional GET on this operation: the converted bytes have no stable version token, and the in-memory cache is the reuse mechanism. The `pdf` kind's ETag flow (`rest_library.go:747-768`) stays untouched on `/download`.
- Method: GET only; other methods → 405 (same shape as the `download` case, `rest_library.go:138-141`).

### 3.2 Error responses — the five new codes (chief brief, decided)

Errors use the existing envelope (`{"error": string, "code": string}` — `gen.ErrorResponse{Error, Code}`, written by `jsonErrCode`, `pkg/gateway/rest.go:669-676`).

| Code | Status | When | Message rule |
|---|---|---|---|
| `office_preview_not_set_up` | 503 | The Office component is unavailable for any reason: not installed, damaged, in an agent-writable folder, outside Omnipus's own folder, refused access, or `preview.Shared()` is nil | **One fixed sentence** naming the fix: it MUST contain `omnipus office register`. It MUST NOT embed the component problem's reason (`p.Reason`) or any path — the per-status variety in `pkg/preview/service.go:615-633::officeProblem` (e.g. `StatusUnsafe` embeds a folder path) never reaches the wire; the specific problem is logged server-side |
| `office_preview_unsupported_type` | 415 | The path's extension is not one of `.docx`, `.xlsx`, `.pptx` (case-insensitive), **or** the file's content is not what its extension claims: the tool's `officeContentCheck` answers `officeMismatch` (not an OOXML package, or a package of a different Office type) or `officeEncrypted` (password-protected — an OLE `EncryptedPackage`, not a readable Office document); addendum point 1. Both non-OK outcomes map to this one code — no distinction on the wire, the classified case is logged server-side | Names the three supported extensions; no path, no mime talk |
| `office_preview_too_large` | 413 | Input larger than the existing 50 MiB limit (`preview.MaxInputBytes`) | States the limit in plain words; no path |
| `office_preview_timed_out` | 504 | The conversion (including the wait for a free office slot) exceeded the existing 120 s limit (`preview.CallTimeout`) | Fixed sentence stating the time limit |
| `office_preview_failed` | 422 | The conversion failed for any other reason | **Says why** from a small fixed catalogue (below); never raw LibreOffice stderr — `filteredTail` (`pkg/preview/programs.go:530-536`) scrubs credentials but keeps up to 300 chars that can contain absolute paths, so stderr tails are server-log only |

Statuses/errors already defined by the inherited rules are unchanged and carry **no** new code: 400 (missing/invalid `path`), 401 (auth), 403 (path resolves outside the workspace tree, reserved internal locations), 404 (workspace, file or directory-named-by-path not found — `mapLibraryErr`, `rest_library.go:178-224`), 405, 500.

**No sixth code, by decision (addendum, "not adopted"):** the fact sheet's alternatives are rejected — there is no `preview_renderer_unavailable` code (a missing/broken renderer does not fail this route at all, §4.6) and no 429 "busy" code (a busy office slot is a wait inside the 120 s budget; past the deadline it is `office_preview_timed_out`, §4.4). The five codes above cover every case.

**422 message catalogue** (fixed; the classification happens in `pkg/preview`, §4.2):

| Conversion failure | Wire message |
|---|---|
| Scratch folder could not be prepared (`"conversion failed: scratch unavailable"`, `programs.go:302,308,313,317,335,410,416`) | "Omnipus could not prepare the conversion. Try again." |
| Memory limit exceeded (`"conversion failed: memory limit exceeded"`, `programs.go:503`) | "The conversion used too much memory." |
| Everything else — including `"…LibreOffice produced no readable PDF (…tail…)"` (`programs.go:432-441`), start failures, malformed output | "LibreOffice could not convert this file into a PDF." |

Exact sentence wording may be adjusted during implementation under the `omnipus-voice` rules; the tests pin the **rules** (fixed sentence, no path pattern, the named fix present where required), not every character.

### 3.3 Contract file edits (Hard Constraint #8, 5-step process)

1. `contracts/openapi.yaml`: new path `/library/{workspace_id}/office-pdf` beside `/library/{workspace_id}/download` (`contracts/openapi.yaml:10872-10936`), `get`, proposed `operationId: getLibraryOfficePdf` **[OPEN-3]**, tags `Library`, `BearerAuth`, parameters `workspace_id` + `path` mirroring the download operation; responses: `200` (`application/pdf`, binary; headers `Content-Disposition: attachment`), `400/401/403/404/500` as the existing `$ref`s, and `413/415/422/422/503/504` responses documented with the code table above (`ErrorResponse` schema).
2. `contracts/components/schemas/ErrorResponse.yaml`: the five codes join the `code` field's documented usage list (the established convention — the package-routes codes are documented the same way).
3. `scripts/gen-contracts.sh` (Makefile `gen-contracts`); commit the generated diff (`pkg/api/generated/`, `src/lib/api/generated/`) in the same atomic commit. No new schemas are introduced, so the generated diff is expected to be **empty**; `make verify-contracts` must stay green either way.
4. The handler/consumer uses generated types only (`gen.ErrorResponse` — already generated; no hand-written wire types).

---

## 4. Server behaviour

### 4.1 Route handler — `pkg/gateway/rest_library_office_pdf.go` (new file; dispatch case in `rest_library.go`)

Order of checks (each line's response identical to `handleLibraryDownload` unless stated):

1. `workspace.Exists` → 404 `workspace not found` (`rest_library.go:719-722`; the shared locator performs this, §4.6).
2. `path` query missing → 400 `path is required` (`:723-727`).
3. `library.CleanRelPath` → 400 `invalid path` (`:728-732`).
4. Open the file **through the shared source locator** (§4.6, addendum point 2 — not a second copy of these rules): the `fspolicy` build, `library.OpenRoot`, the protected-file carve-out check and `OpenFileForDownload` come from the one helper extracted from `locatePreviewRetrySource` (`rest_preview_retry.go:276-316`). Failures map as `download` maps them today: 500 on root/policy failure (`:734-737`, `:230-247` — os.Root-confined, so out-of-tree symlinks and reserved internal locations are refused exactly as for `download`), and `OpenFileForDownload` errors → 403/404 answered **before** the type check, matching `download`: a missing file 404s regardless of extension; a path naming a directory 404s.
5. Extension check — `strings.ToLower(filepath.Ext(rel))` ∈ {`.docx`, `.xlsx`, `.pptx`} (case-insensitive, matching the SPA's lowercasing in `libraryEntryExt`, `libraryPreviewKind.ts:62-66`), else **415 `office_preview_unsupported_type`**. Old binary formats (`.doc`, `.xls`, `.ppt`) and everything else → 415; a future widening is a new decision, not this landing.
6. Size check — `fi.Size() > preview.MaxInputBytes` → **413**; then read `io.ReadAll(io.LimitReader(f, preview.MaxInputBytes+1))` and re-check `len(data) > preview.MaxInputBytes` → **413** (the double guard mirrors `pkg/tools/preview_document.go:325, 348-352` and is race-tolerant: a file grown between stat and read still cannot exceed the cap). `preview.MaxInputBytes = protocol.MaxInputPDF = 50 MiB` (`pkg/preview/service.go:43-44`, `pkg/preview/protocol/protocol.go:60`).
7. **Content check (addendum point 1)** — on the bytes just read, run the tool's content-versus-extension check: `officeContentCheck(ext, data)` (`pkg/tools/preview_document_result.go:136-176`, exported additively for this call — the tool itself is unchanged). `officeMismatch` **or** `officeEncrypted` → **415 `office_preview_unsupported_type`**, the same code and message rule as step 5 (a password-protected file is an OLE `EncryptedPackage`, not a readable Office document — it is caught here, before any LibreOffice start; D-10 updated accordingly). This is the route repeating `previewSource.readAll`'s check (`pkg/tools/preview_document.go:347-362`), not new conversion logic.
8. **No renderer-component check (addendum point 5)** — the route MUST NOT consult the renderer component anywhere: PDF.js in the browser draws the pages, so the route needs only the Office component. This is the deliberate opposite of the retry route's own `svc.ComponentStatus().Renderer != "ready"` → 503 (`rest_preview_retry.go:149-150`), which stays where it is; the shared locator carries no renderer check. (The renderer *slot* inside `Admit(ctx, true)` is admission bookkeeping, not a component dependency — `pkg/preview/service.go:138-163`.)
9. `svc := preview.Shared()`; nil → **503 `office_preview_not_set_up`** (the `rest_preview_retry.go:131-135` posture).
10. Call `svc.ConvertOffice(ctx, adm, data, ext)` (§4.2) and map its outcome (§4.4).
11. Success: serve the returned PDF bytes with `Content-Type: application/pdf`, `Content-Disposition: attachment` (the source file's base name — reuse the existing RFC 6266 helpers `contentDispositionInline`/`contentDispositionAttachment`, `rest_library.go:703-714`), no ETag. No Range/If-Range handling: write the full body. Audit: none is added — the handler does exactly what `GET …/download` does today (`rest_library.go:716-782` contains no audit call; the route registers under the same prefix and middleware, `rest.go:792`), addendum point 8.

### 4.2 `pkg/preview.Service.ConvertOffice` — new thin wrapper (new file `pkg/preview/office_convert.go`)

The conversion code is **not** copied or changed (chief brief: "No new conversion code"). The wrapper composes the existing pieces exactly as `Service.Preview`'s Office branch does (`service.go:241-275`), stopping at the PDF:

1. `officeComponent(nil)` (no agent turn → nil caller write roots, the `ComponentStatus` precedent at `service.go:650`); any component problem → outcome **not set up** (detail from `officeProblem`'s failure logged, never sent — §3.2). This is the **only** component the wrapper ever resolves: the office branch it mirrors (`service.go:241-275`) touches `officeComponent` alone — `rendererComponent` is first consulted at `service.go:278`, after `res.PDF` exists, for page rendering, which the wrapper never reaches (addendum point 5, structurally guaranteed by stopping at the PDF).
2. Cache lookup (§4.3) — key = SHA-256 of the source bytes; hit → return the cached PDF **without taking any admission slot**.
3. `Admit(ctx, true)` — the office slot (`maxOfficeRuns = 1`) plus the renderer slot, the same admission `preview_document` takes (`service.go:144-163`). A hit never queues behind a LibreOffice run; a miss waits (the route's deadline covers the wait, `rest_preview_retry.go:136-141` shape).
4. `newCall(...)` scratch + `defer c.finish()` (`service.go:241-245`) — scratch folder lifecycle unchanged (`call_leaves_nothing_test.go` holds).
5. Build `officeConversion` exactly as `service.go:259-266` and `conv.run(ctx, data, ext)` (`:267-271`).
6. Success → put into the cache (entries larger than the cache budget are not stored, the `pageCache.put` rule at `cache.go:56-59`) → return bytes.

Outcome type: because `*failure` is unexported, the wrapper returns an **exported** outcome so the gateway can map it without reaching into `pkg/preview` internals: a small `ConvertOutcome` enum — `ConvertNotSetUp` / `ConvertTimedOut` / `ConvertCancelled` / `ConvertFailed` — plus a `SafeMessage` (the fixed wire sentence, §3.2) and a `Detail` string (server-log only). Exact names are the implementer's within this shape. The wrapper classifies: `officeComponent` problem → `ConvertNotSetUp`; `failStopped` + `context.DeadlineExceeded` (`programs.go:64-70::stopFailure`) → `ConvertTimedOut`; `failStopped` otherwise (request context cancelled — client gone) → `ConvertCancelled`; any `failProgram` → `ConvertFailed` with the catalogue's sentence. A `failDocument` escaping conversion itself is a defect and fails the classification test (conversion only produces `failProgram`/`failStopped` — every failure site in `programs.go:295-442` is `programFailure` or `stopFailure`).

### 4.3 In-memory office-PDF cache (new file `pkg/preview/office_cache.go`)

- Byte-bounded LRU in the style of `pkg/preview/cache.go::pageCache` (`cache.go:30-82`): one mutex, `container/list` order, byte accounting, eviction frees bytes; an entry larger than the budget is never stored.
- Key: the **source content's SHA-256** (`[32]byte`) — the hash of the **source file**, never of the converted PDF (addendum point 4). A conversion is not byte-for-byte the same each time (LibreOffice recalculates formulas on load — the tool's own page-cache key drifts for exactly this reason, `pkg/preview/service.go:249-253`), so a key on the output would never hit; a key on the source does. Content-keyed, not path-keyed, so two paths with byte-identical content share one entry (intended), and an edited file misses (no invalidation needed). A converter whose output differs between runs of the same input must still produce a cache hit on the second open (test T-23). No disk cache anywhere.
- Budget: `64 MiB`, fixed in code with no new setting (SETTLED by the Chief Architect, #cross-team 2026-11-30 10:35Z), mirroring `pageCacheBytes` (`cache.go:13`) so the gateway's preview-memory posture stays one reviewed number. (it is retained memory under the office spec's AD-6 budget discipline, `docs/internal/specs/office-preview-spec.md:140-148`).
- Lookup only after the calling request has authorized and read the source — the same rule as the page cache (`cache.go:15-17`), which the route satisfies by construction (§4.1 steps 1-7 precede step 9).
- Scope: the route only. `preview_document`'s own flow keeps its existing page cache and converts as it does today (explicit non-behaviour, §8.2).

### 4.4 Status mapping (route)

| Wrapper outcome | Route response |
|---|---|
| `ConvertNotSetUp` | 503 + `office_preview_not_set_up` + fixed sentence naming `omnipus office register`; `Detail` → gateway log |
| `ConvertTimedOut` | 504 + `office_preview_timed_out` + fixed sentence |
| `ConvertCancelled` | No response written (the client is gone; the request context is cancelled) |
| `ConvertFailed` | 422 + `office_preview_failed` + `SafeMessage`; `Detail` → gateway log |
| success | 200 `application/pdf` |

Request context: `deadline := time.Now().Add(preview.CallTimeout)`; admission wait and conversion run under it (`rest_preview_retry.go:136-147` shape) — the 120 s limit covers **both** the wait for a free office slot and the conversion, so a person and a converting agent cannot start unbounded LibreOffice runs (chief trap: concurrency).

**Busy slot → 504, no new code (addendum point 3).** There is one Office run at a time (`maxOfficeRuns = 1`, `pkg/preview/service.go:38`), shared with the tool, and `CallTimeout`'s own contract is "the whole-call budget **including queue wait**" (`service.go:46-47`). A request that finds the slot busy therefore queues, and if the slot stays busy past the 120 s deadline the answer is **504 `office_preview_timed_out`** — the same code, message and mapping as any other timeout (`Admit` returns `stopFailure` on the exceeded deadline, `service.go:138-163`; the wrapper classifies it `ConvertTimedOut`). There is **no** separate busy state, busy code or 429 (explicitly not adopted, §3.2), and within the deadline a queued request still converts and serves normally (D-17).

### 4.5 macOS memory-limit honesty note

The conversion runs under exactly the limits `preview_document` already runs under (AD-6 budget table, `docs/internal/specs/office-preview-spec.md:140-148`): on Linux, enforced data/stack/CPU limits; on macOS, best effort (FQ1 r2) — wall deadline, CPU and size caps, process-group kill. Every user-facing sentence this landing adds (docs, `§17`) states the macOS limit as best effort and **never claims a hard memory cap on macOS**.

### 4.6 One shared source locator (addendum point 2 — refactor)

`pkg/gateway/rest_preview_retry.go`'s file locator — `locatePreviewRetrySource` (`:276-316`) and its 50 MiB bounded read (`:318-335`) — is extracted **unchanged in behaviour** into one shared gateway helper (new file `pkg/gateway/library_source_read.go`; exact names are the implementer's). It already applies the Library's protected-file rules, mounts and file-access policy (`fspolicy.EffectiveFSPolicy`, the `IsCarveOut` guard, `library.OpenRoot`, `OpenFileForDownload`); the office route **uses it and does not copy it**.

- What the helper owns: workspace-existence gate, `fspolicy` build (500 on failure), `OpenRoot` (500 on failure), carve-out refusal (403 `not-in-library` posture), `OpenFileForDownload` (403/404 on refusal/missing), and the bounded `MaxInputBytes+1` read with the over-limit re-check.
- What stays **retry-route-only**, called by the retry route around the helper: the recorded-file→Library-path mapping (`libraryRelForPreviewSource`, `:288-291`) and `previewRetryExt` (`:337-339`), the recorded-version check → 409 `preview_retry_changed` (`:328-331`), and the renderer-ready check → 503 (`:146-147`).
- What the office route adds around the helper: its own `path` query parsing and `CleanRelPath` (§4.1 steps 2-3), then the extension, size and content checks (§4.1 steps 5-7). The helper carries **no** renderer check and no version check.
- Regression guard: the retry route's observable answers are pinned by T-24 before and after the extraction, and the existing retry suites stay green **unedited** (§10).

---

## 5. Screen behaviour

### 5.1 Library kind `office` — `src/components/library/preview/libraryPreviewKind.ts`

- `LIBRARY_PREVIEW_KINDS` (`:36-47`) gains `'office'`.
- `OFFICE_EXTS = new Set(['docx', 'xlsx', 'pptx'])` beside the other extension sets (`:54-60`).
- `classifyLibraryEntry` (`:74-93`): `if (OFFICE_EXTS.has(e)) return 'office'` placed **after** the two mime-driven image/video checks (`:77-78`) and the extension-only `html`/`pdf`/`audio` checks (`:80-82`), **before** the `base` check (`:88`) — the two load-bearing properties of the D15 note apply unchanged: purely additive (an entry classified today keeps its kind; the `TableDiffIsExactlyIntended` test, `libraryPreviewKind.test.ts:11`, is extended, not weakened) and extension-only (everything downstream is extension-derived; FR-015b forbids sniffing).
- Precedence consequence (intended, test-pinned): an `.docx` name with an `image/*` mime hint still classifies `image` (mime-driven checks come first — unchanged today-behaviour for every existing kind).

### 5.2 `src/components/library/LibraryPreviewPane.tsx`

`renderBody` gains `case 'office': return <LibraryPdfPreview workspaceId entry source="office-pdf" />` beside `case 'pdf'` (`:186-187`). `needsContent` (`:139-140`) is unchanged — the office kind fetches its own bytes (the content query stays for markdown/mermaid/text/html only). The exhaustiveness guard (`:268-277`: a new kind reaching `default` is `never`, a compile error; the runtime fallback is the download card) absorbs the new kind by the new case; the download-card fallback stays the `other`/default behaviour.

### 5.3 `src/components/library/preview/LibraryPdfPreview.tsx`

- New optional prop `source?: 'download' | 'office-pdf'`, default `'download'` — byte-identical behaviour for every existing caller (`pdf` pane case `:186-187`, embedded PDF pages via `KbPdfPageEmbedMount`). This is the brief's "fed by the new route instead of `/download`".
- Byte fetch: when `source='office-pdf'`, `fetchPdfBytes` (`:535`) calls the new `fetchLibraryOfficePdf(workspaceId, path, signal)` (`src/lib/api/library.ts`, sibling of `downloadLibraryFileVersioned`, `:853-882`: raw `fetch` with `credentials: 'include'`, abort passthrough, `ApiError.fromResponse`) instead of the versioned download fetch. The `download` source keeps `downloadLibraryFileVersioned` unchanged (regression-pinned).
- **The guarantee at `LibraryPdfPreview.tsx:5-11` is load-bearing and stays: a PDF never becomes a browser document.** The converted bytes are fetched and drawn into the canvas we own; no `<iframe src=…pdf>`, no browser viewer, and the route serves `attachment` besides (§3.1).
- **Edit mode is unavailable for the office kind, and with it all version/ETag write logic (addendum point 6)**: `canEdit` (`:1351`, `const canEdit = status === 'ready'`) becomes `status === 'ready' && source !== 'office-pdf'`. The converted PDF is derived data; the save path (`putLibraryContentBinary` → the source `.docx` path, `src/lib/api/library.ts:961`) must be unreachable, so no toolbar edit entry, no form fill, no signature for office. The gate is structural, not cosmetic: the office fetch returns **bytes only** and never captures a version token — the `download` source captures the response `ETag` as the save token (`downloadLibraryFileVersioned`, `library.ts:880-882`, `bareVersionToken(res)`), and the office fetch does not — so `handleSave`'s mandatory `expect_version` (founder ruling N2, "REQUIRED with no exemption") can never be satisfied on the office path. **A converted PDF must never be saved over the source `.docx`, and the office kind performs no version or ETag write of any kind** — no fill, no sign, no save, no token capture. View-only: page navigation, zoom, Retry — everything else identical. The failing test for this is written first (T-0, §10).
- **One error card**: load failures already surface through the load effect (`LibraryPdfPreview.loadEffect.ts:217`, `setError(err.message)`) — the office fetch throws an `ApiError` whose message is the server envelope's `error` field (the server's purpose-written plain sentence; `ApiError.fromResponse` otherwise substitutes generic text for known statuses — the recovery pattern is `getLibraryErrorMessage`, `src/components/library/libraryErrorMessage.ts`), and the code travels on the error for any programmatic need. No new card component; the existing error state with its Retry is the one card.

### 5.4 Download stays

Every existing download affordance is untouched: the entry row's DotsThree menu (the pane header's action strip was removed long ago — the "ONE header row" comment at `LibraryPreviewPane.tsx:284-296`) and the `other`-kind `LibraryDownloadCard` both keep downloading the **original** file from `/download`. An office entry can always be downloaded as itself; nobody downloads the converted PDF from this feature.

---

## 6. Files to change

| # | File (all paths repo-root) | Change | Anchor (read at ef6845a5d) |
|---|---|---|---|
| 1 | `contracts/openapi.yaml` | New path `/library/{workspace_id}/office-pdf` (get) beside the download operation | `:10872-10936` is the download op to mirror |
| 2 | `contracts/components/schemas/ErrorResponse.yaml` | Document the five codes in `code`'s usage description | the package-routes block is the style precedent |
| 3 | `pkg/api/generated/` + `src/lib/api/generated/` | Regenerated diff (expected empty) — same commit as 1-2 | `scripts/gen-contracts.sh`, `make verify-contracts` |
| 4 | `pkg/preview/office_convert.go` (new) | `Service.ConvertOffice` wrapper + exported outcome type | mirrors `pkg/preview/service.go:241-275` |
| 5 | `pkg/preview/office_cache.go` (new) | Content-hash byte-bounded LRU + budget const | style of `pkg/preview/cache.go:12-82` |
| 6 | `pkg/preview/service.go` | +1 cache field on `Service` (+ init where `cache: newPageCache(...)` is set) | `service.go:105-113` |
| 7 | `pkg/gateway/rest_library_office_pdf.go` (new) | `handleLibraryOfficePDF` — dispatch + query parsing + extension/size checks, then the shared locator (§4.6), the content check (§4.1 step 7), **no renderer-component check** (§4.1 step 8), no ETag/Range/audit beyond `download` | rules from `rest_library.go:716-782`; locator from `rest_preview_retry.go:276-335` |
| 8 | `pkg/gateway/library_source_read.go` (new) | The ONE shared source locator + bounded read extracted from the retry route (addendum point 2); used by both routes; no renderer check, no version check inside it | extracted from `rest_preview_retry.go:276-316` (locate) and `:318-335` (read) |
| 9 | `pkg/gateway/rest_preview_retry.go` | Locator + bounded read deleted, calls the shared helper; retry-only extras stay (`libraryRelForPreviewSource`, `previewRetryExt`, version→409, renderer→503); observable behaviour unchanged (T-24) | `:276-316`, `:318-335` (extracted); `:146-147` (renderer check stays) |
| 10 | `pkg/tools/preview_document_result.go` | `officeContentCheck` exported additively for the route's repeat of the check — the function body, the tool's flow and its descriptions are untouched (Landing-2 exclusions hold; `pkg/gateway` already imports `pkg/tools` in production, `pkg/gateway/approvals_consent.go:26`) | `:134-176` |
| 11 | `pkg/gateway/rest_library.go` | +1 dispatch case `"office-pdf"` (GET only) in `HandleLibrary`'s switch | after `case "inline-disposition"` (`:143-148`) |
| 12 | `src/lib/api/library.ts` | `fetchLibraryOfficePdf` — bytes only, **no version-token capture** (addendum point 6) | sibling of `:853-882`; `putLibraryContentBinary` at `:961` untouched |
| 13 | `src/components/library/preview/libraryPreviewKind.ts` | `office` kind + `OFFICE_EXTS` + check placement | `:36-47`, `:54-60`, `:80-88` |
| 14 | `src/components/library/LibraryPreviewPane.tsx` | `case 'office'` | beside `:186-187` |
| 15 | `src/components/library/preview/LibraryPdfPreview.tsx` | `source` prop, `canEdit` gate, fetch branch (no version token on the office path) | `:408-416` (props), `:1351` (`canEdit`), `:535` (`fetchPdfBytes`), `:5` (the guarantee — untouched) |
| 16 | `docs/library.md` | "What the preview shows" gains the office paragraph (drafted here, audited by docs-verifier) | `:100-114` |
| 17 | `docs/documents.md` | "What previews need" / limits gain the Library route + macOS honesty sentence | `:153`, `:311` |

Test files (RED first — §10): `pkg/gateway/rest_library_office_pdf_test.go` (new), `pkg/gateway/library_source_read_test.go` (new — the shared-locator/retry-parity regression), `pkg/preview/office_convert_test.go` (new), `pkg/preview/office_cache_test.go` (new), and the three SPA test files extended (`libraryPreviewKind.test.ts`, `LibraryPreviewPane.test.tsx`, `LibraryPdfPreview.test.tsx`).

---

## 7. User stories and acceptance scenarios

### US-1 — A person opens an Office file and sees its pages (P0)

A person browsing the Library clicks a `.docx`, `.xlsx` or `.pptx`. Today it falls through to a download card (`libraryPreviewKind.ts:91-92` → `other`); with this landing it renders like any other document preview — pages drawn by the same PDF.js canvas the `pdf` kind uses, from the server's PDF conversion of the file.

**Why this priority**: this is the founder's exact complaint ("it should show in the library like the other document previews") and OF1 A's whole point.
**Independent test**: gateway test with the fake converter (`tests/officepreview` fixture, the `preview_retry_fixture_office_test.go:54::newOfficeRetryFixture` pattern) — upload a fixture `.docx`, GET the route, assert 200 `application/pdf` + attachment disposition; SPA test that an office entry mounts `LibraryPdfPreview`.

1. **Given** a workspace with `report.docx` and a working Office component, **When** the person clicks it in the Library, **Then** the pane renders the converted pages in `LibraryPdfPreview` (canvas, not a browser viewer), with the file's name in the pane header.
2. **Given** the same file, **When** the person presses Download from the entry row menu, **Then** the downloaded bytes are the original `.docx` (from `/download`), not the converted PDF.
3. **Given** a `.xlsx` or `.pptx`, **When** the person clicks it, **Then** the same rendering happens (three extensions, one kind).
4. **Given** a file inside a vault folder, **When** the person clicks it, **Then** it renders exactly like any workspace file (vaults are ordinary workspace folders — chief brief).
5. **Given** the Office (LibreOffice) component registered but the PDF renderer component missing or broken, **When** the person clicks a `.docx`, **Then** it still renders (PDF.js in the browser draws the pages; the route needs only LibreOffice — addendum point 5; the retry route's renderer-ready refusal, `rest_preview_retry.go:149-150`, does not apply here).

### US-2 — The error card tells the truth (P0)

When the conversion cannot happen, the person gets **one** card, in plain words, that says what went wrong and — when the fix is theirs — names the fix. No blank pane, no generic "request failed", no leaked paths or file content.

**Why this priority**: cause 3 of the failure the founder hit was invisibility — nothing ever said the Office component was missing (design page, causes list).
**Independent test**: gateway table test over the five codes asserting status + envelope `code` + the message rules; SPA test that the server sentence lands verbatim in the error state.

1. **Given** the Office component is not registered, **When** a `.docx` is opened, **Then** the card says Office preview is not set up and names `omnipus office register`; status 503, code `office_preview_not_set_up`.
2. **Given** a `.txt` (or `.doc`, `.odt`, `.pdf`, `.rtf`) selected through the office route, **When** the fetch runs, **Then** 415 `office_preview_unsupported_type` naming `.docx`, `.xlsx` and `.pptx`.
3. **Given** a `.docx` of 50 MiB + 1 byte, **When** the fetch runs, **Then** 413 `office_preview_too_large`.
4. **Given** a conversion that exceeds 120 s (fake converter that stalls), **When** the fetch runs, **Then** 504 `office_preview_timed_out`.
5. **Given** a corrupt `.docx` that still opens as an OOXML package declaring the Word type (corrupt inside), **When** the fetch runs, **Then** 422 `office_preview_failed` with a fixed sentence that says why, with no file content and no absolute path in it. (A file that does not open as a package at all is the 415 case, US-2.7.)
6. **Given** any of the above, **When** the card shows, **Then** it is the same one error surface (`LibraryPdfPreview`'s error state) with Retry; no second card, no toast storm.
7. **Given** a file named `.docx` whose bytes are not an OOXML package (e.g. renamed text), **or** a password-protected `.docx`, **When** the fetch runs, **Then** 415 `office_preview_unsupported_type` (the content-versus-extension check, addendum point 1) — no LibreOffice process started, no separate code for the encrypted case.
8. **Given** the single office slot busy past the 120 s deadline (a conversion or an agent's `preview_document` holding it), **When** the fetch runs, **Then** 504 `office_preview_timed_out` — the queue wait is inside the budget (addendum point 3); there is no 429/busy code.

### US-3 — Opening twice does not convert twice (P1)

The converted PDF is cached in memory, keyed by the file's content, so re-opening an unchanged file is instant and LibreOffice runs at most once per content version.

**Why this priority**: the chief brief pins the cache ("same style as pkg/preview/cache.go") — resource safety, not the demo path; P1 because US-1/US-2 are usable without it.
**Independent test**: `pkg/preview` unit tests over the cache (hit/miss/eviction/budget) + a gateway test counting converter starts across two requests.

1. **Given** a file converted once, **When** it is requested again unchanged, **Then** no new LibreOffice start happens (converter-start counter unchanged) and the bytes are served.
2. **Given** two paths holding byte-identical files, **When** both are opened, **Then** one conversion serves both.
3. **Given** the file edited between opens, **When** it is re-opened, **Then** the new content is converted (content-hash miss, no staleness).
4. **Given** more cached content than the budget, **When** new entries arrive, **Then** the least-recently-used entries are evicted and total retained bytes stay within the budget.
5. **Given** a converter whose PDF output differs between runs of the same input (LibreOffice recalculates on load), **When** the same source is opened twice, **Then** the second open still hits the cache — the key is the **source** file's hash, never the converted PDF's (addendum point 4).

### US-4 — The Library's safety posture is unchanged (P1)

The new path adds no new browser-document surface, no write-back, no policy change: the converted PDF is never loaded as a browser document (`LibraryPdfPreview.tsx:5`), never served inline from the authenticated route, never saved back over the source file, and `preview_document`'s admission story stays intact.

**Why this priority**: every regression here is a security or data-integrity regression; the brief names two of these as traps.
**Independent test**: existing `LibraryPdfPreview` and library-route suites pass unchanged (regression dataset, §12), plus new assertions: attachment disposition on the office route; Edit controls absent for office; `preview_document` tests untouched and green.

1. **Given** an office file open in the pane, **When** the DOM is inspected, **Then** the bytes live in the canvas pipeline; there is no iframe/browser-PDF surface (existing silent-failure suite shape).
2. **Given** `source="office-pdf"`, **When** the toolbar renders, **Then** Edit/fill/sign is absent; the save path to the source file is unreachable; and there is no version or ETag write logic — no version token is captured, no `expect_version` can be produced, and **the converted PDF is never saved over the `.docx`** (addendum point 6; the failing test for this is T-0, written first in §10).
3. **Given** the office route's response headers, **Then** `Content-Disposition: attachment` and no ETag.
4. **Given** an agent runs `preview_document` on the same file while a person watches it in the Library, **Then** both go through the same single office slot; the tool's behaviour is otherwise unchanged.
5. **Given** the shared source locator extracted from the retry route (addendum point 2), **When** the retry route runs its cases (happy retry, not-in-library, version-changed, renderer-unavailable), **Then** every observable answer is unchanged — one locator, not two, and no behaviour drift.

### US-5 — Agents are unaffected by landing 1 (P1)

No tool description, prompt line or doctor notice changes (Landing 2). The only agent-visible delta is admission contention, which the existing 120 s deadline already covers.

1. **Given** the landed build, **When** `preview_document`'s description, the system prompt's `show_to_user` line, and `omnipus doctor` output are inspected, **Then** they are byte-identical to before (their landing-2 tests/anchors: `pkg/tools/preview_document.go:88-93`, `pkg/agent/context.go:639`, `pkg/app/internal/doctor/preview.go:44-47`).

---

## 8. Behavioural contract and boundaries

### 8.1 Behavioural contract (When/Then quick reference)

- When a `.docx`/`.xlsx`/`.pptx` inside the workspace (vaults included) is requested from the office route, the system serves the LibreOffice-converted PDF with 200, `application/pdf`, `attachment`.
- When the extension is anything else, the system answers 415 naming the three supported types.
- When the content is not what an Office extension claims (not an OOXML package, a different Office type, or password-protected), the system answers the same 415 before any process starts (addendum point 1).
- When the input exceeds 50 MiB, the system answers 413 before starting any process.
- When the Office component is missing/damaged/unsafe, the system answers 503 with a fixed sentence naming `omnipus office register`.
- When the conversion exceeds 120 s (including slot wait), the system answers 504 — a slot busy past the deadline is this same 504; there is no busy code (addendum point 3).
- When the PDF renderer is missing or broken, the route is unaffected — only the Office component matters here (addendum point 5).
- When the conversion fails otherwise, the system answers 422 with a fixed, path-free sentence; the classified detail goes to the server log.
- When the same content is requested again, the system serves the cached PDF without a new LibreOffice start and without consuming an admission slot.
- When the SPA classifies an office extension, it mounts `LibraryPdfPreview` against the office route, view-only, with the one error card on failure.
- When anything about the original file is downloaded, it is the original bytes from `/download`, unchanged.

### 8.2 Explicit non-behaviours (the system must not…, because…)

1. …load the converted PDF as a browser document (no `iframe src`, no inline disposition on this route) — `LibraryPdfPreview.tsx:5-11`'s guarantee and FR-003g's attachment discipline; a navigation to these bytes must download, not render.
2. …write converted bytes back to the source file (the save path is putLibraryContentBinary → the `.docx` path, `library.ts:961`) — the conversion is derived data; a save would corrupt the user's document. The office kind also runs **no version or ETag write logic**: no version token is captured on the office fetch (contrast `library.ts:880-882`), so the mandatory `expect_version` can never be produced — addendum point 6, and the never-saved-over guarantee is tested first (T-0).
3. …search the PATH for LibreOffice or auto-register it — a founder security decision (F-1…F-7, design page §c); only registration or the packaged folder locates the component.
4. …return component-problem reasons, LibreOffice stderr, scratch paths or any absolute path in an error message — `filteredTail` output and `officeProblem`'s `p.Reason` can contain absolute paths; they are server-log only.
5. …cache to disk — chief brief: in-memory, style of `pkg/preview/cache.go`, no disk cache; converted bytes must not outlive the process.
6. …change the conversion, its limits, its separate process or the component lookup — the chief brief forbids new conversion code; every limit is the existing one.
7. …change `preview_document`, its descriptions, the prompt line or doctor — Landing 2 (§1).
8. …serve Range requests or an ETag on the office route — no version token exists for derived bytes, and conditional-GET machinery on shared helpers is explicitly forbidden (`rest_library.go:747-760`). Range support is not needed: the SPA viewer fetches the **whole file** — `downloadLibraryFileVersioned` is a plain `fetch` with no Range header (`src/lib/api/library.ts:853-882`, `res.arrayBuffer()` at `:880`) and `fetchPdfBytes` returns the entire body (`LibraryPdfPreview.tsx:535-546`); no `Range` appears anywhere in the SPA fetch path. Audit: the route does what `GET …/download` does today — nothing more; `download`'s handler (`rest_library.go:716-782`) contains no audit call, and the route registers under the same prefix and middleware with no addition (addendum point 8).
9. …add settings, config fields or policies — chief brief: "No other new field and no new setting."
10. …use the office route for `.pdf` files — PDFs already have the native `pdf` kind; the route is office-only (415).
11. …let a cache hit skip the component check — a cached PDF must not mask a broken component; the person's card must still tell the truth (§4.2 step 1 precedes the cache).
12. …treat `.doc`, `.xls`, `.ppt` (legacy binary formats) as supported — the decided scope is exactly the three OOXML types; widening is a new decision.
13. …change any mail surface — `classifyLibraryEntry` is used only by Library components (`LibraryEntryRow.tsx:112`, `LibraryExplorer.tsx:465`, `LibraryPreviewPane.tsx:137`); the mail viewer (`src/components/workspaces/mail/`) does not use it (addendum point 7, verified by sweep).
14. …introduce a sixth error code, a `preview_kind` field on `LibraryEntry`, a 429 busy code or a `preview_renderer_unavailable` code — all explicitly not adopted (addendum, "not adopted"): the screen classifies by extension, the busy case is a 504, and a missing renderer never fails this route.

### 8.3 Integration boundaries

| Boundary | In/out | Contract | Failure behaviour | Dev approach |
|---|---|---|---|---|
| LibreOffice (via `pkg/preview` launcher) | bytes in → PDF out | unchanged conversion; 50 MiB in / 120 s / memory+CPU limits; separate process, scratch removed | `failProgram`/`failStopped` → 422/504 mapping; component problems → 503 | real fake-converter fixtures (`tests/officepreview`); no real LibreOffice in unit tests |
| Gateway ↔ SPA | JSON envelope errors; `application/pdf` bytes | `gen.ErrorResponse` + the five codes; attachment disposition | `ApiError.fromResponse` → card | generated types only |
| SPA ↔ PDF.js | ArrayBuffer in → canvas out | existing worker-pool/laziness/hardening (D15.7) — untouched | existing error surfaces | existing component |

---

## 9. BDD scenarios

Format: one action per When; `Traces to:` names the User Story + Acceptance Scenario. Categories: HP happy path, AP alternate, EP error, EC edge.

- **S-1 (HP)** Traces to US-1.1 — Given a workspace containing a valid `report.docx` and a working Office component, When the person clicks the file in the Library, Then the pane renders its pages inside `LibraryPdfPreview`'s canvas, And the pane header shows the file name.
- **S-2 (HP)** Traces to US-1.3 — Given files `q.xlsx` and `deck.pptx`, When each is clicked, Then each renders through the same office kind and viewer.
- **S-3 (HP)** Traces to US-1.4 — Given `vaults/research/notes.docx` (a file inside a vault folder), When it is clicked, Then it renders like any workspace file.
- **S-4 (AP)** Traces to US-1.2 — Given any office file open in the pane, When the person uses the entry row's Download, Then the bytes served come from `/download` and equal the original file.
- **S-5 (EP)** Traces to US-2.1 — Given no registered Office component, When the office route is called for a `.docx`, Then the response is 503 with envelope code `office_preview_not_set_up`, And the message names `omnipus office register`, And the message contains no absolute-path pattern.
- **S-6 (EP)** Traces to US-2.2 — Given a workspace file `notes.txt`, When the office route is called with its path, Then 415 `office_preview_unsupported_type`, And the message names `.docx`, `.xlsx` and `.pptx`.
- **S-7 (EP)** Traces to US-2.3 — Given `big.docx` of exactly 50 MiB + 1 byte, When the office route is called, Then 413 `office_preview_too_large`, And no LibreOffice process was started.
- **S-8 (EP)** Traces to US-2.4 — Given a converter fixture that stalls past 120 s, When the office route is called, Then 504 `office_preview_timed_out`, And the office slot is released afterwards (a following conversion succeeds).
- **S-9 (EP)** Traces to US-2.5 — Given a corrupt `.docx` that still opens as an OOXML package declaring the Word type, When the office route is called, Then 422 `office_preview_failed`, And the message is the fixed generic conversion sentence, And the response contains no file content and no absolute path.
- **S-10 (EP)** Traces to US-2.6 — Given any office-route error, When the SPA renders the pane, Then exactly one card shows the server's sentence with Retry, And no additional toast or second card appears.
- **S-11 (EC)** Traces to US-3.1 — Given a file converted once, When the same path is requested again with unchanged content, Then the converter-start count is unchanged and the bytes match the first response.
- **S-12 (EC)** Traces to US-3.2 — Given `a/report.docx` and `b/copy.docx` with byte-identical content, When both are requested, Then exactly one conversion happened.
- **S-13 (EC)** Traces to US-3.3 — Given a file converted, then edited on disk, When it is requested again, Then a new conversion runs and the served bytes differ from the cached ones.
- **S-14 (EC)** Traces to US-3.4 — Given cached entries exceeding the budget, When a new conversion result is stored, Then LRU entries are evicted and retained bytes stay within budget, And an entry larger than the budget is not stored.
- **S-15 (EC)** Traces to US-4.1 — Given an office file rendered in the pane, When the page is inspected, Then the bytes are drawn in the owned canvas with no iframe/browser-PDF surface, And the route response carried `Content-Disposition: attachment` and no ETag.
- **S-16 (EC)** Traces to US-4.2 — Given `source="office-pdf"`, When the toolbar renders, Then no Edit/fill/sign control exists, And the save-to-source path is unreachable.
- **S-17 (AP)** Traces to US-4.3 — Given an agent previews the same file via `preview_document` while the Library holds it, When both run, Then both use the shared admission (at most one LibreOffice run), And the tool's result format is unchanged.
- **S-18 (EC)** Traces to US-4.3 — Given a request whose client disconnects mid-conversion, When the request context cancels, Then the wrapper classifies it cancelled, no error body is written, And the slot is released.
- **S-19 (EC)** Traces to US-1.1 — Given `Report.DOCX` (uppercase extension), When it is clicked, Then the office kind classifies it and the route serves it (case-insensitive extension matching on both sides).
- **S-20 (EC)** Traces to US-5.1 — Given the landed build, When `preview_document`'s description, the `show_to_user` prompt line and doctor output are diffed against the pre-landing build, Then they are identical.
- **S-21 (EP)** Traces to US-4.3 — Given the library routes' existing rules, When the office route is called with a missing `path`, a traversal path, an out-of-root symlink, a directory, or an unknown workspace, Then it answers 400/400/403/404/404 respectively — byte-identical messages to `download`'s answers for the same inputs.
- **S-22 (EC)** Traces to US-2.3 — Given a file whose size grows between stat and read past 50 MiB, When the route reads it, Then the `LimitReader` guard still answers 413 (no torn over-limit conversion).
- **S-23 (EP)** Traces to US-2.7 — Given `fake.docx` whose bytes are plain text (not an OOXML package), and given `secret.docx` that is a password-protected OLE `EncryptedPackage`, When the office route is called for each, Then each answers 415 `office_preview_unsupported_type` naming the three extensions, And no LibreOffice process was started, And the two cases are not distinguished by any extra code. (CA 2026-11-30 10:51Z: one code, two fixed sentences. Wrong extension names the three types. Content check failed says exactly "This file can't be previewed: it is not a readable .docx, .xlsx or .pptx. It may be password-protected or damaged.".)
- **S-24 (EP)** Traces to US-2.8 — Given a stalled conversion holding the single office slot past the 120 s deadline, When a second office request arrives, Then it waits inside the budget and answers 504 `office_preview_timed_out` with the fixed sentence, And no 429/busy code or new code exists, And the slot is released afterwards (a following conversion succeeds).
- **S-25 (HP)** Traces to US-1.5 — Given the Office component registered and the PDF renderer component absent (`tests/officepreview.Service(t, true, false)`), When a `.docx` is requested, Then the route serves the converted PDF (200) — a missing or broken renderer does not fail this route.
- **S-26 (EC)** Traces to US-3.5 — Given a converter fixture that returns different PDF bytes on each run of the same input, When the same source is converted twice, Then the second open is a cache hit with one conversion total (the key is the source file's hash, not the converted output).
- **S-27 (AP)** Traces to US-4.5 — Given the retry route running through the shared source locator after the extraction, When its cases run (happy retry, not-in-library, source version changed, renderer unavailable), Then every status, code and body is identical to before the refactor, And the office route serves through the same helper.
- **S-28 (EC)** Traces to US-4.2 — Given an office file rendered with `source="office-pdf"`, When the component's write surface is inspected, Then no version token was captured, `canEdit` is false, no Edit/fill/sign control exists, and no request path can PUT the converted bytes over the source `.docx` (no version or ETag write logic — addendum point 6).

---

## 10. TDD plan — the failing tests to write first (RED before GREEN)

One author owns this list (qa-lead RED pack for feature-size work per the team rules; in standard-size work the implementer writes them with the code and CHECK is a separate instance). Order: unit → integration → E2E. Every test asserts from the spec, not from the implementation. **T-0 is deliberately first in this table** — the chief addendum (point 6) orders the read-only write-guard failing test ahead of the rest: "write a failing test for that first".

| Order | Test name | Level | Traces to | FRs | Fails until |
|---|---|---|---|---|---|
| T-0 | SPA `LibraryPdfPreview.test.tsx` — `office write guard`: with `source="office-pdf"`, no version token is captured, `canEdit` is false, no Edit/fill/sign control renders, and no PUT (`putLibraryContentBinary` / `expect_version`) can be issued over the source `.docx` — fetch is spied so any non-GET to the library API fails the test (absorbs the former T-17) | Unit | S-28, S-16 | FR-019, FR-026 | prop/write-guard doesn't exist |
| T-1 | `pkg/preview` — `TestOfficeCache_PutGetEvictBudgetRespected` (new `office_cache_test.go`) | Unit | S-14 | FR-012 | cache type doesn't exist |
| T-2 | `pkg/preview` — `TestOfficeCache_OverwideEntryNotStored` | Unit | S-14 | FR-012 | cache type doesn't exist |
| T-3 | `pkg/preview` — `TestServiceConvertOffice_SuccessUsesExistingConversionPath` (fake converter, `tests/officepreview` fixtures) | Unit | S-1 | FR-002, FR-013 | wrapper doesn't exist |
| T-4 | `pkg/preview` — `TestServiceConvertOffice_Classification` (table: component problem → not-set-up; deadline → timed-out; client cancel → cancelled; conversion failure → failed with catalogue sentences; asserts a `failDocument` from conversion is impossible) | Unit | S-5, S-8, S-9, S-18 | FR-004, FR-005, FR-006, FR-009, FR-010 | wrapper doesn't exist |
| T-5 | `pkg/preview` — `TestServiceConvertOffice_CacheHitSkipsAdmissionAndStart` (converter-start counter unchanged on second call) | Unit | S-11 | FR-011, FR-012 | wrapper/cache don't exist |
| T-6 | `pkg/gateway` — `TestLibraryOfficePDF_HappyPath` (fixture `.docx` through the real dispatch; asserts 200, `application/pdf`, `attachment` filename, body bytes) — the `newOfficeRetryFixture` pattern (`pkg/gateway/preview_retry_fixture_office_test.go:54`) | Integration | S-1 | FR-001, FR-002 | route not implemented |
| T-7 | `pkg/gateway` — `TestLibraryOfficePDF_ErrorCodesTable` (five rows: 503/415/413/504/422; each asserts status, envelope `code`, and the message rules — 503 contains `omnipus office register`; 415 names the three extensions; 413 states the limit; 504 states the time; 422 is one of the fixed catalogue sentences; **all** rows assert no absolute-path pattern against the message) | Integration | S-5…S-9 | FR-004…FR-010 | route not implemented (CA 2026-11-30 10:51Z: one code, two fixed sentences. Wrong extension names the three types. Content check failed says exactly "This file can't be previewed: it is not a readable .docx, .xlsx or .pptx. It may be password-protected or damaged.".) |
| T-8 | `pkg/gateway` — `TestLibraryOfficePDF_PathRulesMatchDownload` (missing path → 400; traversal → 400; symlink out → 403; missing file → 404; directory → 404; unknown workspace → 404; POST → 405; messages identical to `download`'s) | Integration | S-21 | FR-001, FR-020 | route not implemented |
| T-9 | `pkg/gateway` — `TestLibraryOfficePDF_VaultFileServes` | Integration | S-3 | FR-001, FR-022 | route not implemented |
| T-10 | `pkg/gateway` — `TestLibraryOfficePDF_SizeBoundaries` (50 MiB exactly converts; +1 → 413; grow-between-stat-and-read → 413 via the read guard) | Integration | S-7, S-22 | FR-008 | route not implemented |
| T-11 | `pkg/gateway` — `TestLibraryOfficePDF_CacheSecondOpenSingleConversion` (two requests, one converter start; then edit the file, third request reconverts) | Integration | S-11, S-13 | FR-011, FR-012 | route+cache not implemented |
| T-12 | `pkg/gateway` — `TestLibraryOfficePDF_NoETagNoRange` (headers: no ETag; `Range` ignored → full body) | Integration | S-15 | FR-003, FR-018 | route not implemented |
| T-13 | SPA `libraryPreviewKind.test.ts` — `classifyLibraryEntry — office kind` (docx/xlsx/pptx; `.DOCX` uppercase; `report.docx` with `image/*` mime stays `image`; **the TableDiff test is extended so the intended diff includes exactly this kind and nothing else**) | Unit | S-2, S-19 | FR-015 | kind doesn't exist |
| T-14 | SPA `LibraryPreviewPane.test.tsx` — office entry mounts `LibraryPdfPreview` (not the download card); loading state first | Unit | S-1 | FR-016 | case doesn't exist |
| T-15 | SPA `LibraryPdfPreview.test.tsx` — `source="office-pdf"` fetches `/library/{id}/office-pdf?path=…` (mock fetch asserts the URL and `credentials: 'include'`); default source still fetches `/download` (regression half) | Unit | S-1, S-15 | FR-017, FR-018 | prop doesn't exist |
| T-16 | SPA `LibraryPdfPreview.test.tsx` — office error card: a 503 envelope body renders the server sentence verbatim as the error text with Retry; Retry re-issues the same request once | Unit | S-5, S-10 | FR-021, FR-005 | fetch fn/prop don't exist |
| T-18 | SPA `src/lib/api` — `fetchLibraryOfficePdf` builds the URL, parses the envelope (`error` → message, `code` → ApiError code), abort passthrough, network error → existing message; returns **bytes only, no version token** | Unit | S-10, S-28 | FR-021, FR-019 | fn doesn't exist |
| T-19 | `contracts` — `make verify-contracts` green on the committed generated diff; the openapi path parses with all six error statuses referenced | Integration | §3.3 | FR-014 | contract not edited |
| T-20 | `pkg/gateway` — `TestLibraryOfficePDF_ContentMismatch415` (`fake.docx` = text bytes → 415; password-protected fixture → 415; assert no converter start; the content-failed sentence, not the extension sentence) | Integration | S-23 | FR-007, FR-026 | no content check (CA 2026-11-30 10:51Z: one code, two fixed sentences. Wrong extension names the three types. Content check failed says exactly "This file can't be previewed: it is not a readable .docx, .xlsx or .pptx. It may be password-protected or damaged.".) |
| T-21 | `pkg/gateway` — `TestLibraryOfficePDF_BusySlotTimesOut504` (stalled conversion holds the office slot; a second request past the deadline → 504 `office_preview_timed_out`, fixed sentence, no 429/busy code; slot released afterwards) | Integration | S-24 | FR-009 | busy path not pinned |
| T-22 | `pkg/gateway` — `TestLibraryOfficePDF_MissingRendererStillServes` (`tests/officepreview.Service(t, true, false)` — renderer component absent → 200 PDF, not 503) | Integration | S-25 | FR-027 | no such guarantee |
| T-23 | `pkg/preview` — `TestOfficeCache_KeyIsSourceHash` (converter fixture returns different bytes per run; second `ConvertOffice` of the same source is a hit — proves the key is not derived from the output) | Unit | S-26 | FR-012 | cache doesn't exist |
| T-24 | `pkg/gateway` — `TestLibrarySourceLocator_RetryRouteParity` (new `library_source_read_test.go`: through the shared helper, the retry route answers exactly as before — happy retry 202/200, not-in-library 403, source-version-changed 409, renderer-unavailable 503; characterisation written before the extraction) | Integration | S-27 | FR-028 | helper doesn't exist |

**Existing tests that must keep passing unchanged** (they are the regression tripwire, not to be edited): `pkg/gateway/rest_library_stage0_test.go::TestLibraryDownload_ContentDispositionRFC6266` (`:289`), the inline-disposition and reserved-location suites, the **existing preview-retry route suites** (the point-2 refactor must leave them green, unedited — T-24 pins the parity on top), `LibraryPdfPreview.test.tsx` + `LibraryPdfPreview.silentFailures.test.tsx` + `LibraryPdfPreview.variant.test.tsx`, `libraryPreviewKind.test.ts`'s TableDiff (extended additively only), and the whole `preview_document` tool suite.

---

## 11. Test datasets (boundaries)

| Dataset row | Input | Expected | Traces to |
|---|---|---|---|
| D-1 | valid minimal `.docx` fixture (`tests/officepreview/fixtures.go`) | 200 PDF | S-1 |
| D-2 | valid `.xlsx` / `.pptx` fixtures | 200 PDF | S-2 |
| D-3 | `Report.DOCX` (uppercase) | 200 PDF (case-insensitive) | S-19 |
| D-4 | `notes.txt`, `old.doc`, `old.xls`, `old.ppt`, `page.odt`, `doc.rtf`, `file.pdf`, extensionless name | 415 `office_preview_unsupported_type` | S-6 |
| D-5 | `.docx` of exactly 50 MiB (`MaxInputBytes`) | conversion attempted (200 or 422 from conversion — size gate passes) | S-7 boundary |
| D-6 | `.docx` of 50 MiB + 1 byte | 413 before any process start | S-7 |
| D-7 | file mutated to > 50 MiB between stat and read | 413 from the read guard | S-22 |
| D-8 | 0-byte `.docx` | 415 `office_preview_unsupported_type` — not a zip/OOXML package (`officeMismatch`, addendum point 1); no conversion runs (revised from 422) | S-23 |
| D-9 | corrupt/truncated `.docx` | 415 when the bytes do not open as an OOXML package or declare another Office type (content check); 422 with the generic sentence when the package opens and declares Word but is corrupt inside (LibreOffice produces no readable PDF) | S-9, S-23 |
| D-10 | password-protected `.docx` | 415 `office_preview_unsupported_type` — the content check (addendum point 1) catches the OLE `EncryptedPackage` before conversion (revised from 422: it is not a readable Office document, and LibreOffice never starts) | S-23 |
| D-11 | converter fixture: immediate failure / stall > deadline / exit-81 double-start | 422 generic / 504 / 200 after retry (existing two-start behaviour, `programs.go:380-400`) | S-8, S-9 |
| D-12 | path: `""`, `../../etc/passwd`, symlink → outside root, `sub/` (directory), nonexistent, unknown workspace | 400 / 400 / 403 / 404 / 404 / 404 — messages identical to download | S-21 |
| D-13 | vault file path (`<vault>/file.docx`) | 200 PDF | S-3 |
| D-14 | same bytes at two paths | one conversion, two 200s | S-12 |
| D-15 | same path, bytes edited between requests | second request converts anew | S-13 |
| D-16 | cache over budget (entries summing past the budget) | LRU eviction; budget held; oversized entry refused | S-14 |
| D-17 | concurrent second request during a conversion, slot freed within the deadline | waits on admission inside the 120 s budget, then serves (the boundary pair is D-24: still busy at the deadline → 504) | S-11, S-17 |
| D-18 | client disconnect mid-conversion | cancelled outcome, no body, slot released | S-18 |
| D-19 | `.docx` name carrying an `image/*` mime hint in the listing | SPA classifies `image` (mime precedence unchanged) | T-13 |
| D-20 | `preview_document` on the same file while the Library holds a conversion | tool result unchanged; shared single office slot | S-17 |
| D-21 | `fake.docx` = text bytes; `secret.docx` = password-protected OLE `EncryptedPackage`; a `.docx` that is really a `.pptx` package | all → 415 `office_preview_unsupported_type`, no converter start | S-23 |
| D-22 | converter fixture whose PDF output differs every run, same input | second open = cache hit, one conversion total (source-hash key) | S-26 |
| D-23 | office component registered, renderer component absent (`Service(t, true, false)`) | 200 PDF (renderer absence changes nothing) | S-25 |
| D-24 | office slot held by a stalled conversion past the 120 s deadline | second request → 504 `office_preview_timed_out`, no busy code | S-24 |
| D-25 | retry-route source grown past 50 MiB between record and retry | 409 `preview_retry_changed` — unchanged through the shared read (locator boundary) | S-27 |

---

## 12. Regression impact

The feature modifies two existing decision points (`classifyLibraryEntry`, `HandleLibrary`'s dispatch) and one shared component (`LibraryPdfPreview`), so:

1. **Preserved behaviours**: every existing `classifyLibraryEntry` outcome (mime-driven image/video first; html/pdf/audio/base/markdown/mermaid/text/other by extension; `is_text_editable` fallback — and no mail surface changes at all, §8.2.13); the `pdf` kind's byte path (`downloadLibraryFileVersioned` → `/download`, ETag flow untouched); the download route and its Content-Disposition/ETag behaviour; the **preview-retry route end to end** (the locator extraction, addendum point 2, must not move a single observable answer); `preview_document` end to end; the pane's `needsContent` set.
2. **Existing tests that must pass unchanged**: listed at the end of §10. None may be edited to pass; a test that turns red is a blocked report, not a tweak (own-tests rule).
3. **New regression tests**: T-15's default-source half (the `pdf` kind still hits `/download`), T-13's extended TableDiff (proves the classification diff is exactly the office kind), T-8's message-equality column (proves the inherited path rules did not drift from `download`), T-24 (proves the retry route's answers are byte-identical through the shared locator), and T-0 (proves the office path can never write).
4. **Accepted contention delta (honest note)**: the single office slot (`maxOfficeRuns = 1`, `pkg/preview/service.go:38`) is now shared between the tool and this route, so an agent's `preview_document` on an Office file can wait behind a person's Library open — the same wait two concurrent agent previews already impose on each other, bounded by the same 120 s deadline. No test may assert the old uncontended timing.

---

## 13. Functional requirements

| ID | Requirement |
|---|---|
| FR-001 | The gateway MUST serve `GET /api/v1/library/{workspace_id}/office-pdf?path=<file>` with the same auth, rate-limit, workspace and path rules as `GET /api/v1/library/{workspace_id}/download`, registered under the existing `/api/v1/library/` route with no new middleware. MUST |
| FR-002 | On success the route MUST return 200 with `Content-Type: application/pdf`, `Content-Disposition: attachment` (source file's name), and the LibreOffice-converted PDF bytes. MUST |
| FR-003 | The route MUST NOT set an ETag and MUST NOT serve conditional or Range responses. MUST |
| FR-004 | The five codes `office_preview_not_set_up` (503), `office_preview_unsupported_type` (415), `office_preview_too_large` (413), `office_preview_timed_out` (504), `office_preview_failed` (422) MUST be returned in the existing error envelope via the generated `ErrorResponse` type. MUST |
| FR-005 | No error message on this route MUST contain file content, an absolute path, a component-problem reason, or LibreOffice stderr. MUST |
| FR-006 | The 503 message MUST be one fixed sentence naming `omnipus office register`, identical for every component problem, with the specific problem logged server-side. MUST |
| FR-007 | The 415 check MUST accept exactly `.docx`, `.xlsx`, `.pptx` case-insensitively and refuse everything else. MUST |
| FR-008 | The 413 limit MUST be `preview.MaxInputBytes` (50 MiB), enforced by a stat check and a `LimitReader` read guard. MUST |
| FR-009 | The 504 limit MUST be `preview.CallTimeout` (120 s), covering the admission wait — explicitly including the time queued behind a busy office slot (`maxOfficeRuns = 1`; `service.go:46-47`, addendum point 3) — and the conversion; a slot still busy at the deadline MUST answer 504 with no separate busy code; a cancelled client context MUST release the slot and write no body. MUST |
| FR-010 | The 422 message MUST come from the fixed three-sentence catalogue (§3.2); raw conversion messages MUST be logged, never sent. MUST |
| FR-011 | The route MUST drive `preview.Shared()` and the wrapper MUST take the shared admission (`Admit(ctx, true)`); a cache hit MUST skip admission. MUST |
| FR-012 | The cache MUST be in-memory, byte-bounded LRU, keyed by the **source file's** SHA-256 — never by the converted PDF, whose bytes differ between conversions (`service.go:249-253`; addendum point 4) — with no disk persistence, in the style of `pkg/preview/cache.go`. MUST |
| FR-013 | No conversion code MAY be changed or copied; the only `pkg/preview` additions are the wrapper and the cache. MUST |
| FR-014 | The contract edit (openapi path + ErrorResponse code documentation) MUST be committed with its regenerated artifacts in one atomic commit; `verify-contracts` MUST stay green. MUST |
| FR-015 | `classifyLibraryEntry` MUST return `office` for the three extensions, added additively after the audio check, extension-only, without changing any existing classification. MUST |
| FR-016 | `LibraryPreviewPane` MUST render `LibraryPdfPreview` with the office source for the `office` kind, keeping the exhaustiveness guard intact. MUST |
| FR-017 | `LibraryPdfPreview` MUST fetch the office route when `source="office-pdf"` and MUST keep byte-identical `/download` behaviour by default. MUST |
| FR-018 | The converted PDF MUST never be loaded as a browser document: no iframe, no inline disposition, canvas pipeline only (`LibraryPdfPreview.tsx:5` guarantee preserved). MUST |
| FR-019 | Edit, form fill, signature and every save-to-source path MUST be unavailable for the office kind; there MUST be no version or ETag write logic on the office path (no version-token capture, no `expect_version`), and the converted PDF MUST never be saved over the source `.docx` (addendum point 6). MUST |
| FR-020 | Every existing download affordance MUST keep serving the original file unchanged. MUST |
| FR-021 | Load failures MUST surface on the one existing error card with the server's sentence and a working Retry; no second card. MUST |
| FR-022 | Vault files MUST be served by the route under the same path rules. MUST |
| FR-023 | No new config field, setting, tool-policy entry or tool registration MAY be added by this landing. MUST |
| FR-024 | User-facing documentation added by this landing MUST state the macOS memory limit as best effort and MUST NOT claim a hard memory cap on macOS. MUST |
| FR-025 | The route MAY log the classified conversion detail at debug/info for support, provided the log stays out of the response. SHOULD |
| FR-026 | The route MUST repeat the agent tool's content-versus-extension check (`officeContentCheck`, exported additively — the tool itself unchanged) on the bytes it read: `officeMismatch` and `officeEncrypted` MUST both answer 415 `office_preview_unsupported_type` before any process starts (addendum point 1). MUST |
| FR-027 | The route MUST NOT consult the PDF renderer component anywhere (no `rendererComponent` call, no renderer-ready check — the retry route's own check at `rest_preview_retry.go:149-150` stays retry-only): a missing or broken renderer MUST NOT fail the route (addendum point 5). MUST |
| FR-028 | The office route and the preview-retry route MUST locate and read their source through ONE shared gateway helper extracted from `locatePreviewRetrySource` and the bounded read (`rest_preview_retry.go:276-335`) — no copied locator — and the retry route's observable behaviour MUST be unchanged by the extraction (addendum point 2). MUST |

---

## 14. Success criteria

| ID | Criterion |
|---|---|
| SC-1 | The T-7 error table passes on all five rows with statuses exactly 503/415/413/504/422 and every message-rule assertion holding (zero absolute-path matches). |
| SC-2 | T-11 shows exactly one converter start across two identical requests, and a re-conversion after the file's bytes change. |
| SC-3 | T-12 shows no ETag header and a full-body answer to a Range request; the `/download` route's ETag behaviour is untouched (its own suite green). |
| SC-4 | `make verify-contracts` green; the generated diff committed in the contract commit (or provably empty). |
| SC-5 | The SPA suite: office kind classifies for the three extensions (T-13), mounts the viewer (T-14), view-only with the write guard green — no version token, no save path (T-0), error card (T-16), and every pre-existing `LibraryPdfPreview`/`libraryPreviewKind`/pane test passes unedited. |
| SC-6 | The docs pages carry the office paragraph and the macOS best-effort sentence; no sentence in the diff claims a hard macOS memory cap (grep-verifiable). |
| SC-7 | Reachability: on a build with the component registered, a real person (or the hands-on validator) opens a `.docx` in the Library and sees pages, and Download still yields the `.docx`. |

---

## 15. Traceability matrix

| Requirement | User story | Scenarios | Tests |
|---|---|---|---|
| FR-001 | US-1 | S-1, S-21 | T-6, T-8 |
| FR-002 | US-1 | S-1, S-2, S-3 | T-6, T-9 |
| FR-003 | US-4 | S-15 | T-12 (no ETag/Range) + FR-023's negative diff check (no audit addition beyond `download`) |
| FR-004 | US-2 | S-5…S-9 | T-7 |
| FR-005 | US-2 | S-5, S-9 | T-7 |
| FR-006 | US-2 | S-5 | T-4, T-7 |
| FR-007 | US-1, US-2 | S-6, S-19, S-23 | T-7, T-13, T-20 |
| FR-008 | US-2 | S-7, S-22 | T-10 |
| FR-009 | US-2, US-4 | S-8, S-18, S-24 | T-4, T-7, T-21 |
| FR-010 | US-2 | S-9 | T-4, T-7 |
| FR-011 | US-3, US-4 | S-11, S-17, S-18 | T-5, T-11 |
| FR-012 | US-3 | S-11…S-14, S-26 | T-1, T-2, T-5, T-11, T-23 |
| FR-013 | US-4 | S-17 | T-3, T-4 |
| FR-014 | — (contract) | §3.3 | T-19 |
| FR-015 | US-1 | S-2, S-19 | T-13 |
| FR-016 | US-1 | S-1 | T-14 |
| FR-017 | US-1, US-4 | S-1, S-15 | T-15 |
| FR-018 | US-4 | S-15 | T-12, T-15 |
| FR-019 | US-4 | S-16, S-28 | T-0 |
| FR-020 | US-1 | S-4 | T-8 (download untouched) + existing download suite |
| FR-021 | US-2 | S-10 | T-16, T-18 |
| FR-022 | US-1 | S-3 | T-9 |
| FR-023 | US-5 | S-20 | — (negative: no diff outside §6's files) |
| FR-024 | — (docs) | §17 | SC-6 |
| FR-025 | US-2 | S-9 | T-7 (log-only assertion) |
| FR-026 | US-2 | S-23 | T-20 |
| FR-027 | US-1 | S-25 | T-22 |
| FR-028 | US-4 | S-27 | T-24 + the existing retry suites (unedited) |

---

## 16. Holdout scenarios (post-implementation verification — kept OUT of the matrix and the TDD plan)

Evaluated manually on a real registered instance, from the outside, after landing. Not referenced by any test above; they cannot be gamed by reading this spec.

1. **H-1 (happy)** Open a multi-page `.docx` from a vault folder; scroll to page 3; the page renders crisply at two zoom levels; the pane header shows the file name.
2. **H-2 (happy)** Open a `.xlsx` with wide sheets and a `.pptx` with a dark theme; both render as pages without a browser PDF surface (no PDF viewer chrome anywhere).
3. **H-3 (happy)** Download the file from the row menu while it is open in the pane; the downloaded file opens in a desktop Office app as the original document.
4. **H-4 (error)** On an instance without a registered component, open a `.pptx`; the card names `omnipus office register`; run `omnipus doctor` — it does **not** yet contain the new notice (Landing 2 is out); register the component, re-open the file without restarting the gateway, and it renders.
5. **H-5 (error)** Rename a `.txt` to `.docx` and open it; the card says the file is not a supported Office document, naming the three types (415 — the content check, addendum point 1; no "conversion failed" claim, no filesystem path).
6. **H-6 (edge)** Open a 40 MiB `.xlsx` in two tabs at once; both eventually render (the second waits for the single office slot); neither shows an error.
7. **H-7 (edge)** Edit a file externally while its preview is open, close and reopen it; the preview shows the edited content, not the stale conversion.

---

## 17. User-facing documentation (drafted by the implementing lead; audited by docs-verifier before landing)

- `docs/library.md` → "What the preview shows" (`:100-114`): Office documents (`.docx`, `.xlsx`, `.pptx`) now open as pages, converted to PDF by the included Office preview component; if the component is not set up the card names `omnipus office register`; a file that is not really an Office document of those types (including password-protected ones) says so on the same card; Download still gives the original file.
- `docs/documents.md` → "What previews need" (`:153`) and "Limits and isolation" (`:311`): the same conversion now backs the Library view; limits unchanged (50 MiB input, 120 s); **on macOS the memory limit is best effort** — no hard-cap claim (FQ1 r2).
- No other user-facing page changes; no UI chrome text beyond the server-written card sentences.

---

## 18. Open items — need a Chief Architect or founder answer

| ID | Question | Proposed default (spec proceeds on it) |
|---|---|---|
| ~~OPEN-1~~ SETTLED | Office-PDF cache budget: `64 MiB` (mirror of `pageCacheBytes`, `pkg/preview/cache.go:13`) — it is retained gateway memory under the office spec's AD-6 budget discipline | **64 MiB**; oversized entries never stored; eviction frees bytes |
| OPEN-2 | Does the single fixed 503 sentence cover ALL component problems (missing, damaged, agent-writable, outside-own, refused access), or do damaged/unsafe get their own sentence within the same code? The chief brief pins one code and "the message names `omnipus office register`" | **One fixed sentence for all component problems**; the specific problem goes to the server log |
| OPEN-3 | Contract `operationId` for the new operation: `getLibraryOfficePdf` or `downloadLibraryOfficePdf` | **`getLibraryOfficePdf`** (it is a conversion read, not a download; final say is the chief's at the contract edit, rule 8) |

No other ambiguity is carried: everything else in the brief was decided and is pinned above. The chief addendum (issue comment 7275787644) settles none of the three open items (OPEN-1 was settled separately by the Chief Architect on 2026-11-30 10:35Z: 64 MiB fixed in code, no new setting) — its "not adopted" list (no `preview_kind` field, no `preview_renderer_unavailable`/429-busy codes) is recorded at §1 and §3.2, and its eight points are folded into §§2-13 with FR-026…FR-028, S-23…S-28, T-0/T-20…T-24 and D-21…D-25.

---

## 19. Reachability (Definition of Done)

- **Code correct and tested**: the §10 RED pack written first, then GREEN; `verify-contracts` green; the 3-reviewer standard gate over the combined diff at the cut.
- **Reachable by a person**: the SPA ships the `office` kind wired to the pane (no hidden route: `LibraryExplorer` mounts the pane — library `CLAUDE.md`), the route is served under the existing authenticated library prefix, and SC-7's hands-on check passes on the registered build. No new tool registration is involved (FR-023), so the builtin-catalog check does not apply to this landing; the negative claim (no catalog/policy diff) is asserted by the diff scope in §6.
