// packages.ts — SPA client for the package export/import calls (epic #1094,
// slice B1, issue #1967).
//
// The four package calls that change something or release bytes — upload,
// apply, cancel and the export download — ride the real transport with BOTH
// transport replay layers switched off (`csrfRetry: false`,
// `plantedCookieToast: false`); the wizard's mutations add `retry: false`
// (spec "No automatic resend — all three replay layers"). The wizard owns the
// recovery from a session refusal (see isSessionRefusal).
//
// Wire types are the GENERATED contracts (Hard Constraint #8): the import
// preview/result/apply re-export the existing generated schemas unchanged.
// PackageExportPlan is the B1 review contract, generated the same way.
import type {
  PackageImportPreview,
  PackageImportApplyRequest,
  PackageImportResult,
  PackageManifest,
  components,
} from './generated/openapi-types'
import {
  PackageImportPreview as PackageImportPreviewSchema,
  PackageImportResult as PackageImportResultSchema,
  PackageExportPlan as PackageExportPlanSchema,
  PackageImportUndoneDetails as PackageImportUndoneDetailsSchema,
  PackageImportUndoResult as PackageImportUndoResultSchema,
  PackageImportState as PackageImportStateSchema,
  PackageImportList as PackageImportListSchema,
  PackageCatalog as PackageCatalogSchema,
} from './generated/schemas'
import type { QueryClient } from '@tanstack/react-query'
import type { ZodType } from 'zod'
import { BASE_URL, request, requestResponse, type RequestOptions } from './http'
import { ApiError, isApiError, PLANTED_COOKIE_CLEARED_CODE } from '../api-error'
import { refreshAgentsAndTeams } from '@/lib/agentAndTeamLists'
import { importErrorText } from '@/components/export-import/importErrors'

export type {
  PackageImportPreview,
  PackageImportApplyRequest,
  PackageImportResult,
  PackageManifest,
}

// The schemas, exported for tests that validate fixtures against the real
// generated contract (CHECK F02: every successful fixture must parse).
export { PackageImportPreviewSchema, PackageImportResultSchema }

// The B1 review contract (spec "PackageExportPlan fields"), generated from
// contracts/components/schemas/PackageExportPlan*.yaml.
export type PackageExportPlanRequest = components['schemas']['PackageExportPlanRequest']
export type PackageExportPlan = components['schemas']['PackageExportPlan']
export type PackageExportPlanElement = PackageExportPlan['elements'][number]
export type PackageExportPlanLeftOutItem = PackageExportPlan['left_out'][number]
export type PackageExportPlanNeedsSecret = PackageExportPlan['needs_secrets'][number]
export type PackageExportPlanDisclosure = PackageExportPlan['disclosures'][number]

// B2: the `details` of the apply 500 import_rolled_back /
// import_rollback_incomplete, and one agent the undo removed with the
// cascade's counts (B2A-19, B2A-21).
export type PackageImportUndoneDetails = components['schemas']['PackageImportUndoneDetails']
export type PackageImportRemovedAgent = components['schemas']['PackageImportRemovedAgent']

/** The download outcome: the bundle bytes and the server's file name. */
export interface PackageDownload { // not-wire-format: the in-browser result of the export download (a Blob and its file name)
  blob: Blob
  fileName: string
}

/** Maximum upload size in bytes (8 GiB), matching the server bundle cap. */
export const MAX_BUNDLE_BYTES = 8 * 1024 ** 3

// ---------------------------------------------------------------------------
// packageErrorText — the exact UI text per code (spec "UI text for codes");
// an unknown code falls back to the server's `error` text.
// ---------------------------------------------------------------------------

const DAMAGED = 'This bundle is damaged: a file does not match its record. Export it again.'
const UNSAFE = 'This bundle contains something unsafe and was refused.'
const NOTHING_IMPORTABLE = 'This bundle contains nothing this version can import.'
const IMPORT_UNDONE = 'The import failed and was undone.'

