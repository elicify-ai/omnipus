# Feature Specification: Library search filters — file type, dates, size (epic #2205)

Status: Approved

| Field | Value |
|---|---|
| Epic | elicify-ai/omnipus#2205 "Library search" (founder priority list, 10 Dec 2026, item 13) |
| Created / revised | 2026-12-23 (draft and two revisions) |
| Code read | `release/v0.1.1` at `cebd68478` |
| Scope | New wire fields; contract + `pkg/filegrep` + `pkg/gateway` + `pkg/tools` + `src/` |
| Contract change | **Yes** (Hard Constraint 8) — section 15.1 |
| Open founder decisions | None |

Labels: **[V]** verified in this session by the named read or command; **[I]** inferred, not run or traced; **[U]** unknown.

---

## 1. What changes, in plain words

Today the Library search bar finds files by name and by the words inside text files, in the folder you are in and everything below it, inside the active workspace. There is no way to say "only spreadsheets", "changed this week", "made last month" or "bigger than 10 MB".

After this epic, in a normal folder or a mounted folder (not inside a knowledge base), a row of filters sits under the search box:

```
 [ Search file and folder names ...                         x ]
 Type v   Modified v   Created v   Size v
 Searching “budget” under “Finance” — Spreadsheets, modified in the last 30 days. Only files are shown.
 3 files have no creation date and were left out.          <- only with a Created filter
 ---------------------------------------------------------------
 Finance/Q3 budget.xlsx                     1.2 MB · 4d ago
 Finance/old/budget-draft.csv               18 KB · Dec 9
```

- **Type**: a fixed set of type chips — Documents, Spreadsheets, Slides, PDFs, Images, Code, Other (founder Q1 A). Any combination, including Other.
- **Modified** and **Created**: Any time, Today, Last 7 days, Last 30 days, Last 12 months, or a custom date range.
- **Size**: Any size, Under 100 KB, 100 KB – 1 MB, 1 – 10 MB, 10 – 100 MB, 100 MB and up.
- **Filters alone are enough** (founder, Q2205-E yes): choose PDFs with an empty search box and every PDF under the folder is listed.
- Each file hit shows its size and when it was last changed (and when it was created, while a Created filter is on).
- A file whose creation date the computer cannot tell never matches a Created filter, and the screen says how many were left out (founder Q2205-D B).
- Agents get the same filters, with the same seven type names, on their `grep` search tool, through the same engine (founder Q4 A).

Not changed: the search words are still literal text (ADR-081 "Unified Library search, general file search, and the grep engine"); search still covers only the active workspace (#2082, founder Q3 A); PDF and Office *contents* are still not searched (out of scope); inside a knowledge base the search keeps its own All / Notes / Records / Views / Attachments tabs and shows no new filters.

---

## 2. Sources and interview record

| Source | What it gives |
|---|---|
| Issue #2205 body and comments | Input text (17 Dec), the architecture lead's brief (17 Dec) and updates 1–2 (17 Dec), the founder's decisions (17 Dec), the architecture lead's direction check (23 Dec) and its security requirements for the new code (23 Dec) |
| The founder's recorded answers | "Q1 A, Q2 B + note: "filetype , date , date modified", Q3 A, Q4 A" (17 Dec 11:30:52Z); "Q2205-D B" (17 Dec 11:36:36Z); Q2205-E yes (23 Dec 05:39Z) |
| ADR-081 "Unified Library search, general file search, and the grep engine" | One engine for people and agents; literal words for people; hard-bounded walks (D4) |
| `docs/internal/specs/unified-search-and-grep-spec.md` | The spec the current search was built from (honesty counters, shared walk slots, all-words matching) |
| `docs/internal/specs/2082-library-active-workspace-only.md` | #2082, landed 18 Dec 2026 (`9309d2c89`, an ancestor of `cebd68478` [V]) |

**Interview record.** There is no separate interview file and no new ADR. The issue comments above are the interview record. No architecture decision was left open that needed an ADR: the type-list location was settled by the architecture lead (3.2), the filters-only question by the founder (3.1).

**Reference patterns.** `docs/reference/go-implementation/` does not exist in this repository [V], so none apply.

---

## 3. Decisions Log

### 3.1 Founder decisions (binding)

| Date (UTC) | Decision | Founder's words / record | Effect |
|---|---|---|---|
| 2026-12-10 | Priority list item 13 | "Library search: find files by file type and more" | The epic |
| 2026-12-17 11:30:52 | **Q1 A**: people pick a file type from a fixed set of type chips | "Q1 A" | US-1; chips Documents, Spreadsheets, Slides, PDFs, Images, Code, Other |
| 2026-12-17 11:30:52 | **Q2 B + note**: scope is file type, date modified, size | "Q2 B + note: "filetype , date , date modified"" | US-2, US-4 |
| 2026-12-17 11:30:52 | **Q3 A**: workspace scope follows #2082 — no second workspace scope | "Q3 A" | Search stays active-workspace-only (FR-020) |
| 2026-12-17 11:30:52 | **Q4 A**: agents get the same filters in the same epic through the shared engine | "Q4 A" | US-7 |
| 2026-12-17 | Search inside PDF and Office contents is **out of scope** (own issue and decision record later) | issue record | NB-1 |
| 2026-12-17 11:36:36 | **Q2205-D B**: date created is **in**, read per operating system; unknown never matches and is counted | "Q2205-D B" | US-3 |
| **2026-12-23 05:39** | **Q2205-E yes**: a filter alone (no search words) lists the matching files; the same rule for agents | relayed answer "yes" | US-6, FR-009, FR-010 |

### 3.2 Architecture-lead decisions (issue comments)

| Date | Decision |
|---|---|
| 2026-12-17 | Request gains `modified_after`, `modified_before`, `created_after`, `created_before` (RFC 3339) and `min_size_bytes`, `max_size_bytes`, all optional; hits gain `modified_at`, `size_bytes`, `created_at` because the screen shows them; response gains `files_without_created_date`; one small creation-date file per operating system in `pkg/filegrep`; without a Created filter nothing extra is read; reuse the kit filter menu; no saved filters, no URL state, no new index, no new search mode; literal words unchanged |
| **2026-12-23** | **Type list: one optional request field `file_types` with the seven names, one list in `pkg/filegrep` used by the screen and the agent tool; no setting.** Supersedes the type part of the 17 Dec brief |
| 2026-12-23 | D-5, D-6 (`created_at` only with a Created filter, not nullable — supersedes "nullable" of 17 Dec), D-7, D-8, D-10 and the per-OS test plan (16.5) accepted as written |
| 2026-12-23 | Order: contract first, by one writer; generated files are regenerated after every landing that also touches `contracts/` |
| **2026-12-23** | **Safe open is a requirement of the new code** (section 9, SEC-1): every open the new filters cause is non-blocking, through the confined root, and the opened handle itself is checked to be a regular file |
| **2026-12-23** | **Metadata authorisation is a requirement** (section 9, SEC-2): the protected-file check runs before a file's size or dates are read, matched or shown, and a protected file's metadata never appears through any name |
| 2026-12-23 | A capped list is promised as "sorted by path, may be cut off" — not "the first N by path" |
| 2026-12-23 | Whitespace-only words: the Library search box trims what is typed, so spaces alone count as empty; the agent `grep` tool does not trim — only an empty pattern counts as empty, and spaces or tabs are searched literally. The two differ on purpose (architecture-lead ruling) |

### 3.3 Decisions made in this spec

| # | Decision | Why |
|---|---|---|
| D-1 | Date bounds: `*_after` = **on or after**; `*_before` = **strictly before**. After not earlier than before → 400 | Half-open ranges: adjacent presets never overlap; "To 5 Dec" = before 6 Dec 00:00 local |
| D-2 | Size bounds both **inclusive**; min > max → 400; negative → 400 | "max 1,048,575 bytes" reads as written |
| D-3 | Presets: Modified/Created = Any time, Today, Last 7 days, Last 30 days, Last 12 months, Custom range; Size = Any size, Under 100 KB, 100 KB – 1 MB, 1 – 10 MB, 10 – 100 MB, 100 MB and up; binary units (1 KB = 1,024 bytes) as in the Library listing (`src/components/library/LibraryEntryRow.tsx::formatLibrarySize`) | Matches the sizes people already see |
| D-4 | Calendar arithmetic in **local time**: "Today" = from 00:00 today; "Last N days" = from 00:00 on the day N−1 days before today; "Last 12 months" = from 00:00 on the same calendar day one year earlier, **clamped to the last valid day of that month** (29 Feb → 28 Feb); custom range = From day 00:00 (on or after) to the day after To at 00:00 (strictly before). Day boundaries are computed as calendar days, never as multiples of 24 hours, so clock-change days are exact. The browser resolves the instants **once per logical request** and reuses them for that request's retry | People think in calendar days |
| D-5 | While **any filter** is set (type, date or size) — and in a search with no words — only **files** are hits; folders are still searched through but never listed | A folder has no meaningful size, its dates change with its contents, and "Other" would otherwise list every folder |
| D-6 | Every **file** hit carries `size_bytes` and `modified_at`; directory hits carry neither; `created_at` only while a created bound is set (then always known) — not nullable. All three come only from an authorised read (SEC-2) | The screen shows them; unknown files never match a created bound |
| D-7 | Two optional counters: `files_filtered_type` (rejected by a chosen type) and `files_filtered_metadata` (rejected by a date or size bound, including unknown creation date). A file is counted once, at the first check it fails | Every rejection branch is observable (precedent `files_filtered_glob`); type and date/size are different reasons |
| D-8 | Strict decoding: unknown body members are refused | A misspelt filter key must never run an unfiltered search |
| D-9 | A creation date that cannot be **read** for a single file under a healthy root counts as unreadable (`files_skipped_problems`), not "no creation date"; if the root itself has failed, the search reports `root_lost` as today | "Does not keep a date" ≠ "could not look" ≠ "the mount went away" |
| D-10 | Three per-OS creation-date files (Linux, macOS, Windows); no fallback file | Supported platforms are Linux, macOS, Windows only |
| D-11 | Extension = the text after the last dot of the file name, letter case ignored; a name with no dot, or whose only dot is the first character, has no extension → Other. Sets in section 15.6 | `IMG_0001.JPG` is an image |
| D-12 | The filter row shows only in file-search mode (normal folder or mount), never inside a knowledge base or with no workspace open | The knowledge base search is a different engine with its own kind tabs |
| D-13 | Filters live in the search bar's state: they survive typing, clearing words, folder moves and opening a hit's preview; they reset when the Library panel closes; nothing is saved, nothing goes into the address | No saved filters, no URL state |
| D-14 | **Work accounting**: a file that passed the hidden, ignore and glob checks is a **candidate**; it is counted in `files_visited` and charged to the Files budget **before** any type or metadata check, so rejected candidates consume the budget like admitted ones | ADR-081 D4 bounded walks. Without filters the order and counts are exactly today's |
| D-15 | `files_without_created_date` counts **candidates** that passed every earlier check (type, size, modified) and whose creation date is unknown — whether or not they contain the search words, because the creation check runs before name and content matching | Cheap checks first; no extra content scans to make a count "nicer" |
| D-16 | **Validation policy**: every invalid input is refused with HTTP 400 and runs no search, whatever `gateway.validate_inbound` says. The exact messages of section 8.2 are guaranteed with validation **off** (the default); with it on, the schema check may refuse first with its own 400 text. Explicit `null` in a **new filter** field means the same as leaving it out, under both settings (those fields are declared nullable). `query` stays **required and non-null**: omitted or `null` is refused under both settings by a check on this route that runs before any empty-words rule; `""` and whitespace-only words are valid only together with a filter | One policy for both settings without changing other endpoints; an omitted `query` must not silently become a filters-only search |
| D-17 | The custom range uses the kit **Dialog** (not a popover): it traps focus, closes on Escape, and returns focus to the filter that opened it | Two nested calendars inside a popover have no defined focus order |
| D-18 | The summary line describes the **displayed** response's request, not the current controls; while a newer request runs, kept results are marked as previous results | Results must never carry another request's labels |
| D-19 | A date bound's **presence** is tracked separately from its value (as for sizes): any valid RFC 3339 instant, including `0001-01-01T00:00:00Z`, is a real bound | The zero time must not mean "no bound" |
| D-20 | **Invalid words are not empty words.** When the typed text is over the 1,024-character limit, the bar sends **no** request (not even with filters), cancels any pending request and its retry, keeps the filters, and shows the existing "Shorten it to search." message | Otherwise over-long text would turn into a filters-only search the person did not ask for |
| D-21 | **Agent argument boundary.** Real agent calls pass the tool registry's schema check before `GrepTool.Execute`. `grep` removes the **new filter arguments whose value is `null`** before that check (through the registry's per-tool normaliser seam), so `null` = absent. Wrong value types, fractional integers and unknown `file_types` values are refused by the registry with its own `invalid arguments for tool grep: …` error. The tool's exact `grep: …` messages cover what reaches `Execute` (dates, ranges, sizes, list length, repeats, the empty-call rule) | Keeps the advertised schema honest and tests the path real agents use |
| D-22 | Within `file_types`, the **list length** is checked first, then unknown values, then repeats | Every list longer than seven entries contains an unknown or repeated value, so length must come first to be reachable |

---

## 4. Existing codebase context

Context below comes from reading the code at `cebd68478`; impact rows are **Inferred** from a search of callers.

### 4.1 Symbols involved

