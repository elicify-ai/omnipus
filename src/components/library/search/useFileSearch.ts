// useFileSearch — the server-state half of the Library search bar's FILES kind
// (unified-search-and-grep-spec.md workstream B/C, US-2/US-4). Mirrors
// useVaultSearch.ts's division of labour — debounce, request, and response
// shaping — but with a different concurrency discipline (MV-11):
//
// ── Why this hook manages its OWN AbortController instead of leaning on
//    TanStack Query's per-key caching (the way useVaultSearch/useKnowledgeSearch
//    do) ─────────────────────────────────────────────────────────────────────
//
// The vault/knowledge hooks solve out-of-order responses by giving every
// distinct query text its OWN cache entry — a late answer to an old query
// writes into a cache nobody reads any more, but the OLD REQUEST ITSELF is
// never cancelled; it just runs to completion in the background.
//
// The engine behind file search holds a shared, gateway-wide 2-slot walk
// semaphore (MV-11) — leaving superseded walks running would starve that
// scarce resource on every keystroke. So this hook holds AT MOST ONE search
// in flight: a debounced query change aborts whatever was still running via
// `AbortSignal` before starting the next one, which cancels the server-side
// walk too (searchFiles/`request()` pass the signal straight to `fetch()`).
//
// ── 429 (busy) handling (MV-11) ──────────────────────────────────────────
//
// The endpoint sits behind the same 2-slot semaphore agent `grep` calls share.
// An over-cap REST request answers 429 with `Retry-After`. The bar must never
// error-flash a typist over that — it keeps whatever results are already on
// screen, waits 500 ms, and retries EXACTLY ONCE. A second failure (429 again,
// or anything else) surfaces as a normal error; this is a grace period for a
// transient collision with another search, not infinite silent retrying.
//
// ── "Am I still the answer anyone is waiting for?" ──────────────────────
//
// Every fetch's resolution (success OR failure) is checked against a request
// token before touching state. A response for a request this hook itself
// superseded (new keystroke, folder navigated away from, query cleared) is
// simply discarded — this also means an aborted fetch's rejection never has
// to be told apart from a real network failure by inspecting error shape.
//
// ── Filters and snapshots (#2205, library-search-2205-spec.md 15.5) ──────
//
// The hook also takes the bar's filter state and a separate `wordsValid`
// flag. It searches only while the words are valid AND (the trimmed words are
// non-empty OR a filter is set): filters alone list files (US-6), and text
// over the length limit sends nothing at all, even with filters, cancelling
// any pending request and its retry (D-20). Each logical request carries a
// SNAPSHOT — workspace, folder, words, filters and the instants those filters
// resolved to, read from the clock once. The 429 retry re-sends that same
// snapshot's body (D-4), and the hook returns the displayed response together
// with the snapshot that produced it, plus `isShowingPrevious` while a newer
// request is still pending — so the bar describes the results on screen, never
// the controls' current state (D-18).

import { useEffect, useRef, useState } from 'react'
import { searchFiles } from '@/lib/api'
import { ApiError } from '@/lib/api-error'
import type { components } from '@/lib/api/generated/openapi-types'
import {
  NO_FILTERS,
  filtersKey,
  filtersToRequestFields,
  hasAnyFilter,
  type FileSearchFilterFields,
  type FileSearchFilters,
} from './fileSearchFilters'

export type FileSearchRequest = components['schemas']['FileSearchRequest']
export type FileSearchResponse = components['schemas']['FileSearchResponse']
export type FileSearchHit = components['schemas']['FileSearchHit']

/** Same figure as the vault/knowledge bars — a typed word is one request. */
export const FILE_SEARCH_DEBOUNCE_MS = 250

/** MV-11: the human bar's interactive deadline for a search with NO filter
 *  set — a person waiting on a keystroke gets the tighter bound. As soon as
 *  any filter (type, size, modified or created date) is set, the request asks
 *  for FILE_SEARCH_FILTERED_DEADLINE_MS instead (#2205,
 *  library-search-2205-spec.md 15.5, 2026-12-23). The 429 retry re-sends its
 *  request's body, so it carries the same value. A new word or filter click
 *  still aborts the running request when its replacement is sent, so the
 *  longer limit never keeps a superseded walk running. */