export const packageBaseErrorText: Record<string, string> = {
  not_a_package: 'This file is not an Omnipus bundle.',
  package_too_new: 'This bundle was made by a newer Omnipus. Update this install to import it.',
  element_schema_too_new: 'Part of this bundle was made by a newer Omnipus. Update this install to import it.',
  package_too_large: 'This bundle is too large for this version (most is 8 GB, 32 GB unpacked).',
  checksum_mismatch: DAMAGED,
  manifest_mismatch: DAMAGED,
  unsafe_path: UNSAFE,
  unsafe_entry_type: UNSAFE,
  no_supported_element: NOTHING_IMPORTABLE,
  element_type_not_supported: NOTHING_IMPORTABLE,
  too_many_agents: 'This bundle holds more than 500 agents. This version imports up to 500 agents per bundle.',
  invalid_element: 'The agent in this bundle is not valid.',
  external_worker_not_supported_yet: 'Third-party workers cannot be exported or imported yet.',
  too_many_staged_imports:
    'Too many imports are waiting. Each one expires 30 minutes after upload; finish or cancel one, then try again.',
  staging_not_found: 'This upload expired or was already used. Choose the file again.',
  staging_cleanup_failed: 'The upload was cancelled. Omnipus will try to remove its temporary files at a later upload.',
  import_in_progress: 'Another import is running. Try again in a moment.',
  workspace_not_found: 'That workspace no longer exists. Choose another.',
  default_workspace_missing: 'Choose a workspace to import into.',
  name_suffix_exhausted: 'Every "(imported N)" name is taken. Rename one of the existing agents, then try again.',
  import_rolled_back: `${IMPORT_UNDONE} Nothing was added.`,
  import_rollback_incomplete: 'The import failed and could not be fully undone. Restart Omnipus to finish the clean-up.',
  core_agent_not_exportable: 'Built-in agents are on every install and cannot be exported.',
  agent_prompt_missing: 'This agent has no prompt, so it cannot be exported.',
  agent_not_found: 'This agent no longer exists.',
  export_selection_invalid: 'Choose between 1 and 500 agents.',
  plan_not_found: 'The review expired. Check your choice and review again.',
  audit_failed: 'The export was stopped because the audit log could not be written. Nothing was downloaded.',
}

// One table per code (lead, 3 Dec): the landing 1 import texts live in
// importErrors.ts (FE2) and are spread in here; the base table and those
// texts share no code. importErrors.ts never imports this file.
export const packageErrorText: Record<string, string> = { ...packageBaseErrorText, ...importErrorText }

/** Texts the wizard shows for answers that carry no package code (spec "UI text for codes"). */
export const PACKAGE_TEXT = {
  uncertain:
    'Omnipus could not confirm what happened to this upload. It may have been imported, for example from another tab. Check the workspace Team before importing again.',
  unknownUpload:
    'Omnipus did not confirm the upload. Choose the file again. If the upload did arrive, it can no longer be used after 30 minutes, and Omnipus will try to remove its temporary files at a later upload.',
  applyTooLarge: 'Omnipus refused the request as too large. Nothing was imported. Select Import again.',
  sessionApply: 'Your session needed refreshing. Nothing was imported. Select Import again.',
  sessionExport: 'Your session needed refreshing. Nothing was downloaded. Select Download again.',
  sessionUpload: 'Your session needed refreshing. Choose the file again.',
  sessionCancel: 'Your session needed refreshing. Select Cancel again.',
  readFailed: 'Omnipus could not be reached. Check the connection and try again.',
  // CA ruling 128: the Outcome-unknown text after an Import answer with an
  // unknown code; it follows the first sentence (packageServerErrorText).
  importMayHaveFinished: 'The import may have finished: check the workspace Team before importing again.',
  // B2 (several agents per bundle): shown only when more than one agent is imported.
  addedOneAfterAnother:
    'Items are added one after another. While the import runs you may briefly see some of them. If something fails, everything added is removed again automatically.',
  lossWarning:
    "If this import fails partway, Omnipus removes every agent it already added, together with chats, task assignments and delegation lines made with them in the meantime. Files you put in an agent's folder are kept.",
  importWasUndone: IMPORT_UNDONE,
  undoRemovedWork: 'Some agents had already been used or changed, and were removed together with their work:',
} as const

/**
 * Text for a package error code. `element_not_creatable` differs by wizard
 * side (import vs export — ctx.side); `element_not_creatable` and
 * `agent_file_unreadable` append the field / file sentence (ctx.field,
 * ctx.file, ctx.check). An unknown code passes the server's own `error` text
 * through.
 */