| Symbol | Role | Today |
|---|---|---|
| `contracts/components/schemas/FileSearchRequest.yaml` | modify | `query` required, `minLength: 1`; globs (max 32 × 512 chars); no date/size/type fields [V] |
| `contracts/components/schemas/FileSearchHit.yaml` | modify | no metadata [V] |
| `contracts/components/schemas/FileSearchResponse.yaml` | modify | `stats` with optional `dirs_visited`, `files_filtered_glob`, … [V] |
| `contracts/openapi.yaml` path `/library/{workspace_id}/files/search` (`searchFiles`) | modify description | POST; 400/401/403/404/429/500 [V] |
| `pkg/gateway/rest_library_files_search.go::handleLibraryFilesSearch` | modify | lenient decode; empty query → 400 "query is required"; bounds enforced regardless of validation; rate limit; shared walk slot [V] |
| `…::fileSearchOptionsFromRequest`, `::fileSearchResponseFromResult`, `::fileSearchHitFromEngine`, `::emptyFileSearchResponse` | modify | wire ↔ engine mapping [V] |
| `…::buildFileSearchRoots` | modify (SEC-1/SEC-2 capability) | builds the work-tree, mount and scoped roots as confined file systems [V] |
| `pkg/filegrep/filegrep.go::Options`, `::Hit`, `::Stats`, `::Search`, `::Root` | modify / extend | bounded search over `[]Root`; never reads outside the given `fs.FS` [V] |
| `pkg/filegrep/filegrep.go::state.walkDir` | modify, **gocyclo pinned 32** (`scripts/budgets/gocyclo.txt`, shrink-only) | per file: hidden → ignore → `globAllowed` → `FilesVisited++` + budget → name hit → content job [V] |
| `pkg/filegrep/filegrep.go::state.scanFile` | unchanged; **gocyclo pinned 35** | content scan; probes root health after an open failure [V] |
| `pkg/tools/grep.go::GrepTool.Parameters`, `::Execute`, `::Description`, `::renderGrepResult`, `::grepStatsLine` | modify | `pattern` required; globs; same engine [V] |
| `pkg/tools/grep.go::carveOutFS` (`Open`, `Stat`) | call | apply the protected-file check [V] |
| `pkg/tools/grep_scope.go::openRegularGrepEntry` | reference pattern for SEC-1 | non-blocking open through an admitted root, kind checked on the opened handle, that same handle returned (it also admits directories, for traversal; the new metadata read admits regular files only) [V] |
| `pkg/tools/registry.go::ToolRegistry.ExecuteWithContext`, `::argsNormalizer`; `pkg/tools/validate.go::validateToolArgs` | call / implement normaliser | real tool calls: per-tool `NormalizeArgs` (opt-in), then schema check (required, types, integer without fraction, array item types and enums; no null, `minimum`, `maxItems` or `uniqueItems` support), then `Execute` [V] |
| `pkg/tools/resolvepath_regular_unix.go::regularReadOpenFlags` | reference | read-only + non-blocking on Unix (Windows variant: read-only) [V] |
| `src/components/library/search/useFileSearch.ts::useFileSearch` | modify | keeps the previous response during a new request (429 grace); active only with non-empty words, so empty text suppresses the request today [V] |
| `src/components/library/search/LibrarySearchBar.tsx::LibrarySearchBar`, `::FileHitRow`, `::FileSearchStatsFooter` | modify | files vs vault mode; mode line; empty text "No results for “…”"; error banner; text over 1,024 characters is passed to the hook as `''` with "Shorten it to search." [V] |
| `src/components/ui/filter-menu.tsx::FilterMenu`, `dialog.tsx`, `date-picker.tsx::DatePicker`, `field.tsx::Field`, `button.tsx` | reuse (all catalogued in `design-system/catalog.json` [V]) | — |
| `src/lib/api/library.ts::searchFiles` | unchanged; parses the request with the generated Zod schema (so `minLength: 1` refuses an empty query today) [V] | — |
| `cmd/docsref` → `docs/reference/built-in-tools.md` | regenerate | generated page, drift-checked by `scripts/check-docs-reference.sh` [V] |

### 4.2 Impact (grep sweep — Inferred)

| Symbol | Risk | d=1 | d=2 |
|---|---|---|---|
| `filegrep.Options`/`Hit`/`Stats` | MEDIUM | the two non-test `filegrep.Search` callers: `rest_library_files_search.go`, `grep.go` [V grep] | `grep_scope.go`; all `pkg/filegrep`, `pkg/tools/grep_*`, gateway search tests |
| `state.walkDir` | **HIGH** (core walk, complexity cap) | `walkRoot` → `Search` | `walk_test.go`, `bounds_test.go`, `silent_failure_audit_test.go`, `parallel_test.go` |
| `handleLibraryFilesSearch` / `buildFileSearchRoots` | MEDIUM | route tests (13 in `rest_library_files_search_test.go` [V]), `_carveout_test.go` | SPA hook |
| `GrepTool.Parameters`/`Execute` | MEDIUM | agents using `grep` | `pkg/coreagent/grep_policy_test.go`; generated tools page |
| `query.minLength` → 0 | MEDIUM | generated Go/TS/Zod; `searchFiles` | `useFileSearch.test.ts`, `LibrarySearchBar.test.tsx` |
| `useFileSearch` | MEDIUM | `LibrarySearchBar.tsx` (only user [V]) | its tests |

No end-to-end test covers Library search today [V].

### 4.3 Execution flows

| Flow | Relevance |
|---|---|
| Person → `LibrarySearchBar` → `useFileSearch` (debounce, abort previous, 429 retry once) → `searchFiles` → `handleLibraryFilesSearch` → `buildFileSearchRoots` → `filegrep.Search` → `walkDir`/`scanFile` → `FileHitRow` | Filters ride the same request; checks sit in the walk before a hit |
| Agent `grep` → `ToolRegistry.ExecuteWithContext` (`NormalizeArgs`, then `validateToolArgs`) → `GrepTool.Execute` → `resolveGrepRoots` → `filegrep.Search` → `renderGrepResult` | Same engine, same filters; null filter arguments are dropped before the schema check (D-21) |

### 4.4 Platform facts (verified against the Go toolchain pinned in `go.mod` and `golang.org/x/sys` v0.50.0)

| Fact | Evidence |
|---|---|
| Inside an `os.Root`, directory entries are loaded eagerly with `lstatat` (their file info is a cached record) | Go `os/file_unix.go::newUnixDirent` [V] |
| `os.Root.FS().Open` returns the `*os.File`; `carveOutFS.Open` and `fs.Sub` pass it through | Go `os/root.go::rootFS.Open`; `pkg/tools/grep.go::carveOutFS.Open` [V] |
| macOS: `FileInfo.Sys()` is `*syscall.Stat_t` with `Birthtimespec` (x/sys `unix.Stat_t.Btim`) | Go `syscall/ztypes_darwin_*.go`; x/sys documentation and source [V] |
| Windows: `FileInfo.Sys()` is `*syscall.Win32FileAttributeData` with `CreationTime` | Go `os/types_windows.go::fileStat.Sys` [V] |
| Linux: birth time via `unix.Statx(dirfd, path, flags, mask, *Statx_t)` with `AT_EMPTY_PATH` on an open handle and mask `STATX_BTIME`; valid when `Statx_t.Mask & STATX_BTIME` is set | x/sys documentation; x/sys `unix/zsyscall_linux.go::Statx`, `ztypes_linux.go`, `zerrors_linux.go` [V] |
| `doublestar.Match` is case-sensitive (`**/*.pdf` misses `x/IMG.PDF`) | quick test this session [V]; the reason `file_types` compares extensions without case in Go |
| Generated enum types are plain strings with a `Valid()` method and no JSON hook, so unknown values decode without error when validation is off | `pkg/api/generated/openapi_types.gen.go` (`FileSearchRequestCase`) [V] |
| The generated request has `Query string`; with validation off, an omitted or `null` `query` decodes to `""` without error, so presence needs its own check | `pkg/api/generated/openapi_types.gen.go::FileSearchRequest`; Go `encoding/json` (`null` into a non-pointer primitive has no effect) [V] |
| Go's zero `time.Time` is the instant `0001-01-01T00:00:00Z` | Go `time` package documentation [V] |

---

## 5. User stories and acceptance criteria

Actors: **a person** using the Library panel; **an agent** using `grep`; **an API caller** of the files-search endpoint.

### US-1 — Filter by file type (P0)

A person looking for "the spreadsheet with the Q3 numbers" wants to choose **Spreadsheets** and see only spreadsheets, in any letter case of the extension, in the folder and below.

**Why this priority**: the founder's own words ("find files by file type").
**Independent test**: DS-1 folder; each type alone and in combination against DS-1's expected column.

1. **Given** the DS-1 folder, **When** the person types "report" and chooses Spreadsheets, **Then** only the spreadsheets whose name or text contains "report" are listed.
2. **Given** the same folder, **When** the person chooses PDFs, **Then** `a.pdf` and `B.PDF` both match.
3. **Given** PDFs and Images are chosen, **When** results show, **Then** every file of either type is listed and no other.
4. **Given** Other (alone or with other types), **When** results show, **Then** files whose extension is in none of the six named sets (including no extension) are listed, together with files of any other chosen type.
5. **Given** a type is chosen, **When** the person opens the type menu, **Then** the chosen types are checked and the closed menu's label names them (one name, or the first name and "+N").
6. **Given** a type is chosen, **When** results show, **Then** the summary line names the chosen types and says only files are shown.

### US-2 — Filter by date modified (P1)

**Why this priority**: founder Q2 B note names "date modified".
**Independent test**: DS-2 with known modification times; presets and ranges against DS-2's expected columns (from D-1/D-4).

1. **Given** DS-2, **When** Modified: Last 7 days is chosen, **Then** only files modified on or after 00:00 six days ago are listed.
2. **Given** DS-2, **When** a custom range with only To = a day 10 days ago is applied, **Then** only files modified before the day after To are listed.
3. **Given** the custom range dialog, **When** From is after To, **Then** Apply is refused with an inline message and no request is sent.
4. **Given** a file modified exactly at 00:00 local today, **When** Modified: Today is chosen, **Then** it matches.

### US-3 — Filter by date created, with an honest count (P1)

**Why this priority**: founder Q2205-D B.
**Independent test**: a source that keeps creation dates (independently probed) and one that does not.

1. **Given** files created today on a disk that keeps creation dates, **When** Created: Today is chosen, **Then** they are listed, each showing its creation date.
2. **Given** 12 files in the folder pass the other filters but have no creation date (whether or not they contain the words, D-15), **When** a Created filter is set, **Then** none is listed and the line says "12 files have no creation date and were left out."
3. **Given** exactly one such file, **Then** the line says "1 file has no creation date and was left out."
4. **Given** no Created filter, **Then** no creation-date line, no creation date on hits, and no creation date is read.
5. **Given** a Created filter and every creation date known, **Then** no creation-date line appears.

### US-4 — Filter by size (P1)

**Independent test**: DS-3 exact byte sizes against each preset.

1. **Given** DS-3, **When** Under 100 KB is chosen, **Then** the 0- and 102,399-byte files match and 102,400 does not.
2. **Given** DS-3, **When** 100 MB and up is chosen, **Then** only the 104,857,600-byte file matches.
3. **Given** any file hit, **Then** it shows its size in the listing's format.

### US-5 — Combine filters with words; know what is shown (P1)

**Why this priority**: the Library search rule that the bar never changes what it searches without saying so.
**Independent test**: DS-4 with words + type + modified + size.

1. **Given** "budget", Spreadsheets, Last 30 days, 1 – 10 MB, **Then** only files meeting all four are listed.
2. **Given** filters, **Then** the summary line names the folder, the words and every active filter of the request whose results are displayed.
3. **Given** any filter, **When** a folder's name matches the words, **Then** the folder is not listed.
4. **Given** filters, **When** the person clears the words, moves folders, opens a hit and comes back, **Then** the filters are unchanged.
5. **Given** filters, **When** the Library panel is closed and reopened, **Then** no filter is set.
6. **Given** any file hit, **Then** it shows size and last-modified time in the listing's formats.
7. **Given** filters removed files, **Then** the skip-reason line says how many were outside the type filter and how many outside the date or size filters.
8. **Given** results for PDFs are shown, **When** the person switches to Images and the new answer has not arrived, **Then** the old PDF list is marked as previous results and is never labelled as Images.

### US-6 — List files by filters alone (P1) — founder decided yes

1. **Given** no words and PDFs chosen, **Then** PDFs under the folder are listed, sorted by path.
2. **Given** no words and no filter, **Then** the ordinary folder listing shows and no search request is sent.
3. **Given** filters matching more files than the match cap, **Then** the list is sorted by path and may be cut off; the existing banner says the search stopped early and why.
4. **Given** no words and filters, **Then** folders are never listed.
5. **Given** no words and filters matching nothing, **Then** a filters-specific empty message offers to clear the filters.
6. **Given** filters and text over the 1,024-character limit, **Then** nothing is searched, the filters stay, and the bar asks to shorten the text (D-20).

### US-7 — Agents filter the same way (P1)

1. **Given** an agent with `grep`, **When** it searches with `file_types` naming one of the seven types, **Then** only files of those types are returned.
2. **Given** an agent passes date or size bounds, **Then** the results obey D-1, D-2, D-5.
3. **Given** a created bound and files without creation dates, **Then** the result text states how many were left out.
4. **Given** a malformed argument, **Then** the tool returns an error naming the argument and no search runs.
5. **Given** filters and no pattern, **Then** the agent gets the file listing (same rule as people).

### US-8 — Wrong input is refused (P2)

1. **Given** a modified start not earlier than its end, **Then** HTTP 400 naming both bounds.
2. **Given** a misspelt filter key, **Then** HTTP 400 and no search.
3. **Given** a negative size, min > max, a repeated type, an unknown type, or more than seven types, **Then** HTTP 400 naming the field.
4. **Given** a date that is not an RFC 3339 date-time, a wrong value type or a number beyond 64 bits, **Then** HTTP 400.
5. **Given** an explicit `null` for a new filter field, **Then** it is treated as absent.
6. **Given** a filter and an omitted or `null` `query`, **Then** HTTP 400; with `""` or spaces as `query`, the filters-only listing runs.

### US-9 — Protected files stay protected (P0)

A person or agent must not learn anything about Omnipus's protected files through the new filters — not their names, sizes or dates — including through a second name for such a file.