export const FILE_SEARCH_DEADLINE_MS = 3000

/** The server's full time limit (`filegrep.DefaultDeadline`, 10s, also its
 *  cap), asked for as soon as any filter is set (#2205). */
export const FILE_SEARCH_FILTERED_DEADLINE_MS = 10000

/** MV-11: wait this long after a 429 before the one permitted retry. */
export const FILE_SEARCH_RETRY_DELAY_MS = 500

/** The seam the component and its tests inject. Production default below. */
export type FileSearchFn = (
  workspaceId: string,
  body: FileSearchRequest,
  signal?: AbortSignal,
) => Promise<FileSearchResponse>

/** postFileSearch — the production fetcher: simply the shared client. */
export const postFileSearch: FileSearchFn = (workspaceId, body, signal) =>
  searchFiles(workspaceId, body, signal)

/** What one logical request asked for (D-18). The instants are resolved once,
 *  when the request starts, and reused by its retry (D-4). */
export interface FileSearchSnapshot {
  /** Identity of the logical request: workspace, folder, words and filters. */
  key: string
  workspaceId: string
  folderPath: string
  /** Trimmed words; '' for a filters-only listing. */
  words: string
  filters: FileSearchFilters
  /** The filter fields as sent, with resolved instants. */
  fields: FileSearchFilterFields
}

export interface UseFileSearchOptions {
  /** null = the Library virtual root — there is no folder to search. */
  workspaceId: string | null
  /** Workspace-relative folder currently browsed; scopes the walk
   *  (`FileSearchRequest.path`). '' searches the whole workspace root. */
  folderPath: string
  /** Raw, undebounced text straight from the input. */
  query: string
  /** False when the text is invalid (over the length limit): nothing is sent,
   *  even with filters, and any pending request and retry are cancelled
   *  (D-20). Empty text is not invalid. Defaults to true. */
  wordsValid?: boolean
  /** The bar's filter state (#2205). Defaults to no filters. */
  filters?: FileSearchFilters
  /** False suppresses every request — used when the bar is in a different
   *  mode (e.g. a vault folder, where useVaultSearch is the active hook). */
  enabled?: boolean
  debounceMs?: number
  searchFn?: FileSearchFn
}

export interface UseFileSearchResult {
  /** The words the current (debounced) request is for. */
  debouncedQuery: string
  /** True when the bar should show search results instead of the folder
   *  listing: valid words that are non-empty, or any filter. */
  isActive: boolean
  isDebouncing: boolean
  isFetching: boolean
  isBusy: boolean
  /** True while retrying after a 429 — the caller may use this to avoid
   *  double-announcing "Searching…", though the default UI does not. */
  isRetrying: boolean
  error: Error | null
  /** The displayed response; may belong to an earlier request (see
   *  `isShowingPrevious`). */
  response: FileSearchResponse | undefined
  /** The request that produced `response` (D-18). */
  snapshot: FileSearchSnapshot | undefined
  /** True while a newer request is pending and `response` still belongs to an
   *  earlier one (BS-45). */
  isShowingPrevious: boolean
}

/** The request the human bar sends for one snapshot: its words, folder and
 *  resolved filter fields, plus the bar's fixed search options and a deadline
 *  that depends only on whether the snapshot has a filter. */
function fileSearchRequestBody(snapshot: FileSearchSnapshot): FileSearchRequest {
  return {
    query: snapshot.words,
    ...(snapshot.folderPath === '' ? {} : { path: snapshot.folderPath }),
    // MV-11/FR-016: the human bar ALWAYS sends a literal, smart-case
    // query — regex metacharacters typed into the box match
    // literally, and no parse error can ever surface from the bar.
    regex: false,
    case: 'smart',
    include_hidden: false,
    // KB-7b: the bar always asks for document-level AND (every
    // query word present somewhere in the file, collapsed to one
    // hit per file) — "quarterly report" now finds a file that
    // discusses both words in different paragraphs, matching how a
    // person actually reads the query, instead of only a file with
    // that literal phrase on one line.
    match_all_words: true,
    // KB-6c: one bare line is rarely enough to judge a hit — this
    // supersedes the earlier v1 decision (spec R2-MIN-005) to leave
    // context at 0. The engine already fills context_before/after;
    // asking for 1 needs no backend or contract change beyond this.
    context_lines: 1,
    limits: {
      deadline_ms: hasAnyFilter(snapshot.filters) ? FILE_SEARCH_FILTERED_DEADLINE_MS : FILE_SEARCH_DEADLINE_MS,
    },
    ...snapshot.fields,
  }
}