export interface PackageErrorTextContext { // not-wire-format: in-browser text-map options, never sent
  side?: 'import' | 'export'
  field?: string
  check?: string
  file?: string
  /** no_supported_element: why nothing of the file would be imported (details.reason). memory_not_exportable: what went wrong with the memory. invalid_element: what is wrong with the item. */
  reason?: string
  /** invalid_element: the kind of item (details.element_type). */
  elementType?: string
  /** package_too_large: the kind of item whose limit one file is over (details.type). */
  limitType?: string
  /** memory_not_exportable: whose memory it is, in words ("Writer's memory"); absent when the list does not name the owner. */
  memory?: string
  /** memory_not_exportable: whose memory folder it is, in words ("Writer’s memory folder"); absent like memory. */
  memoryFolder?: string
  /** export_too_large: the measured bundle size (details.size_bytes). */
  sizeBytes?: number
}

// "2.0 KB", "65.0 MB": the same rounding the wizard uses for sizes.
function sizeText(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

const AGENT_FILES_PREFIX = 'omnipus/agents/'

// The text for an import refused because of one file the server names
// (details.file); undefined when no file is named or it is an agent's own file,
// which the fixed text covers. A memory file is named as FR-21 of
// export-memory-and-full-backup-spec.md asks.
function refusedFileText(
  code: string,
  d: Pick<PackageErrorTextContext, 'side' | 'elementType' | 'limitType' | 'reason' | 'file'> | undefined,
): string | undefined {
  if (!d?.file || d.side === 'export') return undefined
  const name = d.file.slice(d.file.lastIndexOf('/') + 1)
  if (code === 'package_too_large' && d.limitType === 'agent_memory') {
    return `The memory file ${name} is larger than 1 MB, the limit for one note, so nothing was imported. Shorten or delete that file on the install this bundle came from, then export again.`
  }
  if (code !== 'invalid_element' || d.file.startsWith(AGENT_FILES_PREFIX)) return undefined
  if (d.elementType === 'agent_memory' && d.reason === 'note') {
    // The same words as the server's own text for this refusal.
    return `The header of the saved note ${name} can't be read safely, so nothing was imported. Correct the lines at the top of that note on the install this bundle came from, then export again.`
  }
  // The whole path: a name such as SKILL.md can be in the bundle many times.
  return `The file ${d.file} in this bundle is missing or not valid, so nothing was imported. Export again on the install this bundle came from.`
}

export function packageErrorTextFor(code: string, serverText: string, ctx?: PackageErrorTextContext): string {
  const fileText = refusedFileText(code, ctx)
  if (fileText) return fileText
  if (code === 'element_not_creatable') {
    const base =
      ctx?.side === 'export'
        ? 'This agent breaks a rule for agents and cannot be exported'
        : 'The agent in this bundle breaks a rule for new agents'
    return ctx?.field ? `${base}: ${ctx.field}` : base
  }
  if (code === 'agent_file_unreadable') {
    const file = ctx?.file ? ` (${ctx.file})` : ''
    const tooLarge = ctx?.check === 'too_large' ? ' It is over 1 MB.' : ''
    return `A file of this agent could not be read safely${file}.${tooLarge}`
  }
  if (code === 'export_too_large') {
    const size = ctx?.sizeBytes !== undefined ? `${sizeText(ctx.sizeBytes)}, ` : ''
    return `This bundle would be ${size}more than the 8 GB an import accepts. Choose fewer agents, or remove large files from their instructions.`
  }
  if (code === 'memory_not_exportable') {
    const memory = ctx?.memory ?? 'A memory'
    if (ctx?.reason === 'changed_while_reading') return `${memory} changed while it was being read. Try again.`
    // The same words as the server's own text for this refusal.
    if (ctx?.reason === 'folder_unreadable' && ctx.memoryFolder) {
      return `${ctx.memoryFolder} could not be read. Check the permissions of the folder, or leave this memory out, and try again.`
    }
    return `${memory} could not be read. Check the permissions of its folder, or leave that memory out and try again.`
  }
  // The server says why nothing of this file would be imported; the fixed text would hide it.
  if (code === 'no_supported_element' && ctx?.reason) return ctx.reason.charAt(0).toUpperCase() + ctx.reason.slice(1)
  return Object.prototype.hasOwnProperty.call(packageErrorText, code) ? packageErrorText[code] : serverText
}

interface ErrorBodyParts { // not-wire-format: fields read out of the ErrorResponse body, never sent
  field?: string
  owner?: string
  file?: string
  check?: string
  reason?: string
  elementType?: string
  limitType?: string
  error?: string
  agentId?: string
  sizeBytes?: number
}

// The error body's optional `field` and `details` (ErrorResponse: field,
// details.file, details.check, details.element_type, details.type,
// details.agent_id, details.size_bytes), read from the raw body ApiError keeps.
function errorBodyParts(err: ApiError): ErrorBodyParts {
  const out: ErrorBodyParts = {}
  if (err.field) out.field = err.field
  if (!err.body) return out
  try {
    const parsed = JSON.parse(err.body) as {
      field?: unknown
      error?: unknown
      details?: { file?: unknown; check?: unknown; reason?: unknown; element_type?: unknown; type?: unknown; owner?: unknown; agent_id?: unknown; size_bytes?: unknown }
    }
    if (typeof parsed.field === 'string' && !out.field) out.field = parsed.field
    if (typeof parsed.error === 'string') out.error = parsed.error
    if (typeof parsed.details?.file === 'string') out.file = parsed.details.file
    if (typeof parsed.details?.check === 'string') out.check = parsed.details.check
    if (typeof parsed.details?.element_type === 'string') out.elementType = parsed.details.element_type
    if (typeof parsed.details?.type === 'string') out.limitType = parsed.details.type
    if (typeof parsed.details?.owner === 'string' && parsed.details.owner !== '') out.owner = parsed.details.owner
    if (typeof parsed.details?.reason === 'string' && parsed.details.reason !== '') out.reason = parsed.details.reason
    if (typeof parsed.details?.agent_id === 'string' && parsed.details.agent_id !== '') {
      out.agentId = parsed.details.agent_id
    }
    const size = parsed.details?.size_bytes
    if (typeof size === 'number' && Number.isFinite(size)) out.sizeBytes = size
    else if (typeof size === 'string' && /^\d+$/.test(size)) out.sizeBytes = Number(size)
  } catch {
    // Not JSON — no field or details to read.
  }
  return out
}

/**
 * Whose memory an owner ref means, as the list names it: "Writer's memory",
 * "The shared memory of Research", or the row's own name for a built-in
 * agent ("Memory of Mia"), whose owner the list does not hold.
 */
function memoryInWords(catalog: PackageCatalog | undefined, ownerRef: string | undefined): string | undefined {
  if (!catalog || !ownerRef) return undefined
  const owner = catalog.items.find((i) => i.ref === ownerRef)
  if (owner) return owner.kind === 'workspace' ? `The shared memory of ${owner.name}` : `${owner.name}'s memory`
  return catalog.items.find((i) => i.owner === ownerRef && i.kind === 'agent_memory')?.name
}

/** The memory folder of the owner with ownerRef, in words; undefined when the list does not hold the owner. */
function memoryFolderInWords(catalog: PackageCatalog | undefined, ownerRef: string | undefined): string | undefined {
  const owner = catalog && ownerRef ? catalog.items.find((i) => i.ref === ownerRef) : undefined
  if (!owner) return undefined
  return owner.kind === 'workspace' ? `The shared memory folder of ${owner.name}` : `${owner.name}’s memory folder`
}

/**
 * The UI text for a failed package or list call (spec "UI text for codes").
 * `step: 'read'` marks a read (the review read): an answer with no code there
 * proves nothing about who answered (often a proxy), so it shows the
 * read-failed text, never the raw body (CA rulings 132 and 192; B1 line 633).
 * Other steps keep their own handling of an uncoded answer.
 */
export function packageErrorMessage(err: unknown, side: 'import' | 'export', step?: 'read', catalog?: PackageCatalog): string {
  if (!isApiError(err)) return PACKAGE_TEXT.readFailed
  if (err.status === 0) return PACKAGE_TEXT.readFailed
  if (step === 'read' && !err.code) return PACKAGE_TEXT.readFailed
  const parts = errorBodyParts(err)
  const message = packageErrorTextFor(err.code ?? '', parts.error ?? err.userMessage, {
    side,
    memory: memoryInWords(catalog, parts.owner),
    memoryFolder: memoryFolderInWords(catalog, parts.owner),
    field: parts.field,
    file: parts.file,
    check: parts.check,
    reason: parts.reason,
    elementType: parts.elementType,
    limitType: parts.limitType,
    sizeBytes: parts.sizeBytes,
  })
  return side === 'import' && err.code === 'import_rollback_incomplete' && parts.reason
    ? `${message} ${parts.reason}`
    : message
}

/**
 * True when err refuses the import because of one file it names
 * (refusedFileText). Asking again gives the same answer, so a screen shows
 * packageErrorMessage without Retry.
 */
export function isNamedFileRefusal(err: unknown): boolean {
  return isApiError(err) && refusedFileText(err.code ?? '', errorBodyParts(err)) !== undefined
}

/**
 * The first sentence for an answer with an unknown code and no text of its own
 * (CA ruling 128): the status number is always shown, never an empty message.
 * The one place this wording lives; the voice check changes it here.
 */
export function unexplainedAnswerText(status: number): string {
  return `Omnipus answered with an error it did not explain (status ${status}).`
}

// Codes packageErrorTextFor answers with its own text (the table plus the
// three codes whose text it builds).
const BUILT_TEXT_CODES: readonly string[] = ['element_not_creatable', 'agent_file_unreadable', 'export_too_large', 'memory_not_exportable']

/**
 * True when the answer's body carried a code this client does not know
 * (CA rulings 128 and 132): the code, not the status, decides. An answer with
 * no code (a proxy 502/503/504, the uncoded 503) is false and stays in the
 * Unknown class.
 */
export function hasUnknownPackageCode(err: unknown): boolean {
  if (!isApiError(err) || err.status === 0 || !err.code) return false
  if (BUILT_TEXT_CODES.includes(err.code)) return false
  return !Object.prototype.hasOwnProperty.call(packageErrorText, err.code)
}

/**
 * The text for an error answer the server actually sent, by the client map
 * (FR-029: a code in the UI text table gets its text, an unknown code gets the
 * server's `error` text). An answer with an unknown code and no `error` text
 * gets unexplainedAnswerText (CA ruling 128): it proves nothing, so the
 * sentence claims no outcome. Undefined when the answer carried no `error`
 * text and no unknown code (network failure, abort, an uncoded or unreadable
 * body; CA ruling 132), so a screen never shows a guessed reason.
 */
export function packageServerErrorText(err: unknown, side: 'import' | 'export'): string | undefined {
  if (!isApiError(err) || err.status === 0) return undefined
  const serverText = errorBodyParts(err).error
  if (serverText) return packageErrorMessage(err, side)
  if (!hasUnknownPackageCode(err)) return undefined
  return unexplainedAnswerText(err.status)
}

/**
 * The `details` of an undone apply (500 import_rolled_back), parsed with the
 * generated schema. Undefined when the body carries no details of that shape
 * (for example an answer without staging_id): the code alone still proves
 * the import was undone, only the removed agents cannot be named.
 */
export function packageUndoneDetails(err: unknown): PackageImportUndoneDetails | undefined {
  if (!isApiError(err) || !err.body) return undefined
  let parsed: unknown
  try {
    parsed = JSON.parse(err.body)
  } catch {
    return undefined
  }
  const details = (parsed as { details?: unknown } | null)?.details
  const result = PackageImportUndoneDetailsSchema.safeParse(details)
  return result.success ? (result.data as PackageImportUndoneDetails) : undefined
}

/**
 * The agent an export refusal names (details.agent_id, B2A-03), or undefined
 * when the refusal is not about one agent.
 */
export function packageErrorAgentId(err: unknown): string | undefined {
  if (!isApiError(err)) return undefined
  return errorBodyParts(err).agentId
}

/**
 * True for the three known pre-write session refusals (spec "Wizard-owned
 * recovery"): the client's own csrf_missing gate, a server CSRF 403 (its
 * fixed "csrf …" body) and a 403 planted_cookie_cleared.
 */
export function isSessionRefusal(err: unknown): boolean {
  if (!isApiError(err) || err.status !== 403) return false
  if (err.code === 'csrf_missing' || err.code === PLANTED_COOKIE_CLEARED_CODE) return true
  return err.code === undefined && typeof err.body === 'string' && /csrf/i.test(err.body)
}

/**
 * The wizard's one safe recovery read after a session refusal: GET
 * /api/v1/state lets the gateway re-mint the CSRF cookie. Best effort — its
 * outcome changes nothing on screen; the person acts again deliberately.
 */
export async function refreshSession(): Promise<void> {
  try {
    await request<unknown>('/state')
  } catch {
    // The read is only a re-mint trigger; the next deliberate action reports
    // its own outcome.
  }
}

/**
 * The apply answer classes (spec "Apply outcome classes"): every apply answer
 * that is not a parsed 200 sorts into exactly one.
 */
export type ApplyOutcomeClass = 'known_refusal' | 'cleanup_pending' | 'unknown'

const APPLY_KNOWN_CODES: Record<number, readonly string[]> = {
  404: ['staging_not_found', 'workspace_not_found'],
  409: [
    'import_in_progress',
    'name_suffix_exhausted',
    'default_workspace_missing',
    'staging_busy',
    'plan_digest_mismatch',
    'target_changed',
  ],
  500: ['import_rolled_back'],
  507: ['insufficient_disk'],
}

export function classifyApplyOutcome(err: unknown): ApplyOutcomeClass {
  if (!isApiError(err)) return 'unknown' // schema mismatch, unreadable body, abort
  if (err.status === 500 && err.code === 'import_rollback_incomplete') return 'cleanup_pending'
  if (isSessionRefusal(err)) return 'known_refusal'
  if (err.status === 400 || err.status === 413) return 'known_refusal'
  if (err.status === 422 && err.code !== undefined) return 'known_refusal'
  const codes = APPLY_KNOWN_CODES[err.status]
  if (codes && err.code !== undefined && codes.includes(err.code)) return 'known_refusal'
  return 'unknown'
}

/** The same sort for an upload answer that never confirmed (spec "Unknown" row). */
export function classifyUploadOutcome(err: unknown): 'known_refusal' | 'unknown' {
  if (!isApiError(err)) return 'unknown'
  if (isSessionRefusal(err)) return 'known_refusal'
  if (err.status === 400 || err.status === 413) return 'known_refusal'
  if (err.status >= 400 && err.status < 500 && err.status !== 401 && err.code !== undefined) return 'known_refusal'
  return 'unknown'
}

// ---------------------------------------------------------------------------
// The calls.
// ---------------------------------------------------------------------------

// Both transport replay layers off: no CSRF re-send, no planted-cookie toast
// with a stored Retry (spec "No automatic resend").
const NO_REPLAY: RequestOptions = { csrfRetry: false, plantedCookieToast: false }

export async function createPackageExportPlan(body: PackageExportPlanRequest): Promise<PackageExportPlan> {
  return request<PackageExportPlan>(
    '/packages/export/plan',
    { method: 'POST', body: JSON.stringify(body) },
    PackageExportPlanSchema as ZodType<PackageExportPlan>,
  )
}

export async function getPackageExportPlan(planId: string): Promise<PackageExportPlan> {
  return request<PackageExportPlan>(
    `/packages/export/plan/${encodeURIComponent(planId)}`,
    undefined,
    PackageExportPlanSchema as ZodType<PackageExportPlan>,
  )
}

// Only a 204 proves the cancel ran (spec "What a cancel answer proves"). Any
// other successful answer (a proxy's 200 page, a 202, a 205) proves nothing:
// it is rejected with its raw status so the wizard shows Uncertain. Error
// answers keep the transport's ApiError (session, coded 500, network).
export async function cancelPackageImport(stagingId: string): Promise<void> {
  const res = await requestResponse(
    `/packages/import/${encodeURIComponent(stagingId)}`,
    { method: 'DELETE' },
    NO_REPLAY,
  )
  if (res.status !== 204) {
    throw new ApiError(res.status, PACKAGE_TEXT.uncertain, { code: 'cancel_unconfirmed' })
  }
}

export async function exportPackage(agentIds: string[]): Promise<PackageDownload> {
  const res = await requestResponse(
    '/packages/export',
    { method: 'POST', body: JSON.stringify({ agent_ids: agentIds }) },
    NO_REPLAY,
  )
  const blob = await res.blob()
  return { blob, fileName: fileNameFromDisposition(res.headers.get('Content-Disposition')) }
}

export async function uploadPackageImport(file: File): Promise<PackageImportPreview> {
  return request<PackageImportPreview>(
    '/packages/import',
    { method: 'POST', body: file, headers: { 'Content-Type': 'application/octet-stream' } },
    PackageImportPreviewSchema as ZodType<PackageImportPreview>,
    undefined,
    NO_REPLAY,
  )
}

// Replace and Merge send the preview's plan_digest in the body (D8-4). No
// password token: CA ruling 55 removed the password step from the page.
export async function applyPackageImport(stagingId: string, body: PackageImportApplyRequest): Promise<PackageImportResult> {
  return request<PackageImportResult>(
    `/packages/import/${encodeURIComponent(stagingId)}/apply`,
    {
      method: 'POST',
      body: JSON.stringify(body),
    },
    PackageImportResultSchema as ZodType<PackageImportResult>,
    undefined,
    NO_REPLAY,
  )
}

/**
 * The download name from a Content-Disposition header: the RFC 5987
 * `filename*` form when present, else the quoted `filename`, else the
 * server's default name for an unnamed agent.
 */
export function fileNameFromDisposition(header: string | null): string {
  if (header) {
    const extended = /filename\*\s*=\s*UTF-8''([^;]+)/i.exec(header)
    if (extended) {
      try {
        return decodeURIComponent(extended[1].trim())
      } catch {
        // Malformed escape — fall back to the plain form.
      }
    }
    const plain = /filename\s*=\s*"([^"]*)"/i.exec(header) ?? /filename\s*=\s*([^;]+)/i.exec(header)
    if (plain && plain[1].trim() !== '') return plain[1].trim()
  }
  return 'agent.omnpkg'
}