1. **Given** a second name inside the workspace for a protected file, **When** size, modified or created filters run, or a no-filter search lists hits, **Then** that file's size and dates are never shown and never decide whether anything is listed.
2. **Given** a file inside the folder changes kind while the search runs, **When** the new filters need to open it, **Then** the search never waits on it and finishes within its bounds.

### US-10 — The user guide says it (P2)

1. **Given** the change lands, **Then** `docs/library.md` has a search section covering words, filters, presets, filters-only listing, the creation-date rule and the "left out" line.
2. **Given** the change lands, **Then** the generated built-in tools page lists the new `grep` arguments.

---

## 6. Edge cases

| # | Situation | Expected |
|---|---|---|
| E-1 | Extension in capitals or mixed case | Counts as that type (D-11) |
| E-2 | `archive.tar.gz`, `notes.md.bak` | Type from the last part only → Other |
| E-3 | `.env`, a name with no dot | No extension → Other; hidden files stay excluded as today |
| E-4 | Folder named like a type (`Reports.pdf/`) | Never listed while any filter is set or there are no words (D-5); its contents are still searched |
| E-5 | macOS package documents saved as folders | Not listed under Documents (D-5) [U: whether current macOS apps save as folders by default]. Accepted |
| E-6 | File modified in the future | Matches presets (no upper bound); excluded only by a custom range end |
| E-7 | File modified exactly at a range end | Excluded (end is strictly before) |
| E-8 | Size exactly on a preset boundary | In the higher preset ("100 KB – 1 MB" for 102,400) |
| E-9 | Symbolic link, pipe, device under a date or size filter | Never a hit; never opened for metadata |
| E-10 | Created filter, file unreadable under a healthy root | Not listed; counted unreadable (D-9) |
| E-11 | Created filter, kernel or disk does not report birth time | "No creation date" (Hard Constraint 4) |
| E-12 | Created value reported as zero (macOS/Windows) | "No creation date" |
| E-13 | Mount becomes unreachable after its listing was read | `root_lost`, never an empty `truncated:false` (D-9) |
| E-14 | Interactive deadline reached | Existing banner; counts cover only what was reached |
| E-15 | Folder switches to a knowledge base with filters set | Filter row hidden and inactive; restored on return (D-12, D-13) |
| E-16 | Midnight or a clock change while the panel is open | Next request resolves new instants; a retry reuses its request's instants (D-4) |
| E-17 | 29 February with "Last 12 months" | Start = 28 February of the previous year (D-4) |
| E-18 | Same type twice, unknown type, eight entries | 400 (D-16) |
| E-19 | Person + agent searching at once | Existing two-slot limit and 429 retry, unchanged |
| E-20 | A second name for a protected file in the workspace | Its metadata is never read for matching or display (SEC-2) |
| E-21 | Date bound at `0001-01-01T00:00:00Z` | A real bound (D-19): as an end it excludes every file |
| E-22 | Text over 1,024 characters with filters set | No request (D-20) |
| E-23 | Words found only inside a file's text, not its name | A content hit; it obeys every filter and carries size and dates like a name hit |

---

## 7. Behavioral contract

Primary flows:
- When types are chosen, the system lists only files of those types (union) that match the words.
- When a Modified or Created preset or range is chosen, the system lists only files whose date is on or after the start and before the end.
- When a size preset is chosen, the system lists only files whose size lies within both inclusive bounds.
- When filters are set and there are no words, the system lists every matching file, sorted by path, possibly cut off with a stated reason.
- When an agent passes the same filters, the same rules apply through the same engine.
- When a file hit is shown, the system shows its size and modified time; with a Created filter, its creation date.

Error flows:
- When a request carries an invalid filter or unknown key, the system refuses it with 400 and runs no search.
- When an agent passes a malformed filter, the tool returns an error naming it and runs no search.
- When a custom range is blank or inverted, the screen refuses to apply it and sends nothing.

Boundary conditions:
- With a Created filter, files of unknown creation date are left out and counted.
- Without a Created filter, no creation date is read.
- With any filter, or with no words, only files are listed.
- Protected files' metadata never influences or appears in any result.
- The search always ends within its existing bounds, including when files change while it runs.

---

## 8. Explicit non-behaviors and machine-verifiable constraints

### 8.1 Prohibitions

| # | The system must not … | because … |
|---|---|---|
| NB-1 | search inside PDF or Office contents | founder 17 Dec, out of scope |
| NB-2 | search other workspaces or add a workspace selector | founder Q3 A |
| NB-3 | add saved filters, address state, a new index or a new search mode | architecture lead, 17 Dec |
| NB-4 | turn the person's words into patterns or change literal / smart-case / all-words behaviour | ADR-081 |
| NB-5 | read creation dates without a created bound | architecture lead, 17 Dec |
| NB-6 | read, match on or show any metadata that has not passed the protected-file check for that name, or reach outside the confined file system | SEC-2; engine contract (`pkg/filegrep/filegrep.go::Root`) |
| NB-7 | ignore a filter it did not understand | D-8 |
| NB-8 | add sort options, a creator filter, folder sizes, or filters inside a knowledge base | out of founder scope; D-12 |
| NB-9 | add a configuration setting for the type list | architecture lead, 23 Dec |
| NB-10 | add build branches for systems beyond Linux, macOS, Windows | founder platform decision 2026-09-16 |
| NB-11 | open any file for the new filters with an open that can wait, or use a file it opened without checking the opened handle is a regular file | SEC-1 |
| NB-12 | promise "the first N files by path" for a capped list | 3.2 (23 Dec) |

### 8.2 Machine-verifiable constraints

**Endpoint errors** (status 400 under both validation settings; exact text guaranteed with validation off — D-16):

| Condition | `error` text |
|---|---|
| modified start not earlier than end | `modified_after must be earlier than modified_before` |
| created start not earlier than end | `created_after must be earlier than created_before` |
| min size negative | `min_size_bytes must not be negative` |
| max size negative | `max_size_bytes must not be negative` |
| min > max | `min_size_bytes must not be greater than max_size_bytes` |
| unknown type | `unknown file type: <name>` |
| repeated type | `file_types must not repeat a type: <name>` |
| more than seven types | `file_types must have at most 7 entries` |
| `query` omitted or `null` | `query is required; send an empty string to list files by filters alone` |
| empty words and no filter | `query is required unless a filter is set` |
| unknown member; malformed date; wrong value type; integer beyond 64 bits | `invalid JSON body` |

Order of the handler's checks (so a body with several faults gets a predictable message): decoding → `query` present and a string → words/path/glob bounds (existing) → `file_types` (count, then unknown, then repeat — D-22) → sizes (negative, then min > max) → modified range → created range → empty-words rule.

**Agent tool errors** (tool error, no search; D-21):
- From the registry, before `Execute` (its own wording, `invalid arguments for tool grep: …`): a wrong value type (for example a string for a size), a fractional size, a `file_types` value outside the seven names.
- From `Execute` (exact text): `grep: <arg> must be an RFC 3339 date-time such as 2026-12-01T00:00:00Z`; `grep: <arg> must be a whole number from 0 to 9007199254740991` (negative, or above that limit); `grep: file_types must have at most 7 entries`; `grep: file_types must not repeat a type: <name>`; the range messages above prefixed `grep: `; `grep: pattern is required unless a filter is set`.
- A `null` new filter argument is removed before the registry check and treated as absent.

**Performance and bounds**
- No filter: zero additional file opens and zero creation-date reads compared with the pre-change engine on the same tree (the counting file system records every open, including ignore files and traversal; see T-U-04).
- Created filter on Linux: at most one additional open per candidate that passed type, size and modified.
- Every candidate (D-14) is charged to the Files budget before metadata work; with a Files limit of N, metadata reads are ≤ N.
- All existing bounds (files, bytes, matches, depth, deadline, output) apply unchanged.

**Data**
- Dates: RFC 3339 with offset. Sizes: integers 0 … 2^63−1 on the wire.
- Hits are sorted by path; a capped list is a sorted subset, with `truncated` and its reason.
- `size_bytes` and `modified_at` on every file hit; absent on directory hits. `created_at` only with a created bound.
- `files_without_created_date` present (possibly 0) exactly when the request has a created bound.

---

## 9. Security and user promises

Existing promises this feature must keep: `docs/security.md` ("What reading, searching and listing can reach") and `docs/tools.md` ("Where reading tools can look") — searches never reveal Omnipus's protected files, and confined roots are never escaped.

| ID | Requirement (applies to the new code of this epic) | Source |
|---|---|---|
| **SEC-1** | Every file the new filters open (on Linux, for the creation date) is opened **through the admitted root**, with a **non-blocking** read-only open, and the **opened handle itself** is checked to be a **regular file** (directories and everything else refused) before use; that same handle is used and closed — the name is never reopened. A refused or failed open is a per-file problem (or `root_lost` if the root failed). Every root either caller passes to the engine supplies this capability; the engine never imports `pkg/tools` and never opens a host path. Reference for the open itself: `pkg/tools/grep_scope.go::openRegularGrepEntry` with flags from `pkg/tools/resolvepath_regular_unix.go::regularReadOpenFlags` (which also admits directories for traversal — the new read is stricter) | architecture lead, 23 Dec |
| **SEC-2** | A file's size, modified time and creation time are used — for matching **or** for display — **only after** the protected-file check has passed for that name. A cached directory-entry record is not, by itself, authorisation. A protected file's metadata never appears and never changes a result through **any** name (including a second name for the same file). Applies to both callers and to no-filter hit details | architecture lead, 23 Dec |
| SEC-3 | Strict decoding and the validation policy (D-8, D-16) | this spec |
| SEC-4 | Work stays bounded: rejected candidates consume the Files budget (D-14); the deadline covers metadata work | ADR-081 D4 |
| SEC-5 | A root lost after listing is reported as `root_lost` (D-9) | existing honesty contract |
| SEC-6 | (2026-12-23) Every `.gitignore`/`.ignore` file the Library search reads, in the searched folder and above it, is opened as in SEC-1; one that is not a regular file is skipped — counted in `ignore_files_unreadable` when it lies in the searched folder — and the search continues. A Library root without the safe-open capability never falls back to a plain open: its ignore files are skipped and counted as unreadable. Agent `grep` already reads them this way and is unchanged | founder decision Q4, 23 Dec; security review F1 |

STRIDE, briefly: spoofing/tampering/repudiation unchanged (read-only search, existing auth); information disclosure handled by SEC-2; denial of service by SEC-1 and SEC-4; no privilege change.

---

## 10. UI states and journey

### 10.1 State matrix (files mode)

| State | What the person sees | Test |
|---|---|---|
| No words, no filter | Ordinary folder listing; no request | BS-28 |
| Words or filters, request in flight, nothing shown yet | "Searching…" (existing polite status) | T-I-22 |
| Request in flight, previous results kept (filter change, 429 grace) | Previous results stay, with a note "Showing previous results while searching…"; summary line still describes those previous results (D-18) | BS-45 |
| Completed, hits | Summary line for that request; hits with size/modified (+created); skip-reason line; "left out" line if any | BS-19, BS-20 |
| Completed, no hits, words only | Existing "No results for “…”." | regression |
| Completed, no hits, words + filters | "No results for “<words>” with these filters." + **Clear filters** button | BS-46 |
| Completed, no hits, filters only | "No files under “<folder>” match these filters." + **Clear filters** button | BS-47 |
| Partial (cut off, deadline, lost mount) | Existing banners; counts belong to the same request | BS-29 |
| Error (400, second failure) | Existing error banner with the server's message; filters unchanged | BS-26 |
| Knowledge-base folder | No filter row; vault search unfiltered | BS-41 |
| No workspace | Disabled bar as today; no filter row; zero requests | T-I-14 |
| Text over 1,024 characters (with or without filters) | Existing "Shorten it to search." message; no request; pending request and retry cancelled; filters kept (D-20) | BS-51 |

### 10.2 Custom range states

| State | Behaviour |
|---|---|
| Draft vs applied | The dialog edits a **draft**; the applied range changes only on Apply |
| Both dates blank | Apply disabled; hint "Pick a start date, an end date, or both." |
| From after To | Apply refused; error "The start date must be on or before the end date." on the To field |
| Cancel / Close / Escape / clicking outside | Draft discarded; applied range unchanged; no request |
| Clear (menu "Any time") | Range removed; search re-runs |

### 10.3 End-to-end journey

Open the Library on the active workspace → open a plain or mounted folder → choose Type and a Modified preset (results load; summary names them) → open Custom range for Created, apply a valid range → see the "left out" line if any → open a hit (on a narrow window the preview fills the panel) → Back returns to the same list, words and filters → Clear filters returns to the folder listing (or to a words-only search) → close the Library; reopening shows no filters.

### 10.4 Widths

At **375 px** (phone), **768 px** (docked panel) and **1280 px**: all four filter triggers are visible without horizontal scrolling (the row wraps; long labels truncate visibly while the accessible name stays complete); the range dialog fits the viewport with both fields, the error and both buttons reachable; touch targets meet the kit minimum.

---

## 11. Accessibility and keyboard

| Element | Contract |
|---|---|
| Filter triggers | Accessible name includes the selection: "Type filter: PDFs, Images", "Modified filter: last 7 days", "Created filter: any time", "Size filter: any size" |
| Type menu | Multi-select checkbox items; stays open while toggling (kit behaviour); Escape closes and returns focus to the trigger |
| Custom range | Choosing "Custom range…" closes the menu and opens the kit Dialog (D-17) unchanged, including its Close (X) button; initial focus on the "<Modified/Created> from" date field; Tab order follows the DOM: from → to → Cancel → Apply → Close, then back to from (focus is trapped); a disabled Apply is skipped; Shift-Tab reverses. Footer order follows the kit `DialogFooter` (secondary first, primary last) |
| Date fields | Distinct labels "Modified from" / "Modified to" (or "Created …"); the kit DatePicker's own calendar opens with Enter/Space; **Escape inside an open calendar closes only the calendar**; a second Escape closes the dialog |
| Errors | Rendered through the kit `Field` (label, `aria-invalid`, `aria-describedby`, alert text) |
| Apply / Cancel / Close | Enter on Apply applies a valid draft; Cancel and Close both discard the draft; all three return focus to the filter trigger that opened the dialog |
| Clear | Each menu's clear item ("Any time" / "Any size" / "Clear filter"); **Clear filters** button in empty states clears all four |
| Announcements | The existing polite status region announces once per completed request ("N results", or the empty message); the "left out" line is part of that update; nothing assertive |