/** The part of a request that is debounced: words and filters together, so a
 *  burst of keystrokes or type toggles becomes one request. */
interface RequestIntent {
  valid: boolean
  words: string
  filters: FileSearchFilters
  filtersKey: string
}

function intentKey(intent: RequestIntent): string {
  return JSON.stringify([intent.valid, intent.words, intent.filtersKey])
}

function isEmptyIntent(intent: RequestIntent): boolean {
  return !intent.valid || (intent.words === '' && !hasAnyFilter(intent.filters))
}

/** The live intent, settled after `debounceMs` of no change — at once when
 *  there is nothing to search or the words are invalid. */
function useDebouncedIntent(liveIntent: RequestIntent, liveIntentKey: string, debounceMs: number): RequestIntent {
  const [intent, setIntent] = useState<RequestIntent>(liveIntent)
  // The live intent object is rebuilt every render; the effect below keys on
  // its serialised identity and reads the object through this ref.
  const liveIntentRef = useRef(liveIntent)
  liveIntentRef.current = liveIntent

  useEffect(() => {
    const next = liveIntentRef.current
    // Nothing to search (no words and no filter) or invalid words: settle at
    // once, so a pending request and its retry are cancelled immediately
    // (D-20) and clearing the box restores the listing without a delay.
    if (isEmptyIntent(next)) {
      setIntent(next)
      return
    }
    const t = setTimeout(() => setIntent(next), debounceMs)
    return () => clearTimeout(t)
  }, [liveIntentKey, debounceMs])

  return intent
}