// ---------------------------------------------------------------------------
// Landing 1 (epic #1094, base r7 2.3): replan, apply consent, undo, readback
// and the sorting of their answers.
// ---------------------------------------------------------------------------

export type PackageImportPlanRequest = components['schemas']['PackageImportPlanRequest']
export type PackageImportDecision = components['schemas']['PackageImportDecision']
export type PackageImportState = components['schemas']['PackageImportState']
export type PackageImportUndoResult = components['schemas']['PackageImportUndoResult']
export type PackageImportList = components['schemas']['PackageImportList']
export type PackageImportSummary = components['schemas']['PackageImportSummary']
export type PackageCatalog = components['schemas']['PackageCatalog']

/** GET /packages/catalog (base 2.1, I32): what can be exported here, by kind, with the Include options. */
export async function getPackageCatalog(): Promise<PackageCatalog> {
  return request<PackageCatalog>('/packages/catalog', undefined, PackageCatalogSchema as ZodType<PackageCatalog>)
}

/** The query key of the "Earlier imports" list (GET /packages/imports). */
export const PACKAGE_IMPORTS_QUERY_KEY = ['package-imports'] as const

/**
 * An import was applied or undone: the Export screen's catalog and the agents
 * list it reads for a preselect (ExportChosenScreen preselectNotice) are out of
 * date, so a preselect of the new or removed agent is decided on fresh lists,
 * not the 30 s cache (CA ruling, #1094 line 290). The "Earlier imports" list
 * is out of date too, so its newest card and each card's Undo match the
 * server (OBS-4, CA ruling 230). An open agent edit panel reads its agent
 * from ['agent', id] and the installed skills from ['skills']; both change
 * when an import adds or removes a skill grant, so both are refreshed too
 * (#1094 V1, CA ruling 232 addendum). The panel still keeps unsaved edits and
 * takes only a newer server answer. Fire-and-forget.
 */