A keyboard-only journey (T-I-21) and a keyboard-only UAT row (U-13) cover this.

---

## 12. Components (catalog-first)

| Job | Component (catalogued in `design-system/catalog.json`) |
|---|---|
| Four filters | `FilterMenu` (`mode: 'multiple'` for Type, `'single'` for the others) |
| Custom range overlay | `Dialog` |
| Dates | `DatePicker` |
| Labels and inline errors | `Field` |
| Apply, Cancel, Clear filters | `Button` |
| Request error | existing `LibraryErrorBanner` |
| Partial / previous-results / left-out notes | the search bar's existing summary and warning styles |
| Hit size/date | the hit row's existing metadata style; formats from `formatLibrarySize` and `src/lib/formatRelative.ts::formatRelative` |

No new kit component; load the design-system skill before editing UI files (root `CLAUDE.md`, "Design system").

---

## 13. Integration boundaries

| System | Data | Contract | On failure | Development |
|---|---|---|---|---|
| OS file metadata | size, modified, creation time | Go standard library file info; Linux birth time via `golang.org/x/sys/unix` (existing dependency) | unknown → counted; per-file read failure → unreadable; root failure → `root_lost` | real file systems + an in-memory one for "never known" |
| Generated wire types | request/response | `contracts/` → `scripts/gen-contracts.sh` | `make verify-contracts` red on drift | real generation |
| Agents using `grep` | new optional arguments | tool parameter schema + description | malformed → tool error | real tool in tests |
| Library screen | filter state → request; response → list | generated TS types only | 400 → error banner; 429 → retry once | component tests with an injected fetcher |

---

## 14. BDD scenarios

Oracles come from the decisions, never from the code. Every DS-1 file name starts with `k-` (omitted below). Scenarios run in a plain folder of the active workspace unless stated.

### 14.1 File type (US-1)

#### BS-1: Spreadsheets with words
**Traces to**: US-1 AS-1 · Happy Path
- **Given** the DS-1 folder · **When** the person types "report" and chooses Spreadsheets · **Then** exactly `report-q3.xlsx` and `report.csv` are listed

#### Scenario Outline BS-2: each type, any letter case, no words
**Traces to**: US-1 AS-2, AS-3 · Happy Path
- **Given** the DS-1 folder and an empty search box · **When** the person chooses `<types>` · **Then** exactly `<listed>` are listed

| types | listed |
|---|---|
| PDFs | `B.PDF`, `a.pdf` |
| Images | `photo.JPG`, `shot.png` |
| Spreadsheets | `report-q3.xlsx`, `report.csv` |
| Slides | `deck.Pptx` |
| Documents | `letter.docx`, `pdfs.pdf/inner.txt`, `report.md` |
| Code | `conf.YAML`, `main.go` |
| PDFs + Images | `B.PDF`, `a.pdf`, `photo.JPG`, `shot.png` |

#### BS-3: Other, alone and combined
**Traces to**: US-1 AS-4 · Alternate Path
- **Given** the DS-1 folder, empty box · **When** the person chooses Other · **Then** exactly `README`, `archive.tar.gz`, `clip.mp4` are listed
- **And When** Spreadsheets is added · **Then** those three plus `report-q3.xlsx`, `report.csv` are listed

#### BS-4: menu shows what is chosen
**Traces to**: US-1 AS-5 · Happy Path
- **Given** PDFs and Images chosen · **When** the type menu opens · **Then** both are checked; the closed label reads "PDFs +1"

#### BS-5: the line names the types
**Traces to**: US-1 AS-6 · Happy Path
- **Given** words "q3" in folder "Finance" and Spreadsheets · **When** results show · **Then** the line reads `Searching “q3” under “Finance” — Spreadsheets. Only files are shown.`

#### BS-6: unknown type refused
**Traces to**: US-1 AS-1 (error side); US-8 AS-3 · Error Path
- **Given** an API caller · **When** it sends `file_types: ["videos"]` · **Then** 400 `unknown file type: videos` and no search

### 14.2 Date modified (US-2)

#### Scenario Outline BS-7: modified presets
**Traces to**: US-2 AS-1, AS-4 · Happy Path
- **Given** DS-2, "now" fixed at 2026-12-23 15:00 local · **When** Modified: `<preset>` · **Then** exactly `<listed>`

| preset | listed |
|---|---|
| Today | `m-midnight.txt`, `m-1h.txt` |
| Last 7 days | `m-midnight.txt`, `m-1h.txt`, `m-3d.txt` |
| Last 30 days | `m-midnight.txt`, `m-1h.txt`, `m-3d.txt`, `m-edge7.txt`, `m-20d.txt` |
| Last 12 months | all but `m-400d.txt` |
| Any time | all six |

#### BS-8: custom range with only an end
**Traces to**: US-2 AS-2 · Alternate Path
- **Given** DS-2 · **When** Custom range To = 2026-12-13, From blank, is applied · **Then** exactly `m-20d.txt`, `m-400d.txt`

#### BS-9: inverted or blank range on the screen
**Traces to**: US-2 AS-3 · Error Path
- **Given** the range dialog · **When** From = 2026-12-10, To = 2026-12-01 · **Then** the To field shows "The start date must be on or before the end date.", Apply does not apply, no request is sent
- **And When** both are blank · **Then** Apply is disabled and the hint shows

#### BS-10: inverted range at the endpoint
**Traces to**: US-2 AS-3; US-8 AS-1 · Error Path
- **When** an API caller sends modified start 2026-12-10T00:00:00Z and end 2026-12-01T00:00:00Z (and again with start = end) · **Then** 400 `modified_after must be earlier than modified_before`

### 14.3 Date created (US-3)

#### BS-11: created today where creation dates are kept
**Traces to**: US-3 AS-1 · Happy Path
- **Given** three new files on a disk independently probed to report creation dates · **When** Created: Today · **Then** all three are listed, each with today's creation date

#### Scenario Outline BS-12: the "left out" line
**Traces to**: US-3 AS-2, AS-3 · Edge Case
- **Given** a source keeping no creation dates, holding `<n>` candidates of which only some contain the words · **When** any Created filter is set · **Then** nothing is listed and the line reads `<line>` (`<n>` counts all candidates, D-15)

| n | line |
|---|---|
| 12 | 12 files have no creation date and were left out. |
| 1 | 1 file has no creation date and was left out. |

#### BS-13: no Created filter, nothing extra read
**Traces to**: US-3 AS-4 · Happy Path
- **Given** 50 files, no Created filter · **When** a search runs · **Then** no creation date on hits, no line, no count in the response, zero creation-date reads

#### BS-14: every creation date known
**Traces to**: US-3 AS-5 · Alternate Path
- **Then** the count is 0 and no line shows

#### BS-15: unreadable file under a healthy root
**Traces to**: US-3 AS-2 (error side) · Error Path
- **Given** one file whose open fails while its root stays healthy · **When** a Created filter is set · **Then** it is counted unreadable, not "no creation date", and not listed

### 14.4 Size (US-4)

#### Scenario Outline BS-16: size presets
**Traces to**: US-4 AS-1, AS-2 · Happy Path

| preset | listed (bytes) |
|---|---|
| Under 100 KB | 0, 102,399 |
| 100 KB – 1 MB | 102,400, 1,048,575 |
| 1 – 10 MB | 1,048,576 |
| 10 – 100 MB | 10,485,760 |
| 100 MB and up | 104,857,600 |

#### BS-17: hits show size
**Traces to**: US-4 AS-3 · Happy Path
- **Given** a 1,258,291-byte hit · **Then** its row shows "1.2 MB"

#### BS-18: min above max
**Traces to**: US-4 AS-1 (error side); US-8 AS-3 · Error Path
- **When** min 2,000 and max 1,000 · **Then** 400 `min_size_bytes must not be greater than max_size_bytes`; min = max = 1,000 → 200

### 14.5 Combining and stating (US-5)

#### BS-19: four conditions
**Traces to**: US-5 AS-1 · Happy Path
- **Given** DS-4 · **When** "budget" + Spreadsheets + Last 30 days + 1 – 10 MB · **Then** exactly `Finance/Q3 budget.xlsx` and `Finance/totals.csv` (a content hit: "budget" is only in its text)

#### BS-20: the line names folder and filters
**Traces to**: US-5 AS-2 · Happy Path
- **Then** `Searching “budget” under “Finance” — Spreadsheets, modified in the last 30 days, 1–10 MB. Only files are shown.`

#### BS-21: folders hidden under a filter
**Traces to**: US-5 AS-3 · Edge Case
- **Given** folder `budget-archive` and the word "budget" · **When** Size: Under 100 KB · **Then** the folder is not listed

#### BS-22: filters survive words, folders and preview
**Traces to**: US-5 AS-4 · Alternate Path
- **Given** Spreadsheets chosen · **When** the person clears the words, opens a subfolder, opens a hit's preview and goes Back · **Then** Spreadsheets is still chosen

#### BS-23: filters reset when the panel closes
**Traces to**: US-5 AS-5 · Alternate Path
- **When** the Library panel is closed and reopened · **Then** every filter shows its "any" state