export function useFileSearch(options: UseFileSearchOptions): UseFileSearchResult {
  const {
    workspaceId,
    folderPath,
    query,
    wordsValid = true,
    filters = NO_FILTERS,
    enabled = true,
    debounceMs = FILE_SEARCH_DEBOUNCE_MS,
    searchFn = postFileSearch,
  } = options

  const trimmed = query.trim()
  const liveFiltersKey = filtersKey(filters)
  const liveIntent: RequestIntent = { valid: wordsValid, words: trimmed, filters, filtersKey: liveFiltersKey }
  const liveIntentKey = intentKey(liveIntent)

  const intent = useDebouncedIntent(liveIntent, liveIntentKey, debounceMs)

  const searchFnRef = useRef(searchFn)
  searchFnRef.current = searchFn

  const [displayed, setDisplayed] = useState<{ response: FileSearchResponse; snapshot: FileSearchSnapshot } | undefined>(
    undefined,
  )
  const [error, setError] = useState<Error | null>(null)
  const [isFetching, setIsFetching] = useState(false)
  const [isRetrying, setIsRetrying] = useState(false)

  // Identifies the current logical request. Bumped every time the effect
  // below re-runs for a new (or cleared) query, so a settling promise from a
  // superseded request can tell it is stale without inspecting what it threw.
  const requestTokenRef = useRef(0)
  const controllerRef = useRef<AbortController | null>(null)
  const retryTimeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  const active = enabled && workspaceId !== null && !isEmptyIntent(intent)
  const requestKey = JSON.stringify([workspaceId, folderPath, intent.words, intent.filtersKey])
  const intentRef = useRef(intent)
  intentRef.current = intent

  useEffect(() => {
    // A superseded request is cancelled server-side too — the walk semaphore
    // is a scarce, shared 2-slot resource (MV-11), not just a local courtesy.
    controllerRef.current?.abort()
    controllerRef.current = null
    const myToken = ++requestTokenRef.current
    const isCurrent = () => requestTokenRef.current === myToken

    if (!active || workspaceId === null) {
      setDisplayed(undefined)
      setError(null)
      setIsFetching(false)
      setIsRetrying(false)
      return
    }

    // One snapshot per logical request: the filter instants are read from
    // the clock HERE, once, and the 429 retry below re-sends this same body
    // (D-4) — a retry across midnight keeps its request's instants.
    const current = intentRef.current
    const snapshot: FileSearchSnapshot = {
      key: requestKey,
      workspaceId,
      folderPath,
      words: current.words,
      filters: current.filters,
      fields: filtersToRequestFields(current.filters, new Date()),
    }
    const body = fileSearchRequestBody(snapshot)

    function run(attempt: number) {
      const controller = new AbortController()
      controllerRef.current = controller
      setIsFetching(true)
      if (attempt > 0) {
        setIsRetrying(true)
      } else {
        // R-3: a NEW logical request (attempt 0) must not carry a PREVIOUS
        // query's error forward. Before this, `error` was only ever cleared
        // in the success branch below, so a query that failed left its
        // error on screen through every subsequent query's own fetch —
        // LibrarySearchBar renders the banner unconditionally and its
        // `!error &&` guards suppress every result block, so a working
        // query B rendered query A's stale failure (and no results) for B's
        // entire in-flight duration. The displayed response is deliberately
        // NOT reset here — the 429 grace path (below) needs whatever is
        // already on screen to stay put while it retries.
        setError(null)
      }

      void searchFnRef
        .current(snapshot.workspaceId, body, controller.signal)
        .then((res) => {
          if (!isCurrent()) return
          setDisplayed({ response: res, snapshot })
          setError(null)
          setIsFetching(false)
          setIsRetrying(false)
        })
        .catch((err: unknown) => {
          if (!isCurrent()) return
          const status = err instanceof ApiError ? err.status : undefined
          if (status === 429 && attempt === 0) {
            // MV-11: keep whatever is already on screen, retry once, no
            // error flash for a typist who happened to collide with another
            // search.
            retryTimeoutRef.current = setTimeout(() => {
              retryTimeoutRef.current = null
              if (isCurrent()) run(1)
            }, FILE_SEARCH_RETRY_DELAY_MS)
            return
          }
          setError(err instanceof Error ? err : new Error(String(err)))
          setIsFetching(false)
          setIsRetrying(false)
        })
    }

    run(0)

    return () => {
      controllerRef.current?.abort()
      // A pending 429 retry (MV-11) is a live timer, not just an in-flight
      // request — left uncleared, a superseded or unmounted hook would still
      // fire it and occupy a walk-semaphore slot nothing will ever abort.
      if (retryTimeoutRef.current !== null) {
        clearTimeout(retryTimeoutRef.current)
        retryTimeoutRef.current = null
      }
    }
    // searchFn is deliberately NOT a dependency — it is read through
    // searchFnRef (see useVaultSearch.ts's identical comment) so that
    // swapping the fetcher (tests) never re-triggers a request on its own.
    // requestKey covers workspace, folder, words and filters; the intent
    // object itself is read through intentRef.
  }, [active, workspaceId, folderPath, requestKey])

  const isDebouncing = intentKey(intent) !== liveIntentKey
  const liveActive = wordsValid && (trimmed !== '' || hasAnyFilter(filters))
  // The current request has not answered yet: nothing displayed belongs to
  // it and it has not failed. This also covers the one render between the
  // debounce settling and the request effect starting the fetch, where
  // neither isDebouncing nor isFetching is set yet.
  const awaitingCurrent = active && error === null && displayed?.snapshot.key !== requestKey
  const shownResponse = active ? displayed?.response : undefined
  const shownSnapshot = active ? displayed?.snapshot : undefined
  // The request the controls describe right now (words and filters as typed,
  // before the debounce settles) — a displayed response from any other
  // request is "previous" while that newer request is pending (BS-45).
  const liveRequestKey = JSON.stringify([workspaceId, folderPath, trimmed, liveFiltersKey])

  return {
    debouncedQuery: intent.words,
    isActive: liveActive,
    isDebouncing,
    isFetching: active && isFetching,
    isBusy: (active && (isFetching || awaitingCurrent)) || (isDebouncing && liveActive),
    isRetrying,
    error: active ? error : null,
    response: shownResponse,
    snapshot: shownSnapshot,
    isShowingPrevious:
      shownSnapshot !== undefined && active && error === null && shownSnapshot.key !== liveRequestKey,
  }
}