export function invalidateAfterPackageImportChange(client: QueryClient): void {
  void client.invalidateQueries({ queryKey: ['packages', 'catalog'] })
  // Out of date, but not read here: the Result step reads the agents together
  // with the teams, and an undo does the same below.
  void client.invalidateQueries({ queryKey: ['agents'], refetchType: 'none' })
  void client.invalidateQueries({ queryKey: ['agent'] })
  void client.invalidateQueries({ queryKey: ['skills'] })
  void client.invalidateQueries({ queryKey: PACKAGE_IMPORTS_QUERY_KEY })
}

/**
 * The refresh after an undo: the same lists, the agents, and every workspace
 * record, because an undo takes agents off teams and can remove whole
 * workspaces.
 */
export function invalidateAfterPackageImportUndo(client: QueryClient): void {
  invalidateAfterPackageImportChange(client)
  refreshAgentsAndTeams(client, { changedHere: true })
}

/**
 * The plain download link of a reviewed plan, GET /packages/export/plan/{plan_id}/file
 * (BASE-24, K27, B7U-09): the page opens it as a link and never fetches the file itself.
 */
export function exportPlanFileUrl(planId: string): string {
  return `${BASE_URL}/api/v1/packages/export/plan/${encodeURIComponent(planId)}/file`
}