#### BS-24: file hit metadata
**Traces to**: US-5 AS-6 · Happy Path
- **Given** "now" fixed at 2026-12-23 15:00 local and the browser locale fixed to en-US · **When** a file hit modified 4 days ago with 18,000 bytes and one modified 10 days ago show · **Then** they read "18 KB" with "4d ago" and "Dec 13" (the shared formatter's output); a directory hit (no filter, words match a folder) shows neither

#### BS-25: skip line counts type and date/size rejections
**Traces to**: US-5 AS-7 · Edge Case
- **Given** 3 candidates fail the type and 5 fail the size filter · **Then** the skip line includes "3 outside the type filter" and "5 outside the date or size filters"

#### BS-26: refused request keeps filters
**Traces to**: US-5 AS-4 (error side) · Error Path
- **Given** the server answers 400 · **Then** the error banner shows its message and every filter stays set

### 14.6 Filters without words (US-6)

#### BS-27: list PDFs without words
**Traces to**: US-6 AS-1 · Happy Path
- **Given** DS-1, empty box · **When** PDFs · **Then** `B.PDF`, `a.pdf` in that path order

#### BS-28: empty box, no filter (baseline)
**Traces to**: US-6 AS-2 · Alternate Path
- **Then** the ordinary listing shows; no request is sent

#### BS-29: more matches than the cap
**Traces to**: US-6 AS-3 · Edge Case
- **Given** 1,200 PDFs in nested folders, match cap 1,000 · **When** PDFs, no words · **Then** 1,000 hits sorted by path, `truncated` with reason `max_matches`, and the banner says so. The test asserts sorting and the count, **not** which 1,000 (NB-12)

#### BS-30: no folders without words
**Traces to**: US-6 AS-4 · Edge Case
- **Given** folder `pdfs.pdf/` · **When** PDFs, no words · **Then** the folder is not listed

#### BS-31: endpoint refuses empty words with no filter
**Traces to**: US-6 AS-2 (error side) · Error Path
- **Then** 400 `query is required unless a filter is set`

### 14.7 Agents (US-7)

#### BS-32: agent type filter
**Traces to**: US-7 AS-1 · Happy Path
- **When** an agent searches "report" with `file_types: ["spreadsheets"]` · **Then** exactly `report-q3.xlsx`, `report.csv`

#### Scenario Outline BS-33: agent and person get the same files, field by field
**Traces to**: US-7 AS-2 · Happy Path
- **Given** DS-4 plus DS-1 · **When** the same text condition and `<filter>` go through the agent tool and the endpoint · **Then** the two path sets are equal and non-empty, and differ from the unfiltered set

| filter |
|---|
| `file_types: ["other","spreadsheets"]` |
| `modified_after` only · `modified_before` only |
| `created_after` only · `created_before` only (on a probed-supported disk) |
| `min_size_bytes: 0` · `min_size_bytes` > 0 · `max_size_bytes` on a boundary |
| DS-7 content-only files with each filter (one admitted, one rejected per filter) |

#### BS-34: agent sees the creation-date count
**Traces to**: US-7 AS-3 · Edge Case
- **Then** the result text contains "4 files have no creation date and were left out"

#### BS-35: agent malformed date
**Traces to**: US-7 AS-4 · Error Path
- **When** `modified_after: "last tuesday"` · **Then** `grep: modified_after must be an RFC 3339 date-time such as 2026-12-01T00:00:00Z`

#### BS-36: agent filters, no pattern
**Traces to**: US-7 AS-5 · Alternate Path
- **When** `min_size_bytes: 104857600` and no pattern · **Then** every file of 100 MB and up is listed

### 14.8 Refusals (US-8)

#### BS-37: misspelt key
**Traces to**: US-8 AS-2 · Error Path
- **Given** validation off · **When** the key `modified_afer` is sent · **Then** 400 `invalid JSON body`, no search

#### Scenario Outline BS-38: invalid bodies under both validation settings
**Traces to**: US-8 AS-1, AS-3, AS-4, AS-5 · Error Path
- **When** `<body change>` is sent with validation off, then on · **Then** off: 400 with `<message off>`; on: 400 (any text) — except the null row, which is 200 under both

| body change | message off |
|---|---|
| created start = end | `created_after must be earlier than created_before` |
| min size -1 | `min_size_bytes must not be negative` |
| max size -1 | `max_size_bytes must not be negative` |
| `file_types: ["pdfs","pdfs"]` | `file_types must not repeat a type: pdfs` |
| `file_types`: the seven names plus a second `pdfs` | `file_types must have at most 7 entries` |
| `file_types: ["pdfs","images","pdfs"]` | `file_types must not repeat a type: pdfs` |
| filter set, `query` omitted | `query is required; send an empty string to list files by filters alone` |
| filter set, `query: null` | `query is required; send an empty string to list files by filters alone` |
| `modified_after: "2026-12-01"` | `invalid JSON body` |
| `min_size_bytes: "10"` (string) | `invalid JSON body` |
| `max_size_bytes: 9223372036854775808` | `invalid JSON body` |
| `modified_after: null` with words | — (200, treated as absent) |

### 14.9 Protected files (US-9)

#### BS-39: a second name for a protected file
**Traces to**: US-9 AS-1 · Error Path
- **Given** (Linux and macOS) a second name inside the workspace for a protected file, with a size and date unlike every other file · **When** size and modified filters that only that file would pass run through the endpoint and the agent tool, and a no-filter search lists hits · **Then** the file is never a hit, its size and dates appear nowhere in either response, and the filtered result is identical to the same search without that file
- **And** on macOS the same with a created filter

#### BS-40: a file changing kind during the search
**Traces to**: US-9 AS-2 · Error Path
- **Given** (Linux) a file listed as regular that is no longer a regular file when the new filters open it (deterministic test hook) · **When** a Created filter search runs through the **Library endpoint** · **Then** the search completes before its deadline, that file is refused and counted, and the walk slot is released: the test holds the other of the two shared walk slots for the whole check, and after the search returns it can still acquire the released slot (this check fails when the release is deliberately suppressed); the test frees every slot it took

### 14.10 Guide (US-10)

#### BS-41: knowledge base hides the filter row
**Traces to**: US-5 AS-4; E-15 · Edge Case
- **Given** Spreadsheets chosen · **When** a knowledge-base folder opens · **Then** no filter row, unfiltered vault search, no file result shown as knowledge results; back in a plain folder Spreadsheets is still chosen

#### BS-42: guide covers the filters
**Traces to**: US-10 AS-1, AS-2 · Happy Path
- **When** the docs audit checks `docs/library.md`, `docs/knowledge.md`, `docs/tools.md` and the generated tools page · **Then** every claim is true against the code

### 14.11 Edges and state

#### BS-43: Linux without birth time; zero values elsewhere
**Traces to**: US-3 AS-2; E-11, E-12 · Edge Case
- **Then** the file counts as "no creation date"

#### BS-44: no filters, no extra work (baseline)
**Traces to**: US-3 AS-4; 8.2 · Edge Case
- **Given** 200 files (with ignore files), no filter · **Then** the recorded opens equal the pre-change engine's opens on the same tree, ignore files and traversal included, and no creation date is read

#### BS-45: previous results are never relabelled
**Traces to**: US-5 AS-8 · Edge Case
- **Given** PDF results displayed · **When** the person switches to Images and the response is delayed (and once more with a 429 and its retry) · **Then** the PDFs stay with "Showing previous results while searching…", the summary still names PDFs, and the Images response replaces both together

#### BS-46: empty, words + filters
**Traces to**: US-5 AS-1 (empty side) · Alternate Path
- **Then** "No results for “budget” with these filters." and a Clear filters button that clears all four

#### BS-47: empty, filters only
**Traces to**: US-6 AS-5 · Alternate Path
- **Then** "No files under “Finance” match these filters." and Clear filters; after clearing, the folder listing shows and no request is sent

#### BS-48: lost mount after listing
**Traces to**: E-13 · Error Path
- **Given** a mount whose listing was read and whose root then fails, plus a healthy work tree · **When** a Created filter search runs · **Then** `truncated` with `root_lost` naming that mount, and hits from the healthy root still appear; contrast: one unreadable file under a healthy root gives `truncated:false` and one unreadable count

#### BS-49: tiny file budget with many rejected candidates
**Traces to**: 8.2 bounds; D-14 · Edge Case
- **Given** 500 files that all fail a created range and a Files limit of 10 · **Then** `truncated` with `max_files` and the counting reader records at most 10 creation-date reads

#### BS-50: content-only hits obey the filters
**Traces to**: US-5 AS-1, AS-6; E-23 · Happy Path
- **Given** DS-7 (words only inside the text, never in the name) · **When** "invoice" is searched with each filter in turn, through the endpoint and the agent tool · **Then** for each filter only the admitted file is a hit, with `match_kind: content`, `size_bytes` and `modified_at`; the rejected twin is counted; both callers return the same paths
- **And** with no filter both files are content hits carrying size and modified time

#### BS-51: over-long text never becomes a filters-only search
**Traces to**: US-6 AS-6; E-22 · Error Path
- **Given** PDFs chosen · **When** the person types 1,025 characters (and once while an earlier request is pending with a 429 retry due) · **Then** no request is sent, the pending request and its retry are cancelled, "Shorten it to search." shows and PDFs stays chosen
- **And When** the text is cut to exactly 1,024 characters · **Then** a search with those words and PDFs is sent

#### BS-52: the zero instant is a real bound
**Traces to**: US-2 AS-2; E-21 · Edge Case
- **Given** DS-2 · **When** `modified_before: "0001-01-01T00:00:00Z"` with the word "m" is sent (endpoint and tool) · **Then** no hits and `files_filtered_metadata` = 6
- **And When** `modified_after: "0001-01-01T00:00:00Z"` · **Then** all six files are hits

---

## 15. Technical design

Order: contract first (15.1), one writer, regenerated before any consumer code and again after any other landing touching `contracts/`.

### 15.1 Contract

**`FileSearchRequest.yaml`** — `query`: stays `required` and non-nullable, `minLength` 1 → **0**; description: "May be empty only when at least one filter is set (`file_types`, `include_globs`, or any date or size bound); then every file passing the filters is one hit with match_kind `name` and no content scan. Empty with no filter → 400." New optional fields (all `nullable: true`; null = absent, D-16):

```yaml
  file_types:
    type: array
    nullable: true
    uniqueItems: true
    maxItems: 7
    items:
      type: string
      enum: [documents, spreadsheets, slides, pdfs, images, code, other]
    description: >
      #2205. Only files whose extension (text after the last dot, letter case
      ignored) is in one of the named sets match; "other" = in none of the six
      named sets, or no extension. Multiple values are a union, ANDed with the
      globs. While any filter is set, only files are hits. Sets are defined
      once, in pkg/filegrep. Duplicates, unknown values and more than 7 entries
      are refused (400).
  modified_after:   { type: string, format: date-time, nullable: true, description: "On or after this instant (inclusive). Must be earlier than modified_before." }
  modified_before:  { type: string, format: date-time, nullable: true, description: "Strictly before this instant." }
  created_after:    { type: string, format: date-time, nullable: true, description: "Creation time on or after this instant. A file whose creation time is not reported never matches a created bound and is counted in stats.files_without_created_date. Creation times are read only when a created bound is set." }
  created_before:   { type: string, format: date-time, nullable: true, description: "Creation time strictly before this instant (same unknown rule)." }
  min_size_bytes:   { type: integer, format: int64, minimum: 0, nullable: true, description: "At least this many bytes (inclusive)." }
  max_size_bytes:   { type: integer, format: int64, minimum: 0, nullable: true, description: "At most this many bytes (inclusive); must be >= min_size_bytes." }
```

**`FileSearchHit.yaml`** — optional, never `required`: `size_bytes` (int64 ≥ 0, file hits only), `modified_at` (date-time UTC, file hits only), `created_at` (date-time UTC, file hits only, only when the request had a created bound; never null).

**`FileSearchResponse.yaml`** `stats` — optional, never `required`:
- `files_filtered_type` — candidates rejected by `file_types`.
- `files_filtered_metadata` — candidates rejected by a date or size bound, including unknown creation date.
- `files_without_created_date` — present exactly when the request had a created bound: candidates passing every earlier check whose creation time is unknown (D-15). A per-file read failure is `files_skipped_problems` (D-9).
- `files_visited` description amended: "files that passed the hidden, ignore and glob checks (candidates), including those then rejected by type or a date/size bound" (D-14). Unchanged in meaning when no filter is set.

**`openapi.yaml`** path description: one paragraph naming the filters, the files-only rule, strict decoding, the validation policy (D-16), the new 400 messages. No new path or status.

The agent tool's parameters are tool JSON schema (`pkg/tools/grep.go::GrepTool.Parameters`), not a wire contract.

### 15.2 Engine (`pkg/filegrep`)

- `Options` gains one filter value: `FileTypes`, modified/created bounds and min/max size, **each with its own presence flag** (D-19: a zero value is never "unset"). Empty `Query` + any filter = **list mode**: no matcher compiled, each admitted regular file is one `KindName` hit, no content job.
- **Order per file**: hidden → ignore → globs (`FilesFilteredGlob`) → **candidate: `FilesVisited++` and the Files-budget check** (D-14) → type (`FilesFilteredType`) → regular-file check when any date/size bound is set → metadata read (SEC-2) → size → modified → created (`FilesFilteredMetadata`; unknown also `FilesWithoutCreatedDate`) → name hit / content job. Without filters this is exactly today's order.
- **Metadata stage result**: admit, reject (with reason), or **fatal**. On a metadata or open failure the stage probes the root (`fs.Stat(root.FS, ".")`) exactly as `scanFile` does: root failed → fatal → existing root-loss path (`root_lost`, other roots continue); root healthy → per-file problem (D-9).
- **Metadata source (SEC-2)**: size, modified and creation time come only from a read that has passed the protected-file check for that name — e.g. the guard's full `Stat`, or a guarded entry adapter that runs the same check before exposing a record. No-filter hit details use the same path, only for hits about to be emitted.
- **Safe open (SEC-1)**: the Linux creation-date read obtains its handle through a root capability supplied by the caller that opens through the admitted `os.Root` with read-only non-blocking flags, checks the opened handle's kind, and returns that handle (the pattern of `pkg/tools/grep_scope.go::openRegularGrepEntry`). The engine depends only on a small interface (an optional method on the root's file system, or a field on `Root`); it never imports `pkg/tools` and never opens a host path.
- **Directory hits** suppressed under D-5; directories still walked and charged as today.
- `Hit` gains `Size`, `ModTime`, `Created`; the output-budget charge includes them.
- **Complexity caps**: `walkDir` ≤ 32, `scanFile` ≤ 35 (shrink-only list). The file branch's one existing `if !s.globAllowed(…)` becomes one call returning admit / reject / fatal that does its own counting, and the directory branch's glob check likewise — the fatal channel must survive this extraction. New functions stay under `.golangci.yaml` limits.
- **Creation time**, `created_linux.go` / `created_darwin.go` / `created_windows.go` (D-10), called only for regular candidates with a created bound after the cheaper checks:
  - Linux: handle from the SEC-1 capability; `unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_BTIME, &stx)` through `(*os.File).SyscallConn()`; known when `stx.Mask&unix.STATX_BTIME != 0` and `stx.Btime.Sec > 0`; `ENOSYS`/`EINVAL`/`EPERM` from the call → unknown; open failure → error (then root probe); a root without the capability (in-memory test file systems) → unknown.
  - macOS: `Birthtimespec` from the authorised file record (SEC-2); `Sec <= 0` or another `Sys()` type → unknown.
  - Windows: `CreationTime` from the authorised file record; zero or another type → unknown.
- **Type sets**: one exported ordered list (id → extensions, section 15.6) — the only copy in the code base; extension compared after lower-casing the text after the last dot.

### 15.3 Gateway (`pkg/gateway/rest_library_files_search.go`)

- `decodeAndValidateStrict` instead of `decodeAndValidate` (D-8).
- Before any other semantic check, a route-local check that the body's `query` member is present and a JSON string (not `null`), under both validation settings; otherwise 400 with the 8.2 text (D-16). The handler keeps using the generated request type; no parallel wire type.
- One new validation function after the existing bounds checks, in the order of section 8.2, with its exact messages; uses the generated enum's `Valid()` for types.
- Empty-words rule: `query is required unless a filter is set`.
- `buildFileSearchRoots` supplies the SEC-1 open capability and the SEC-2 authorised metadata path on every Library root (work tree, mounts, scoped sub-roots).
- Mapping: hit `size_bytes`/`modified_at` on file hits, `created_at` with a created bound (UTC); stats `files_filtered_type`, `files_filtered_metadata`, `files_without_created_date` (exactly with a created bound, possibly 0).
- Unchanged: rate limit, walk slot, carve-out guard, root-loss folding.

### 15.4 Agent tool (`pkg/tools/grep.go`)

- `Parameters` gains `file_types` (array of strings with the seven names as `enum`), the four date bounds (strings), `min_size_bytes`, `max_size_bytes` (integers); `required` becomes empty; `Execute` refuses "no pattern and no filter".
- `GrepTool` implements the registry's `NormalizeArgs` seam: it removes exactly the seven new filter keys when their value is `null`, and nothing else (D-21).
- `Execute` validates what the registry does not (date format, ranges, negative or too-large sizes, list length, repeats — in the 8.2 order) with the 8.2 tool messages, and passes the same filter into `filegrep.Options`. SEC-1 and SEC-2 apply to the agent roots exactly as to the Library roots.
- `grepStatsLine` adds "N outside the type filter", "N outside the date or size filters", and with a created bound "N files have no creation date and were left out". Per-hit lines unchanged (keeps the 64,000-character cap for paths).
- `Description`: one added passage naming the filters, the seven types and the creation-date rule; then `go run ./cmd/docsref` regenerates the tools page.
- No policy change and no new tool (see 18).

### 15.5 Screen (`src/components/library/search/`)