/**
 * Where the page goes after a failed apply (base Part 3 rows, GBR2-09):
 * - plan_changed: plan_digest_mismatch; back to Mode with a fresh replan and
 *   the notice
 * - replan: plan_digest_required, target_ambiguous, target_not_allowed; back
 *   to Mode with a fresh replan and the code's text
 * - undone: target_changed or import_rolled_back; the Result step with what
 *   was undone
 * - cleanup_pending: import_rollback_incomplete
 * - refused: any other known refusal before a write (B1 rules)
 * - unknown: classifyApplyOutcome found no known answer; never resent
 */
export type ApplyAnswerKind = 'replan' | 'plan_changed' | 'undone' | 'cleanup_pending' | 'refused' | 'unknown'

/** The undo answers (B8R-22). `unknown` is read back with GET, never resent. */
export type UndoAnswerKind = 'refused' | 'cleanup_pending' | 'unknown'

const REPLAN_CODES: readonly string[] = ['plan_digest_required', 'target_ambiguous', 'target_not_allowed']
const UNDONE_CODES: readonly string[] = ['target_changed', 'import_rolled_back']

export function applyAnswerKind(err: unknown): ApplyAnswerKind {
  const cls = classifyApplyOutcome(err)
  if (cls === 'unknown') return 'unknown'
  if (cls === 'cleanup_pending') return 'cleanup_pending'
  const code = isApiError(err) ? err.code : undefined
  if (code === 'plan_digest_mismatch') return 'plan_changed'
  if (code !== undefined && REPLAN_CODES.includes(code)) return 'replan'
  if (code !== undefined && UNDONE_CODES.includes(code)) return 'undone'
  return 'refused'
}

const UNDO_REFUSED: Record<number, readonly string[]> = {
  404: ['import_not_found'],
  409: ['import_in_progress', 'import_already_undone'],
}

export function undoAnswerKind(err: unknown): UndoAnswerKind {
  if (!isApiError(err)) return 'unknown'
  if (err.status === 500 && err.code === 'import_rollback_incomplete') return 'cleanup_pending'
  if (isSessionRefusal(err)) return 'refused'
  const codes = UNDO_REFUSED[err.status]
  if (codes && err.code !== undefined && codes.includes(err.code)) return 'refused'
  return 'unknown'
}

/** Re-plans a staged upload for a mode and decisions; writes nothing (I15). */
export async function replanPackageImport(stagingId: string, body: PackageImportPlanRequest): Promise<PackageImportPreview> {
  return request<PackageImportPreview>(
    `/packages/import/${encodeURIComponent(stagingId)}/preview`,
    { method: 'POST', body: JSON.stringify(body) },
    PackageImportPreviewSchema as ZodType<PackageImportPreview>,
    undefined,
    NO_REPLAY,
  )
}

/**
 * "Undo this import" (Q128): no body and no password token (CA ruling 55).
 * Never resent; a lost answer is read back with getPackageImport.
 */
export async function undoPackageImport(stagingId: string): Promise<PackageImportUndoResult> {
  return request<PackageImportUndoResult>(
    `/packages/import/${encodeURIComponent(stagingId)}/undo`,
    { method: 'POST' },
    PackageImportUndoResultSchema as ZodType<PackageImportUndoResult>,
    undefined,
    NO_REPLAY,
  )
}

/**
 * The imports still inside the 7 days Undo is offered, newest first
 * (GET /packages/imports, contract 093d3dd87, CA ruling on wireframe Q2).
 * Writes nothing. The Earlier imports box takes it as its listImports prop.
 */
export async function listPackageImports(): Promise<PackageImportList> {
  return request<PackageImportList>('/packages/imports', undefined, PackageImportListSchema as ZodType<PackageImportList>)
}

/** The readback of one import (I33): its state and, while committed, undo_until. Writes nothing. */
export async function getPackageImport(stagingId: string): Promise<PackageImportState> {
  return request<PackageImportState>(
    `/packages/import/${encodeURIComponent(stagingId)}`,
    undefined,
    PackageImportStateSchema as ZodType<PackageImportState>,
  )
}