- **New `fileSearchFilters.ts`**: filter state type; presets (D-3); instant resolution (D-4: local calendar days, leap-day clamp, one resolution per logical request); size bounds; summary and empty-state wording; labels for the seven generated enum values (no extensions on the screen). Pure, unit-tested.
- **New `LibrarySearchFilters.tsx`**: the four `FilterMenu`s and the range `Dialog` (sections 10–12).
- **`useFileSearch.ts`**: takes the filter state and a separate **words-valid** flag; active only when the words are valid **and** (trimmed words are non-empty **or** a filter is set); invalid words (over 1,024 characters) cancel any pending request and its retry and send nothing (D-20) — empty text no longer means "invalid"; each logical request carries a **snapshot** {workspace, folder, words, filters, resolved instants}; the hook returns the displayed response **with its snapshot** plus `isShowingPrevious` while a newer request runs; the 429 retry reuses its snapshot; abort-previous unchanged.
- **Time limit (2026-12-23):** a search with any filter set asks for the server's full limit (`limits.deadline_ms` 10,000, 10 s); a search with no filter stays at 3,000 (3 s); the 429 retry sends the same value as the request it retries.
- **`LibrarySearchBar.tsx`**: filter row only in files mode (D-12); summary line from the displayed snapshot (D-18); previous-results note; empty states of 10.1; "left out" line (`data-testid="library-search-files-no-created-date"`); stats footer adds the two new counts; `FileHitRow` shows `formatLibrarySize(size_bytes)`, `formatRelative(modified_at)` (title = exact time) and "Created <date>". New tests in a new file `LibrarySearchBar.filters.test.tsx` (the existing test file is 1,720 lines; the warning is at 2,000).
- Wire types only from `src/lib/api/generated/`.

### 15.6 Wording and type sets

Summary line: `Searching “<words>” under “<folder>” — <filters>. Only files are shown.`; without words: `Listing files under “<folder>” — <filters>. Only files are shown.`; with no filter the line is today's, unchanged. Filter phrases joined with ", ": type names joined with ", "; "modified today" / "modified in the last 7 days" / "… 30 days" / "… 12 months" / "modified from <date> to <date>" / "modified from <date>" / "modified until <date>" (the To day as chosen); the same with "created"; size "under 100 KB" / "100 KB–1 MB" / "1–10 MB" / "10–100 MB" / "100 MB and up". Custom dates in the browser locale's medium date format (tests fix the locale).

Left-out line: `<n> files have no creation date and were left out.` / `1 file has no creation date and was left out.` Skip-line parts: `<n> outside the type filter`, `<n> outside the date or size filters`.

| Type (`file_types` id) | Extensions (letter case ignored) |
|---|---|
| Documents (`documents`) | doc, docx, odt, rtf, txt, md, markdown, pages |
| Spreadsheets (`spreadsheets`) | xls, xlsx, xlsm, ods, csv, tsv, numbers |
| Slides (`slides`) | ppt, pptx, odp, key |
| PDFs (`pdfs`) | pdf |
| Images (`images`) | png, jpg, jpeg, gif, webp, svg, bmp, tif, tiff, heic, heif, avif |
| Code (`code`) | go, py, js, jsx, ts, tsx, mjs, cjs, java, kt, swift, c, h, cpp, hpp, cs, rs, rb, php, sh, bash, zsh, ps1, sql, html, css, scss, json, yaml, yml, toml, xml |
| Other (`other`) | any extension not listed above, or none |

### 15.7 User-facing documentation (drafted by the implementing developers, audited before landing)

| Page | TODO | Drafted by |
|---|---|---|
| `docs/library.md` | New section **"How to search"** (the page has none today [V]): scope (folder and below, names and text contents, active workspace, PDF/Office contents not searched); the four filters and presets; custom range; filters alone list files; only files shown under filters; size and dates on hits; the creation-date rule, which files the "left out" count covers (D-15) and that some disks and network drives keep no creation date; previous-results note; Clear filters; filters reset when the Library closes; none inside a knowledge base | frontend developer |
| `docs/knowledge.md` (paragraph "The search bar searches whatever folder you are in") | Outside a knowledge base the bar offers Type, Modified, Created and Size filters (link); inside one it does not | frontend developer |
| `docs/tools.md` ("Where reading tools can look") | One sentence: `grep` can narrow by the seven file types, modified and created dates and size, and list files by filters alone | backend developer |
| `docs/reference/built-in-tools.md` | Regenerate with `go run ./cmd/docsref`; never hand-edit | backend developer |

---

## 16. Test-driven development plan

Every test below is written from this spec before the code. Each test is classified:
- **NEW** — new behaviour: must have a saved failing run on the pre-change code, then pass on the candidate.
- **BASE** — unchanged behaviour kept as a regression baseline: a saved passing run on the pre-change code and on the candidate (never claimed as NEW).
- **INSTR** — new test instrumentation (counting file systems, hooks, slot probes). Proof that it observes real work: with the assertion's expected value left **unchanged**, a known extra operation is introduced (for example one deliberate extra open through the same path, **including the SEC-1 open capability**, or a suppressed slot release) and the same assertion must fail; the failing run is saved. Changing the expected value is never accepted as this proof.

### 16.1 Hierarchy

| Level | Scope |
|---|---|
| Unit Go | `pkg/filegrep` filters, accounting, list mode, metadata stage, per-OS creation time |
| Unit TS | `fileSearchFilters.ts` |
| Integration Go | gateway handler on real temp folders; `grep` tool on the same trees |
| Integration TS | `LibrarySearchBar` + `LibrarySearchFilters` + `useFileSearch` with an injected fetcher |
| E2E | one new Playwright file against a real gateway |

### 16.2 Tests

| # | ID | Name | Level | Class | Traces | Verifies |
|---|---|---|---|---|---|---|
| 1 | T-U-01 | `TestFilter_SizeBoundsInclusive` | Unit Go | NEW | BS-16 | DS-3 |
| 2 | T-U-02 | `TestFilter_ModifiedHalfOpen` | Unit Go | NEW | BS-7, BS-8 | DS-2 incl. `m-edge7` |
| 3 | T-U-03 | `TestFilter_CreatedUnknownLeftOutAndCounted` | Unit Go | NEW | BS-12, BS-14, BS-43 | in-memory FS → unknown; mixed word/no-word candidates counted (D-15) |
| 4 | T-U-04 | `TestFilter_NoFilterNoExtraOpens` | Unit Go | BASE + INSTR | BS-13, BS-44 | the counter records every open (ignore files, traversal, content, metadata, SEC-1 capability); count equals the pre-change engine's on the same tree; zero creation reads; INSTR proof per 16 intro |
| 5 | T-U-05 | `TestFilter_CreatedAtMostOneOpenPerCandidate` | Unit Go (linux) | NEW | 8.2 | files failing type/size/modified never opened |
| 6 | T-U-06 | `TestFilter_DirectoriesSuppressedUnderFilters` | Unit Go | NEW | BS-21, BS-30 | D-5; descendants still found (`pdfs.pdf/inner.txt`) |
| 7 | T-U-07 | `TestFilter_TypeAndMetadataCounters` | Unit Go | NEW | BS-25 | first-failure counting; all-rejected and mixed cases; unknown-created subset |
| 8 | T-U-08 | `TestFilter_CandidatesChargeFilesBudget` | Unit Go | NEW | BS-49 | Files limit 10, 500 rejected candidates → `max_files`, ≤ 10 reader calls |
| 9 | T-U-09 | `TestFilter_HitCarriesSizeAndModTime` | Unit Go | NEW | BS-17, BS-24, BS-50 | name **and** content hits; file hits only; created only with a bound |
| 10 | T-U-10 | `TestListMode_EmptyQueryWithFilter` | Unit Go | NEW | BS-27, BS-29 | list mode; sorted; capped with `max_matches`; nested paths and two roots; no claim about which subset |
| 11 | T-U-11 | `TestFileTypes_SetsUnionOtherCase` | Unit Go | NEW | BS-2, BS-3 | DS-1 per type, unions incl. Other, case |
| 12 | T-U-12 | `TestMetadataStage_RootLossIsFatal` | Unit Go | NEW | BS-48 | root failing after listing → `root_lost`, healthy root's hits kept; single failing file → unreadable |
| 13 | T-U-13 | `TestMetadata_AuthorisedReadOnly` | Unit Go | NEW | BS-39 | a guard that refuses one name: its record is never used for matching or hit details |
| 14 | T-U-14 | `TestCreatedTime_Linux` | Unit Go (linux) | NEW | BS-11, BS-43 | the test's own direct `unix.Statx` probe decides "supported"; then created time within the write's wall-clock window, else unknown |
| 15 | T-U-15 | `TestCreatedTime_Darwin` | Unit Go (darwin) | NEW | BS-11, BS-43 | window oracle; zero → unknown |
| 16 | T-U-16 | `TestCreatedTime_Windows` | Unit Go (windows) | NEW | BS-11, BS-43 | window oracle; zero → unknown |
| 17 | T-U-17 | `TestCreatedTime_ReadFailureUnderHealthyRoot` | Unit Go (linux) | NEW | BS-15 | wrapper failing one open (not chmod — tests may run as root) |
| 18 | T-U-18 | `fileSearchFilters: date presets to instants` | Unit TS | NEW | BS-7, BS-8 | fixed clock; UTC and America/New_York; 2027-03-14 and 2027-11-07 (US clock changes); 2028-02-29 leap clamp; local midnight; one resolution reused for a retry across midnight |
| 19 | T-U-19 | `fileSearchFilters: size presets` | Unit TS | NEW | BS-16 | exact bounds |
| 20 | T-U-20 | `fileSearchFilters: wording` | Unit TS | NEW | BS-5, BS-20, BS-12, BS-46, BS-47 | exact strings of 15.6 and 10.1 |
| 21 | T-U-21 | `TestFilter_DateBoundPresenceAtZeroTime` | Unit Go | NEW | BS-52 | zero-instant upper bound excludes all; zero-instant lower bound admits all; the gateway and tool mappings keep presence |
| 22 | T-U-22 | `TestFilter_ContentOnlyHits` | Unit Go | NEW | BS-50 | DS-7: admitted twin is a `KindContent` hit with size and modified time, rejected twin counted, per filter; no-filter content hits carry metadata |
| 23 | T-I-01 | `TestLibraryFilesSearch_FilterValidation` | Integration Go | NEW | BS-6, BS-10, BS-18, BS-31, BS-38, BS-52 | every DS-5 row under validation off (exact text) and on (status); omitted / `null` / `""` / whitespace `query` with a filter |
| 24 | T-I-02 | `TestLibraryFilesSearch_StrictDecode` | Integration Go | NEW | BS-37 | D-8 |
| 25 | T-I-03 | `TestLibraryFilesSearch_ModifiedAndSizeRealFiles` | Integration Go | NEW | BS-7, BS-16, BS-19 | `os.Chtimes`, exact sizes; DS-4 incl. the content hit |
| 26 | T-I-04 | `TestLibraryFilesSearch_CreatedRealFiles` | Integration Go | NEW | BS-11, BS-12, BS-14 | independent probe selects the branch |
| 27 | T-I-05 | `TestLibraryFilesSearch_HitAndStatsFields` | Integration Go | NEW | BS-24, BS-25 | field presence rules of 15.1 |
| 28 | T-I-06 | `TestLibraryFilesSearch_NoFilterResponseUnchanged` | Integration Go | BASE | BS-13 | golden of hit paths and stats captured on the pre-change code (no protected alias in the fixture) |
| 29 | T-I-07 | `TestGrep_FiltersMatchLibraryEndpoint` | Integration Go | NEW | BS-33, BS-50 | every row of BS-33, the agent side called through a real `ToolRegistry` with the advertised `Parameters`; dropping any field from either caller fails a row |
| 30 | T-I-08 | `TestGrep_FilterArgErrors` | Integration Go | NEW | BS-35, BS-38 | through a real `ToolRegistry`: `null` for each new filter (accepted as absent), wrong scalar type, fractional size, unknown type (registry errors); every `Execute` message of 8.2, incl. eight types (seven plus a repeat), repeats, negative and too-large sizes |
| 31 | T-I-09 | `TestGrep_CountsInResult` | Integration Go | NEW | BS-34, BS-25 | the three stats sentences |
| 32 | T-I-10 | `TestGrep_FiltersWithoutPattern` | Integration Go | NEW | BS-36 | listing; no pattern + no filter refused |
| 33 | T-I-11 | `TestGrep_TypeFilter` | Integration Go | NEW | BS-32 | `file_types`, through a real `ToolRegistry` |
| 34 | T-I-12 | `TestFilesSearch_ProtectedAliasMetadata` | Integration Go (linux, darwin) | NEW | BS-39 | both callers; size/modified filters; no-filter hit details; created on macOS |
| 35 | T-I-13 | `TestLibraryFilesSearch_KindChangeDuringOpen` | Integration Go (linux) | NEW + INSTR | BS-40 | deterministic hook on the Library route: completes, refuses, counts; the test holds the other walk slot throughout and re-acquires the released one afterwards; INSTR proof: with release suppressed the re-acquire fails |
| 36 | T-I-14 | `LibrarySearchFilters: files mode only` | Integration TS | NEW | BS-41 | menus only in files mode; filters kept across a vault visit; no workspace → no filter row and zero requests |
| 37 | T-I-15 | `useFileSearch: snapshot and previous results` | Integration TS | NEW | BS-45 | delayed response, rapid change, 429 + retry, error, folder change, vault transition |
| 38 | T-I-16 | `LibrarySearchBar: left-out, skip and empty states` | Integration TS | NEW | BS-12, BS-25, BS-46, BS-47 | text, test ids, Clear filters |
| 39 | T-I-17 | `FileHitRow: size, modified, created` | Integration TS | NEW | BS-17, BS-24 | fixed clock and locale: "4d ago", "Dec 13", "18 KB"; none on directory hits |
| 40 | T-I-18 | `range dialog: draft, blank, inverted, cancel` | Integration TS | NEW | BS-9 | no request on blank/inverted/Cancel/Close/Escape; applied unchanged |
| 41 | T-I-19 | `filters persist and reset` | Integration TS | NEW | BS-22, BS-23 | words/folder/preview; reset on panel close |
| 42 | T-I-20 | `400 keeps filters; type label` | Integration TS | NEW | BS-26, BS-4 | banner; "PDFs +1" |
| 43 | T-I-21 | `keyboard-only journey` | Integration TS | NEW | section 11 | trigger names; focus into the dialog; the full Tab loop incl. Close and a skipped disabled Apply; nested Escape; focus return after Apply, Cancel and Close; Field error relationships; polite announcement |
| 44 | T-I-22 | `search activation` | Integration TS | NEW (filter, invalid text) + BASE (no filter) | BS-27, BS-28, BS-51 | initial "Searching…" status; empty box with a filter searches, without does not; 1,024 characters + filter searches, 1,025 sends nothing and cancels a pending request and its retry |
| 45 | T-E-01 | `library-search-filters: type filter` | E2E | NEW | BS-1, BS-2 | Spreadsheets / PDFs |
| 46 | T-E-02 | `library-search-filters: size and a past modified range` | E2E | NEW | BS-8, BS-16 | — |
| 47 | T-E-03 | `library-search-filters: Created Today` | E2E | NEW | BS-11, BS-12 | before asserting, the harness takes an **independent birth-time receipt** for the fixture files on the gateway's own disk (outside the product, e.g. the system `stat` tool's birth field, whose "unknown" output is checked on that runner first); the receipt alone selects the expected branch |
| 48 | T-E-04 | `library-search-filters: filters only and Clear filters` | E2E | NEW | BS-27, BS-47 | — |
| 49 | T-D-01 | docs audit + `scripts/check-docs-reference.sh` | Docs | — | BS-42 | — |

The "never known" creation branch is always covered by the in-memory file system (T-U-03) regardless of the CI disk.

### 16.3 Datasets

#### DS-1: file types (every name prefixed `k-`)

| # | Entry | Type | Traces |
|---|---|---|---|
| 1 | `a.pdf` | PDFs | BS-2 |
| 2 | `B.PDF` | PDFs | BS-2, BS-27 |
| 3 | `photo.JPG` | Images | BS-2 |
| 4 | `shot.png` | Images | BS-2 |
| 5 | `report-q3.xlsx` | Spreadsheets | BS-1, BS-2 |
| 6 | `report.csv` | Spreadsheets | BS-1, BS-2 |
| 7 | `deck.Pptx` | Slides | BS-2 |
| 8 | `report.md` | Documents | BS-1, BS-2 |
| 9 | `letter.docx` | Documents | BS-2 |
| 10 | `main.go` | Code | BS-2 |
| 11 | `conf.YAML` | Code | BS-2 |
| 12 | `clip.mp4` | Other | BS-3 |
| 13 | `archive.tar.gz` | Other | BS-3 |
| 14 | `README` | Other | BS-3 |
| 15 | folder `pdfs.pdf/` | never a hit under filters | BS-30 |
| 16 | `pdfs.pdf/inner.txt` | Documents | BS-2, T-U-06 |

(Path order uses byte order: `k-B.PDF` sorts before `k-a.pdf`.)

#### DS-2: modified ("now" = 2026-12-23 15:00 local)

| # | File | Modified | Today | 7 d | 30 d | 12 mo |
|---|---|---|---|---|---|---|
| 1 | `m-midnight.txt` | 2026-12-23 00:00:00 | yes | yes | yes | yes |
| 2 | `m-1h.txt` | 2026-12-23 14:00 | yes | yes | yes | yes |
| 3 | `m-3d.txt` | 2026-12-20 15:00 | no | yes | yes | yes |
| 4 | `m-edge7.txt` | 2026-12-16 23:59:59 | no | no (start 2026-12-17 00:00) | yes | yes |
| 5 | `m-20d.txt` | 2026-12-03 15:00 | no | no | yes | yes |
| 6 | `m-400d.txt` | 2025-11-18 15:00 | no | no | no | no |

Custom To = 2026-12-13 → end 2026-12-14 00:00 (exclusive): rows 5, 6.

#### DS-3: sizes

| Bytes | Preset |
|---|---|
| 0, 102,399 | Under 100 KB |
| 102,400, 1,048,575 | 100 KB – 1 MB |
| 1,048,576 | 1 – 10 MB |
| 10,485,760 | 10 – 100 MB |
| 104,857,600 (sparse) | 100 MB and up |

#### DS-4: combined (folder `Finance`)

| File | Size | Modified | BS-19 hit? | Why not |
|---|---|---|---|---|
| `Q3 budget.xlsx` | 2,000,000 | 4 days ago | yes | — |
| `old/budget-draft.csv` | 18,000 | 14 days ago | no | size |
| `budget notes.md` | 2,000,000 | 4 days ago | no | type |
| `budget-2024.xlsx` | 2,000,000 | 400 days ago | no | modified |
| `forecast.xlsx` | 2,000,000 | 4 days ago | no | words |
| folder `budget-archive/` | — | — | no | folder (D-5) |
| `totals.csv` (text contains "budget", name does not) | 2,000,000 | 4 days ago | yes (content hit) | — |

#### DS-5: requests — the rows of BS-38 plus: equal modified bounds; reversed modified bounds; min 2,000 / max 1,000 (400); min = max = 1,000 (200); empty words and no filter (400); `query: ""` with `min_size_bytes: 0` (200, list mode); words "   " with `min_size_bytes: 0` (200, list mode); `file_types: ["videos"]` (400); key `modified_afer` (400); `modified_before: "0001-01-01T00:00:00Z"` with words (200, no hits). Every row under both validation settings.

#### DS-6: creation dates

| Source | Expected under Created: Today |
|---|---|
| in-memory FS, 12 candidates (some containing the words) | 0 hits; count 12 |
| in-memory FS, 1 | 0 hits; count 1 |
| real temp dir, probed supported | all, with `created_at` today |
| real temp dir, probed unsupported | 0 hits; count = candidates |
| injected zero value | unknown → counted |
| one failing open, healthy root | unreadable only |
| root failing after listing | `root_lost` |

#### DS-7: content-only pairs (folder `Content`; every file's text contains "invoice", no name does)

| Pair (admitted / rejected) | Filter |
|---|---|
| `c-a.txt` / `c-a.json` | Documents |
| `c-small.txt` (2,000 bytes) / `c-big.txt` (2,000,000 bytes) | Under 100 KB |
| `c-new.txt` (modified 1 hour ago) / `c-old.txt` (400 days ago) | Modified: Last 30 days |

### 16.4 Regression

| Kept behaviour | Existing tests (unchanged) | New |
|---|---|---|
| No-filter results and stats | all `pkg/filegrep` tests; 13 gateway search tests; `_carveout_test.go`; `pkg/tools/grep_*_test.go` | T-I-06 |
| Literal / smart-case / all-words | `multiterm_test.go`, `matcher_test.go`, `useFileSearch.test.ts` | — |
| Two-slot limit, 429 retry once | `TestLibraryFilesSearch_ConcurrencyCapAndCancel`, `_SemaphoreIsSharedWithTheAgentTool` | T-I-13 slot release |
| Over-long text message | existing long-query cases in `LibrarySearchBar.test.tsx` | T-I-22 |
| Agent argument errors | `pkg/tools/grep_test.go::TestGrepTool_ArgValidation` (calls the tool directly) | T-I-08 (through the registry) |
| `root_lost` over mounts | `TestLibraryFilesSearch_*RootLost`, `_MountScope` | T-U-12 |
| Protected-file guard | carve-out tests | T-U-13, T-I-12 |
| Vault search | vault cases in `LibrarySearchBar.test.tsx`, `useVaultSearch.test.ts` | T-I-14 |

No existing test pins the "query is required" text [V], so the empty-words change alters no test. Strict decoding could fail an existing test that sends an unknown key [I: none seen]; such a test is reported, not a reason to keep lenient decoding.

### 16.5 Per-OS testing of the creation-date code

CI runs Go tests on Linux plus a few named Windows jobs; there is **no macOS Go job**. `build.yml` cross-compiles production code for macOS and Windows on every pull request but compiles no test files for them [V].

| OS | Compile proof | Run proof |
|---|---|---|
| Linux | normal CI | T-U-05, T-U-14, T-U-17, T-I-04, T-I-12, T-I-13 in normal CI |
| Windows | local `CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go vet -tags goolm,stdjson ./pkg/filegrep/` (type-checks tests) + `build.yml` | **new CI step** on `windows-latest` in `cross-platform.yml`: `go test -tags goolm,stdjson -count=1 -p 1 -v -run '^TestCreatedTime_Windows$' ./pkg/filegrep/`, failing unless the named test reports PASS |
| macOS | local `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go vet -tags goolm,stdjson ./pkg/filegrep/` + `build.yml` | **named hands-on check on a macOS machine** at the exact candidate commit: `CGO_ENABLED=0 go test -tags goolm,stdjson -count=1 -p 1 -v -run '^(TestCreatedTime_Darwin|TestFilesSearch_ProtectedAliasMetadata)$' ./pkg/filegrep/ ./pkg/gateway/` with saved log and exit code; then UAT U-09 on a macOS-hosted instance |

The landing evidence carries all three rows.

---

## 17. Acceptance rows (run on the exact candidate version)

Prerequisite for any agent-driven row: record the approved provider/model for this run and its approval before any paid call. Tester and independent validator use separate instances, accounts and browsers. **Every row's evidence**: screenshot(s) with workspace and folder visible; the request/response from the browser's network log where named; the run's cost; and a one-line "Does it make sense to a person?" assessment.

| Row | Setup | Steps | Expected |
|---|---|---|---|
| U-01 | DS-1 uploaded | "report" + Spreadsheets | the two spreadsheets; line names Spreadsheets |
| U-02 | same | PDFs + Images | two PDFs incl. `B.PDF`, two images; label "PDFs +1" |
| U-03 | same | Other, then add Spreadsheets | three Other files; then plus two spreadsheets |
| U-04 | DS-3 sizes | each size preset | DS-3 |
| U-05 | fresh uploads | Modified: Today; then custom To = a day last month | all; then none, line names the range |
| U-06 | DS-1, empty box | PDFs | both PDFs, "Listing files under …"; the summary names the folder by its full library path |
| U-07 | DS-4 | "budget" + Spreadsheets + Last 30 days + 1 – 10 MB | only `Q3 budget.xlsx` and `totals.csv`; folder absent; "Only files are shown." |
| U-08 | agent with `grep` in DS-4 | ask for spreadsheets in Finance modified in the last 30 days, 1–10 MB, containing "budget" | tool card shows `file_types`, bounds; answer names only `Q3 budget.xlsx` and `totals.csv`; record the effective `grep` permission |
| U-09 | **macOS-hosted** instance, 3 new files | Created: Today | all three with today's creation date; no left-out line |
| U-10 | Linux instance | take an independent birth-time receipt for the new files on that instance's disk, then Created: Today | the branch the receipt selects: all listed with dates, or none with "N files have no creation date…" (N = files) |
| U-11 | Spreadsheets chosen in an ordinary folder | open a note inside a knowledge-base folder through a chat link (the Library follows the address; with a filter set the list shows no folders to click), then go up with the path at the top | no filter row and no file search inside the knowledge base; still chosen after (the way up lands at the workspace top level when the two folders are siblings) |
| U-12 | filters set | open a hit, Back; close and reopen the panel | filters kept after Back; reset after reopen |
| U-13 | keyboard only | choose a type, open Custom range, set an inverted range, fix it, apply, clear | section 11 contract holds; focus returns to the trigger |
| U-14 | 375 / 768 / 1280 px | filter row and range dialog at each width | no horizontal scroll; all controls reachable |
| U-15 | PDFs results already shown. Repeat both variants on a slowed connection, so the answer takes clearly longer than 250 ms | Two variants. (1) With a word in the box, change PDFs to Images. (2) With the box empty, add Images first, then remove PDFs | The note "Showing previous results while searching…" appears while the answer is still out. The summary line still describes the previous results and names the folder by its full library path. The new answer then replaces the rows and the summary together. PDFs are never shown under an Images label |
| U-16 | PDFs chosen, and a search result is already showing | Type or paste too long a text (1,025 characters) into the search box | Search switches off and the normal folder listing returns. "Shorten it to search." shows, and PDFs stays chosen. PASS: the folder listing is back and the search summary line is gone. FAIL: the old hit rows are still listed together with the search summary line |

The summary line names the folder by its full library path (chief architect, 23:33Z). That wording is correct; a row that checks the summary line checks that path, not a shortened folder name.

---

## 18. Reachability

Three separate pieces of evidence, never merged:

| Claim | Evidence at landing |
|---|---|
| **Registered** | `grep` is registered for agent execution (`pkg/agent/instance.go`, `tools.NewGrepTool` in tool registration [V]) and in the built-in catalog (`pkg/gateway/grep_tools_wire.go::grepBuiltinMetadata` [V]); the new arguments appear in the advertised schema and pass the real registry path (T-I-07, T-I-08, T-I-11 run through `ToolRegistry`) |
| **Permitted** | global default `grep: allow` (`pkg/config/defaults.go` [V]); per-agent overrides stay sparse by design (root `CLAUDE.md`, Hard Constraint 6); U-08 records the effective permission on the candidate. No per-agent policy is added |
| **Invoked** | U-08: a real agent call carrying the new arguments; E2E T-E-01..04 and U-01..U-15: a person using the filter row (rendered by `LibrarySearchBar` from `LibraryExplorer.tsx` with the active workspace [V]) |

Delivery is reported in two separate lines: *code correct and tested*; *reachable by a person and an agent*.

---

## 19. Requirements, success criteria, traceability

### 19.1 Functional requirements

- **FR-001**: The Library search in a plain folder or mount MUST offer a Type filter with exactly the seven chips.
- **FR-002**: A chosen type MUST match files by the sets of 15.6, letter case ignored, defined once in `pkg/filegrep` and sent as `file_types`.
- **FR-003**: Several types, including Other, MUST combine as a union.
- **FR-004**: Other MUST match files in none of the six sets, including no extension.
- **FR-005**: Modified filtering MUST use an inclusive start and exclusive end with the presets and calendar rules of D-3/D-4.
- **FR-006**: Created filtering MUST use the same rules; unknown creation dates MUST NOT match and MUST be counted per D-15; screen and agent MUST state the count with the exact sentence when above zero.
- **FR-007**: Creation dates MUST NOT be read without a created bound.
- **FR-008**: Size filtering MUST use inclusive bounds and the presets of D-3.
- **FR-009**: With at least one filter and no words, the system MUST list every file passing the filters, sorted by path, possibly cut off with a stated reason (founder Q2205-E yes).
- **FR-010**: Empty words with no filter MUST be refused (400 `query is required unless a filter is set`); the screen MUST send no request. Invalid words (over 1,024 characters) MUST send no request even with filters, and MUST cancel a pending request and its retry (D-20).
- **FR-011**: While any filter is set, or there are no words, only files MUST be hits.
- **FR-012**: File hits MUST carry size and modified time; directory hits neither; creation time only with a created bound.
- **FR-013**: The response MUST count type rejections and date/size rejections separately, once per file at its first failing check; the screen's skip line and the agent's stats line MUST show them when above zero.
- **FR-014**: The endpoint MUST refuse every invalid input of 8.2 with 400 and no search under both validation settings, with the exact texts when validation is off; MUST refuse unknown members; MUST treat `null` in a new filter field as absent; MUST refuse an omitted or `null` `query`.
- **FR-015**: `grep` MUST accept the same filters with the same rules through the same engine, on the real registry path; a `null` new filter argument MUST be treated as absent; refusals MUST follow 8.2 (registry errors for shape and enum, exact `grep:` messages for the rest).
- **FR-016**: The summary line MUST describe the request whose results are displayed, name every filter, and say "Only files are shown." under FR-011.
- **FR-017**: Filters MUST persist across typing, clearing words, folder moves and preview, reset on panel close, and never be saved or put in the address.
- **FR-018**: The filter row MUST NOT appear inside a knowledge base or with no workspace.
- **FR-019**: Every candidate MUST be charged to the Files budget before type or metadata checks.
- **FR-020**: Search scope MUST stay the active workspace's requested folder and mounts.
- **FR-021**: (SEC-1) Every open caused by the new filters MUST be non-blocking, through the admitted root, with the opened handle checked to be a regular file and that same handle used.
- **FR-022**: (SEC-2) Metadata MUST be used for matching or display only after the protected-file check passed for that name; a protected file's metadata MUST NOT appear or change a result through any name.
- **FR-023**: A root failing during the metadata stage MUST be reported as `root_lost`; a single failing file under a healthy root as unreadable.
- **FR-024**: The screen MUST implement the states of section 10, the keyboard contract of section 11 and the component mapping of section 12.
- **FR-025**: `docs/library.md`, `docs/knowledge.md`, `docs/tools.md` and the generated tools page MUST describe the filters as built.
- **FR-026**: A date bound MUST count as set whatever its value, including the zero instant (D-19).
- **FR-027**: Name hits and content hits MUST obey the same filters and carry the same metadata.

### 19.2 Success criteria

- **SC-001**: Every NEW test has a saved failing run on the pre-change code and passes on the candidate; every BASE test passes on both; every INSTR test was shown to fail on a known extra operation with its expected value unchanged.
- **SC-002**: T-I-06 golden identical before and after.
- **SC-003**: No filter → open count equal to the pre-change engine's on the same tree, and zero creation reads (T-U-04).
- **SC-004**: Creation reads ≤ candidates passing type/size/modified (T-U-05) and ≤ the Files limit (T-U-08).
- **SC-005**: `TestCreatedTime_Windows` PASS on `windows-latest` in candidate CI; the macOS hands-on log shows both named tests PASS with exit 0 at the candidate SHA; both cross-OS `go vet` checks exit 0.
- **SC-006**: `make verify-contracts` passes.
- **SC-007**: `scripts/check-docs-reference.sh` passes; the docs audit reports no false claim.
- **SC-008**: U-01..U-16 PASS by tester and validator, with cost and person-sense fields filled.
- **SC-009**: gocyclo of `walkDir` ≤ 32 and `scanFile` ≤ 35.
- **SC-010**: T-I-12 and T-I-13 pass on Linux (CI) and T-I-12 on macOS (hands-on check); T-I-13's suppressed-release probe fails as required.

### 19.3 Traceability

| FR | US | BDD | Tests |
|---|---|---|---|
| FR-001 | US-1 | BS-4 | T-I-20, T-E-01 |
| FR-002 | US-1 | BS-1, BS-2, BS-6 | T-U-11, T-I-11, T-I-01, T-E-01 |
| FR-003 | US-1 | BS-2, BS-3 | T-U-11 |
| FR-004 | US-1 | BS-3 | T-U-11 |
| FR-005 | US-2 | BS-7, BS-8, BS-9, BS-10 | T-U-02, T-U-18, T-I-03, T-I-18, T-I-01, T-E-02 |
| FR-006 | US-3, US-7 | BS-11, BS-12, BS-14, BS-34, BS-43 | T-U-03, T-U-14..16, T-U-20, T-I-04, T-I-09, T-I-16, T-E-03 |
| FR-007 | US-3 | BS-13, BS-44 | T-U-04, T-I-05, T-I-06 |
| FR-008 | US-4 | BS-16, BS-18 | T-U-01, T-U-19, T-I-03, T-I-01, T-E-02 |
| FR-009 | US-6 | BS-27, BS-29, BS-36 | T-U-10, T-I-22, T-I-10, T-E-04 |
| FR-010 | US-6 | BS-28, BS-31, BS-51 | T-I-01, T-I-22, U-16 |
| FR-011 | US-5, US-6 | BS-21, BS-30 | T-U-06 |
| FR-012 | US-4, US-5 | BS-17, BS-24 | T-U-09, T-I-05, T-I-17 |
| FR-013 | US-5 | BS-25 | T-U-07, T-I-09, T-I-16 |
| FR-014 | US-8 | BS-37, BS-38 | T-I-01, T-I-02 |
| FR-015 | US-7 | BS-32, BS-33, BS-35, BS-36 | T-I-07, T-I-08, T-I-10, T-I-11 |
| FR-016 | US-1, US-5 | BS-5, BS-20, BS-45 | T-U-20, T-I-15 |
| FR-017 | US-5 | BS-22, BS-23, BS-26 | T-I-19, T-I-20 |
| FR-018 | US-5 | BS-41 | T-I-14 |
| FR-019 | US-5 | BS-49 | T-U-08 |
| FR-020 | US-5 | BS-19 | T-I-03; regression 16.4 |
| FR-021 | US-9 | BS-40 | T-I-13, T-U-05 |
| FR-022 | US-9 | BS-39 | T-U-13, T-I-12 |
| FR-023 | US-3 | BS-15, BS-48 | T-U-12, T-U-17 |
| FR-024 | US-5, US-6 | BS-9, BS-45, BS-46, BS-47 | T-I-15, T-I-16, T-I-18, T-I-21, U-13, U-14 |
| FR-025 | US-10 | BS-42 | T-D-01 |
| FR-026 | US-2 | BS-52 | T-U-21, T-I-01 |
| FR-027 | US-5 | BS-19, BS-50 | T-U-09, T-U-22, T-I-03, T-I-07 |

Every BS-1..BS-52 appears in at least one row.

---

## 20. Implementation order and responsibilities

| Area | Responsibility |
|---|---|
| Backend | contract and regeneration; `pkg/filegrep` incl. the three OS files; gateway handler and roots; `grep.go` (parameters, normaliser, validation, description); Windows CI step; generated tools page; `docs/tools.md` |
| Frontend | `src/components/library/search/*`; `docs/library.md`; `docs/knowledge.md` |
| Rule | one writer per file |

```
1  contract (15.1) + regeneration, one atomic commit           <- everything else waits
2  tests of section 16 (NEW with saved failing runs; BASE receipts; INSTR proofs)
3  in parallel: backend 15.2-15.4 (+ Windows CI step)  |  frontend 15.5-15.6
4  typecheck; Windows and macOS go vet of ./pkg/filegrep/
5  user-facing docs (15.7), audited against the built behaviour
6  candidate: full CI, macOS check (16.5), acceptance rows U-01..U-16;
   regenerate contracts if another change touched contracts/ in the meantime
```

---

## 21. Ambiguity self-audit

| # | Gap | Resolution |
|---|---|---|
| A-1 | Filters without words | founder, 3.1 |
| A-2 | Type list location | architecture lead, 3.2 |
| A-3 | Safe open, metadata authorisation | SEC-1, SEC-2 (requirements) |
| A-4 | Range ends; presets; calendar edges | D-1..D-4 |
| A-5 | Folders under filters | D-5 |
| A-6 | Hit metadata; nullability | D-6 |
| A-7 | Counters, budget, count population | D-7, D-14, D-15 |
| A-8 | Validation under both settings; nulls | D-8, D-16 |
| A-9 | Failure classes | D-9 |
| A-10 | Displayed vs current filters | D-18 |
| A-11 | Range overlay and focus | D-17, section 11 |
| A-12 | Capped ordering | 3.2 (sorted, may be cut off) |
| A-13 | macOS package documents | E-5, accepted, Unknown |
| A-14 | Related open work on the same files | confirmed at planning, outside this document |
| A-15 | Omitted / null `query` | D-16 |
| A-16 | Zero-instant bounds | D-19 |
| A-17 | Over-long text with filters | D-20 |
| A-18 | Agent nulls and registry errors; `file_types` check order | D-21, D-22 |

---

## 22. Holdout evaluation scenarios (not in the test plan or traceability; for an outside evaluator after the build)

| # | Category | Setup | Action | Expected |
|---|---|---|---|---|
| H-1 | Happy | mounted folder with phone photos (`IMG_1234.HEIC`) and documents | Images | every photo incl. `.HEIC`; no documents |
| H-2 | Happy | last week's and last year's reports | Modified: Last 7 days + "report" | only last week's |
| H-3 | Happy | ask an agent which PDFs over 5 MB are in Research | — | tool card shows `file_types: pdfs` and a size bound; answer matches the screen |
| H-4 | Error | send a filter with a typo key | — | 400, no results |
| H-5 | Error | custom Created range ending before it starts | — | inline message; nothing searched |
| H-6 | Edge | network share without creation dates | Created: Last 30 days | none listed; the line counts them |
| H-7 | Edge | 5,000 small files | Size: 100 MB and up | answer within the interactive budget or a stated early stop — never a silent empty list |

---

## 23. Prerequisites, setup, stack

| Topic | Value |
|---|---|
| Platforms | Linux, macOS, Windows. Linux creation dates need kernel support for birth time and a disk that reports it; otherwise "no creation date" (Hard Constraint 4) |
| Runtimes | Go per `go.mod`; Node per `package.json` |
| New services, network, settings | none |
| Accounts | agent-driven acceptance runs: the approved provider and model, approval recorded before the run |
| Setup | stub `pkg/gateway/spa/` in a fresh worktree; build tags `goolm,stdjson`, `CGO_ENABLED=0`; one narrow local test at a time; never the full Go suite locally |
| Stack | Go standard library; `golang.org/x/sys` v0.50.0 (existing); `doublestar/v4` v4.10.0 (unchanged); kit `FilterMenu`, `Dialog`, `DatePicker`, `Field`, `Button` |
| Footprint | a few fields per hit; no background work (Hard Constraint 3) |

---

## 24. Verification log

| Check | Result |
|---|---|
| Base | `cebd68478`; #2082 (`9309d2c89`) is an ancestor [V] |
| Contract, handler, engine, tool, screen | read on the base (section 4.1) [V] |
| SEC-1 reference | `pkg/tools/grep_scope.go::openRegularGrepEntry` (also admits directories); `pkg/tools/resolvepath_regular_unix.go::regularReadOpenFlags` (read-only + non-blocking); Windows variant read-only [V] |
| Guard behaviour | `pkg/tools/grep.go::carveOutFS` `Open`/`Stat` apply the protected-file check [V] |
| Tool argument path | `pkg/tools/registry.go::ToolRegistry.ExecuteWithContext` runs `NormalizeArgs` (opt-in) then `validateToolArgs`; `pkg/tools/validate.go` checks required, types, integer fraction, array item types and enums only [V] |
| Shared formatter and Dialog | `src/lib/formatRelative.ts::formatRelative` ("Nd ago" under a week, then a short local date); `src/components/ui/dialog.tsx::DialogContent` adds a tabbable Close; `::DialogFooter` secondary before primary [V] |
| Long text | `LibrarySearchBar.tsx::LibrarySearchBar` passes `''` when over `VAULT_SEARCH_QUERY_MAX_CHARS` (1,024, `useVaultSearch.ts`) [V] |
| Walk slots | `pkg/filegrep/semaphore.go`: two shared slots, `TryAcquireNow`, `Release` [V] |
| Decoding | `pkg/gateway/rest_inbound_validate.go::decodeAndValidate` / `::decodeAndValidateStrict` [V] |
| Nullable precedent | `nullable: true` used in existing schemas (e.g. `Agent.yaml`) [V] |
| Kit catalogue | `design-system/catalog.json` lists field, dialog, filter-menu, date-picker, button, popover [V] |
| Agent wiring | `pkg/agent/instance.go` registers `tools.NewGrepTool`; `pkg/gateway/grep_tools_wire.go::grepBuiltinMetadata`; `pkg/config/defaults.go` `"grep": "allow"` [V] |
| Platform and x/sys facts | section 4.4 [V] |
| Complexity caps | `scripts/budgets/gocyclo.txt`: `state.walkDir 32`, `state.scanFile 35` [V] |
| CI per OS | `cross-platform.yml` (Linux matrix; macOS removed; Windows production cross-compile and named Windows jobs), `build.yml` (`make build-all` on PRs) [V] |
