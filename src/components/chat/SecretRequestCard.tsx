// SecretRequestCard — the secure secret card (omnipus-system-agent US-6/US-7,
// FR-061, FR-062, FR-071, FR-074, FR-075, FR-083, FR-109; spec §6.3 row
// "Secret card", §6.7, §6.8; BDD-6.1, 6.5, 6.7, 12.9; F:D10).
//
// An agent asks for one to eight secret values. The card shows who asks,
// why, and exactly where each value will be used (the server's recipient
// display; for an agent-private variable, the owning workspace and agent and
// promise wording A). A website login (browser-agent-parity FR-024) asks for a
// user name, which is shown while typing, and a password. A sign-in step
// (FR-052) asks for a code that goes straight into the open page, or has no
// field and one button for an approval on another device; nothing of it is
// stored. The values live
// ONLY in this card's own inputs: they go straight into the authenticated
// submit, are never put in a store, a draft or a log, are cleared on every
// terminal state and when the card leaves the screen, and are never re-sent
// automatically. No password re-entry (FR-083).
//
// States: pending (editable), submitting, rejected (server refused the
// values — still editable), submission unknown (the answer was lost — the
// card reads the request's true state, never re-sending), and the terminal
// states submitted ("Saved" with the reference names), cancelled, stopped,
// interrupted ("Request unavailable"), refused and expired. A committed 503 adds a
// persistent warning that the agent's next step is not confirmed.
//
// Keyboard (FR-109, BDD-12.9): focus starts on the first field; Enter in a
// field moves to the next one and submits only from the last; keystrokes
// inside the card never reach the chat composer; errors are tied to their
// field and announced; a terminal state is announced and focus returns to
// the composer.
import { useCallback, useContext, useEffect, useId, useRef, useState } from 'react'
import { QueryClientContext, useQuery } from '@tanstack/react-query'
import { Key, LockKey } from '@phosphor-icons/react'
import type { Agent, Workspace } from '@/lib/api'
import { fetchPrograms, getSecretRequest, programsQueryKeys, submitSecretRequest, workspacesQueryKeys } from '@/lib/api'
import {
  PROGRAM_CARD_BROWSER_ONLY,
  PROGRAM_SECRET_PROMISE,
  anyChecking,
  connectionBadgeText,
  normalizeProgramToken,
  programTokenError,
} from '@/lib/programs'
import type { SessionStateSecretRequest } from '@/lib/api/generated/asyncapi-types'
import { classifyMutationFailure, mutationFailureMessage } from '@/lib/mutationOutcome'
import { isApiError } from '@/lib/api-error'
import {
  cardsForSession,
  isTerminalSecretState,
  useSecretRequestStore,
  type SecretRequestEntry,
} from '@/store/secretRequests'
import { useSessionStore } from '@/store/session'
import { Button } from '@/components/ui/button'
import { ErrorState } from '@/components/ui/error-state'
import { Field } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { ChatColumn } from './ChatColumn'

const RECIPIENT_KIND_LABEL: Record<SessionStateSecretRequest['recipient']['kind'], string> = {
  provider_key: 'AI provider key',
  mcp_env: 'Connector (MCP server) setting',
  channel_credential: 'Chat channel credential',
  mailbox_password: 'Mailbox password',
  agent_private: 'Private variable',
  program: 'Connected program token',
  website_login: 'Website login',
  website_step: 'Sign-in step',
  unbound: 'Stored in Settings',
}

/** Promise wording A (FA:OQ-1, §6.7) for the agent-private kind. */
export const PRIVATE_SECRET_PROMISE =
  'Never typed into the chat, never in tool arguments, hidden in output where possible; a command you let the agent run can still reveal it.'

/** The promise for the integration kinds (provider, connector, channel, mailbox). */
export const INTEGRATION_SECRET_PROMISE =
  'The value never appears in the chat and can only be used for the destination shown here.'

/** The promise for a website login (browser-agent-parity FR-024, FR-041). */
export const WEBSITE_LOGIN_PROMISE =
  'Omnipus types it only into the site shown here, never into the chat, and hides it in output where possible. An agent working on that page could still see it, for example with a script.'

/** The promises for the second step of a website sign-in (browser-agent-parity FR-052). */
const CODE_PROMISE = 'Omnipus puts it straight into the open page and does not save it.'
const APPROVAL_PROMISE = 'This closes by itself when the website goes on.'

const MAX_PLAIN_CHARACTERS = 200
const MIN_CODE_CHARACTERS = 4
const MIN_BYTES = 4
const MAX_BYTES = 16_384
const MAX_BODY_BYTES = 65_536

function byteLength(value: string): number {
  return new TextEncoder().encode(value).length
}

/** FR-071: 4–16,384 bytes of UTF-8 without NUL. Returns the error, or null. */
export function secretValueError(value: string): string | null {
  if (value.length === 0) return 'Enter a value.'
  if (value.includes('\u0000')) return 'The value contains a character that cannot be stored.'
  const bytes = byteLength(value)
  if (bytes < MIN_BYTES) return 'Too short — at least 4 characters.'
  if (bytes > MAX_BYTES) return 'Too long — at most 16,384 bytes.'
  return null
}

/** A `plain` field (a user name): 1 to 200 characters without NUL. Returns the error, or null. */
export function plainValueError(value: string): string | null {
  if (value.length === 0) return 'Enter a value.'
  if (value.includes('\u0000')) return 'The value contains a character that cannot be stored.'
  // Code points, as the server counts them: an emoji is one character, not two.
  if ([...value].length > MAX_PLAIN_CHARACTERS) return 'Too long — at most 200 characters.'
  return null
}

/** The code of a sign-in step: a plain field that takes 4 to 200 characters. */
function codeError(value: string): string | null {
  if (value.length > 0 && [...value].length < MIN_CODE_CHARACTERS) return 'Too short — at least 4 characters.'
  return plainValueError(value)
}

/** The second step of a website sign-in (FR-052): a code, or without a field an approval on another device. */
function isSignInStep(request: SessionStateSecretRequest): boolean {
  return request.recipient.kind === 'website_step'
}

function focusComposer(): void {
  const composer = document.querySelector<HTMLElement>('[data-testid="chat-input"]')
  composer?.focus()
}

/** The person has begun a message: a card that appears now must not take the next keystrokes. */
function messageBegun(): boolean {
  const composer = document.querySelector<HTMLTextAreaElement>('[data-testid="chat-input"]')
  return Boolean(composer?.value)
}

/** The person is in a secure card other than `own`: nothing that happens in `own` may take the next keystrokes. */
function focusIsInAnotherCard(own: Element | null | undefined): boolean {
  const card = document.activeElement?.closest('[data-testid="secret-request-card"]')
  return card != null && card !== own
}

/** Thread-tail mount: the cards rooted in the chat that is open. */
export function SecretRequestThreadTail() {
  const activeSessionId = useSessionStore((s) => s.activeSessionId)
  const byId = useSecretRequestStore((s) => s.byId)
  const cards = cardsForSession(byId, activeSessionId)
  if (cards.length === 0) return null
  return (
    // #2059 F07: the composer's own column (ChatColumn).
    <ChatColumn data-testid="secret-request-thread-tail">
      <div className="max-h-[60vh] overflow-y-auto">
        {cards.map((entry) => (
          <SecretRequestCard key={entry.request.request_id} entry={entry} />
        ))}
      </div>
    </ChatColumn>
  )
}

export function SecretRequestCard({ entry }: { entry: SecretRequestEntry }) {
  const { request } = entry
  const terminal = isTerminalSecretState(request.state)
  const detailsId = useId()
  const purposeId = useId()
  const [announced, setAnnounced] = useState(false)
  const announce = useCallback(() => setAnnounced(true), [])
  // Was the person inside the card? Then a terminal state hands focus back to
  // the composer (FR-109). Tracked here because the form that held focus is
  // gone by the time the terminal record renders.
  // Sending disables the field without a blur event, so the person may be in
  // another card by now; then the focus stays there.
  const focusInside = useRef(false)
  const card = useRef<HTMLElement>(null)
  useEffect(() => {
    if (terminal && focusInside.current) {
      focusInside.current = false
      if (!focusIsInAnotherCard(card.current)) focusComposer()
    }
  }, [terminal])
  return (
    <section
      ref={card}
      onFocus={() => { focusInside.current = true }}
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) focusInside.current = false
      }}
      data-testid="secret-request-card"
      data-state={entry.localPhase ?? request.state}
      aria-label={isSignInStep(request) ? askerLine(request) : `Secret requested by ${request.acting_agent_name}`}
      // Keystrokes typed here never reach the composer or any global shortcut.
      onKeyDown={(event) => event.stopPropagation()}
      className="my-[var(--space-2)] rounded-[var(--radius-medium)] border border-[var(--color-border)] bg-[var(--color-surface-1)] p-[var(--space-3)] text-[length:var(--type-body-compact-size)]"
    >
      <CardHeader request={request} detailsId={detailsId} purposeId={purposeId} />
      <div className="mt-[var(--space-2-5)] flex flex-col gap-[var(--space-2-5)]">
        {!terminal && <PendingForm entry={entry} describedBy={readOutWith(request, purposeId, detailsId)} onFocusLeft={announce} />}
        <div className={terminal ? 'flex flex-wrap items-center gap-[var(--space-2)]' : undefined}>
          {/* The card's only status, here from the start: one that appears together with its text is often not read out.
              It shows between the fields and the buttons, which come last by their order. */}
          <div role="status" aria-live="polite" className={terminal ? 'flex-1' : undefined} data-testid="secret-request-status">
            {terminal ? <EndText request={request} /> : <PendingStatus entry={entry} announced={announced} />}
          </div>
          {terminal && <EndActions entry={entry} />}
        </div>
      </div>
    </section>
  )
}

/** While the card is open: how the sending goes; before that, the card itself if it did not take the focus. */
function PendingStatus({ entry, announced }: { entry: SecretRequestEntry; announced: boolean }) {
  const { request, localPhase, localMessage } = entry
  const line = 'text-[length:var(--type-caption-size)]'
  if (localPhase === 'submitting') return <p className={`${line} text-[var(--color-muted)]`}>Submitting…</p>
  if (localPhase === 'unknown') {
    return <p className={`${line} text-[var(--color-warning)]`}>Submission unknown — checking with the server. Your values will not be sent again.</p>
  }
  if (localPhase === 'rejected' && localMessage) return <p className={`${line} text-[var(--color-error)]`}>{localMessage}</p>
  return announced ? <span className="sr-only">{askerLine(request)}. {request.purpose}</span> : null
}

function askerLine(request: SessionStateSecretRequest): string {
  const name = request.acting_agent_name
  if (!isSignInStep(request)) return `${name} needs a secret`
  // Without a field the step is not always a sign-in; a purchase can wait for the phone too.
  return request.fields.length > 0 ? `${name} needs your help to sign in` : `${name} needs your help`
}

/** What is read out where the focus starts: for a website its site and promise, for a sign-in step also what to do. */
function readOutWith(request: SessionStateSecretRequest, purposeId: string, detailsId: string): string | undefined {
  if (isSignInStep(request)) return `${purposeId} ${detailsId}`
  return request.recipient.kind === 'website_login' ? detailsId : undefined
}

function useNames(request: SessionStateSecretRequest): { workspace: string; agent: string } | null {
  // Names from the shared caches when present (never a request); ids otherwise.
  const client = useContext(QueryClientContext)
  if (!request.owner) return null
  const workspaces = client?.getQueryData<Workspace[]>(workspacesQueryKeys.list({ status: 'active' })) ?? []
  const agents = client?.getQueryData<Agent[]>(['agents']) ?? []
  return {
    workspace: workspaces.find((w) => w.id === request.owner?.workspace_id)?.name ?? request.owner.workspace_id,
    agent: agents.find((a) => a.id === request.owner?.agent_id)?.name ?? request.owner.agent_id,
  }
}

function promiseFor(request: SessionStateSecretRequest): string {
  const { kind } = request.recipient
  if (isSignInStep(request)) return request.fields.length > 0 ? CODE_PROMISE : APPROVAL_PROMISE
  if (kind === 'agent_private') return PRIVATE_SECRET_PROMISE
  if (kind === 'program') return PROGRAM_SECRET_PROMISE
  if (kind === 'website_login') return WEBSITE_LOGIN_PROMISE
  return INTEGRATION_SECRET_PROMISE
}

function CardHeader({ request, detailsId, purposeId }: { request: SessionStateSecretRequest; detailsId: string; purposeId: string }) {
  const names = useNames(request)
  // A website login names its agent and workspace in its own lines.
  const owner = request.recipient.kind === 'website_login' ? null : names
  return (
    <div className="space-y-[var(--space-2)]">
      <div className="flex items-center gap-[var(--space-2)]">
        <LockKey size={16} weight="duotone" className="shrink-0 text-[var(--color-accent)]" aria-hidden="true" />
        <p className="font-medium text-[var(--color-secondary)]" data-testid="secret-request-asker">
          {askerLine(request)}
          {request.origin_label ? <span className="font-[var(--font-weight-regular)] text-[var(--color-muted)]"> · {request.origin_label}</span> : null}
        </p>
      </div>
      <p id={purposeId} className="break-words text-[var(--color-secondary)]" data-testid="secret-request-purpose">{request.purpose}</p>
      <div id={detailsId} className="space-y-[var(--space-2)]">
        <div className="border-l-2 border-[var(--color-border)] pl-[var(--space-2-5)]" data-testid="secret-request-recipient">
          <p className="text-[length:var(--type-caption-size)] uppercase tracking-wider text-[var(--color-muted)]">
            {isSignInStep(request) && request.fields.length === 0 ? '' : 'Used only for · '}
            {RECIPIENT_KIND_LABEL[request.recipient.kind]}
          </p>
          {request.recipient.lines.map((line) => (
            <p key={line} className="break-words text-[var(--color-secondary)]">{line}</p>
          ))}
          {owner && (
            <p className="text-[var(--color-secondary)]" data-testid="secret-request-owner">
              Belongs to {owner.agent} in {owner.workspace}
            </p>
          )}
        </div>
        <p className="text-[length:var(--type-caption-size)] text-[var(--color-muted)]" data-testid="secret-request-promise">
          {promiseFor(request)}
        </p>
      </div>
    </div>
  )
}

/** A 403 from the CSRF check: the submit never reached the handler. */
function isCsrfRejection(error: unknown): boolean {
  return isApiError(error) && error.status === 403 && /csrf/i.test(error.body ?? '')
}

function usePendingSubmit(entry: SecretRequestEntry, clearValues: () => void) {
  const store = useSecretRequestStore
  const requestId = entry.request.request_id

  const checkState = useCallback(async () => {
    store.getState().setLocalPhase(requestId, 'unknown')
    try {
      store.getState().applyState(await getSecretRequest(requestId))
    } catch {
      // Still unknown: the card keeps saying so and offers "Check again".
    }
  }, [requestId, store])

  const send = useCallback(
    async (body: { values: Record<string, string> } | { cancel: true }) => {
      store.getState().setLocalPhase(requestId, 'submitting')
      // FR-075 (founder, 2026-10-14): the typed values leave the inputs the
      // moment they are handed to the one submit — whatever its outcome
      // (saved, refused, lost) they are never kept for a second attempt.
      clearValues()
      try {
        const outcome = await submitSecretRequest(requestId, body)
        store.getState().applyState(outcome.state, outcome.kind)
      } catch (error) {
        if (classifyMutationFailure(error) === 'uncertain') {
          await checkState()
          return
        }
        const message = isCsrfRejection(error)
          // Never replayed automatically (secrets.ts): the person sends again.
          ? 'Not sent — send again.'
          // spec cli-credentials US-8 AS-5: a program card is filled in only
          // from the person's own browser session.
          : isApiError(error) && error.status === 403 && entry.request.recipient.kind === 'program'
            ? PROGRAM_CARD_BROWSER_ONLY
          : isApiError(error) && error.status === 404
            ? 'This request is no longer available.'
            : isApiError(error) && error.status === 413
              ? 'The values are too long altogether.'
              : `${isSignInStep(entry.request) ? 'Not sent' : 'Not saved'}: ${mutationFailureMessage(error)}`
        store.getState().setLocalPhase(requestId, 'rejected', message)
      }
    },
    [checkState, clearValues, entry.request, requestId, store],
  )

  return { send, checkState }
}

function PendingForm({ entry, describedBy, onFocusLeft }: { entry: SecretRequestEntry; describedBy?: string; onFocusLeft: () => void }) {
  const { request, localPhase, checkRequired } = entry
  const [values, setValues] = useState<Record<string, string>>({})
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [formError, setFormError] = useState<string | null>(null)
  const inputs = useRef<Array<HTMLInputElement | null>>([])
  const submitButton = useRef<HTMLButtonElement>(null)
  const form = useRef<HTMLDivElement>(null)
  // Every input node this card ever rendered — kept so a value can be wiped
  // even from a control React has already detached (FR-075).
  const everyInput = useRef(new Set<HTMLInputElement>())
  const clearValues = useCallback(() => {
    setValues({})
    for (const node of everyInput.current) node.value = ''
  }, [])
  // Leaving the screen (terminal state, navigation, unmount) wipes the inputs.
  useEffect(() => {
    const nodes = everyInput.current
    return () => {
      for (const node of nodes) node.value = ''
      nodes.clear()
    }
  }, [])
  const { send, checkState } = usePendingSubmit(entry, clearValues)
  const busy = localPhase === 'submitting'
  const unknown = localPhase === 'unknown'
  const signInStep = isSignInStep(request)
  // FR-071: a card holds 1–8 fields, only a sign-in step may have none.
  // Anything else is malformed and is never actionable (only Cancel stays
  // available).
  const malformed = (request.fields.length < 1 && !signInStep) || request.fields.length > 8

  // Focus starts on the first field (FR-109), without a field on the button.
  // A card comes while the agent works, so it leaves a message that has been
  // begun alone: its rest would land in the card. No card takes the focus from
  // another card.
  useEffect(() => {
    const own = form.current?.closest('[data-testid="secret-request-card"]')
    if (focusIsInAnotherCard(own) || messageBegun()) onFocusLeft()
    else (inputs.current[0] ?? submitButton.current)?.focus()
  }, [onFocusLeft])
  // Sending disabled the control that had the focus. After a refusal it comes
  // back to the start, unless the person has gone elsewhere.
  useEffect(() => {
    if (localPhase !== 'rejected') return
    const active = document.activeElement
    if (!active || active === document.body || form.current?.contains(active)) {
      (inputs.current[0] ?? submitButton.current)?.focus()
    }
  }, [localPhase])
  // A pending request a newer snapshot no longer lists: read its true state.
  useEffect(() => { if (checkRequired) void checkState() }, [checkRequired, checkState])

  const submit = () => {
    if (malformed) return
    const nextErrors: Record<string, string> = {}
    const isProgram = request.recipient.kind === 'program'
    for (const field of request.fields) {
      const value = values[field.key] ?? ''
      const error = isProgram ? programTokenError(value)
        : signInStep ? codeError(value)
        : field.plain ? plainValueError(value) : secretValueError(value)
      if (error) nextErrors[field.key] = error
    }
    setErrors(nextErrors)
    const firstBad = request.fields.findIndex((field) => nextErrors[field.key])
    if (firstBad >= 0) {
      inputs.current[firstBad]?.focus()
      return
    }
    const valueOf = (key: string) => (isProgram ? normalizeProgramToken(values[key] ?? '') : (values[key] ?? ''))
    const body = { values: Object.fromEntries(request.fields.map((field) => [field.key, valueOf(field.key)])) }
    if (byteLength(JSON.stringify(body)) > MAX_BODY_BYTES) {
      setFormError('The values are too long altogether.')
      return
    }
    setFormError(null)
    void send(body)
  }

  const onFieldKeyDown = (index: number) => (event: React.KeyboardEvent<HTMLInputElement>) => {
    if (event.key !== 'Enter') return
    event.preventDefault()
    if (index < request.fields.length - 1) inputs.current[index + 1]?.focus()
    else submit()
  }

  return (
    <div ref={form} className="contents">
      {request.fields.map((field, index) => (
        <Field key={field.key} label={field.label} error={errors[field.key]} required>
          <Input
            ref={(node) => {
              inputs.current[index] = node
              if (node) everyInput.current.add(node)
            }}
            type={field.plain ? 'text' : 'password'}
            autoComplete={signInStep ? 'one-time-code' : field.plain ? 'off' : 'new-password'}
            // A tablet would otherwise start a user name with a capital letter.
            autoCapitalize={field.plain ? 'none' : undefined}
            // The focus starts here, so kind, site and promise are read out with it.
            aria-describedby={index === 0 ? describedBy : undefined}
            spellCheck={false}
            disabled={busy || unknown}
            value={values[field.key] ?? ''}
            data-testid={`secret-request-field-${field.key}`}
            onChange={(event) => {
              const value = event.target.value
              setValues((prev) => ({ ...prev, [field.key]: value }))
              if (errors[field.key]) setErrors((prev) => ({ ...prev, [field.key]: '' }))
            }}
            onKeyDown={onFieldKeyDown(index)}
          />
        </Field>
      ))}
      {/* A whole-card problem is an alert, like a field error (FR-109). */}
      {(formError || malformed) && (
        <p role="alert" className="order-last text-[length:var(--type-caption-size)] text-[var(--color-error)]" data-testid="secret-request-form-error">
          {malformed ? 'This request cannot be filled in — it asks for no fields or too many. The agent can ask again.' : formError}
        </p>
      )}
      <div className="order-last flex flex-wrap items-center gap-[var(--space-2)]">
        {unknown ? (
          <Button type="button" variant="outline" size="sm" onClick={() => void checkState()} data-testid="secret-request-check">
            Check again
          </Button>
        ) : (
          <Button
            ref={submitButton}
            type="button"
            size="sm"
            disabled={busy || malformed}
            aria-describedby={request.fields.length === 0 ? describedBy : undefined}
            onClick={submit}
            data-testid="secret-request-submit"
          >
            {!signInStep && <Key size={13} className="mr-[var(--space-1)]" aria-hidden="true" />}
            {!signInStep ? 'Save secret' : request.fields.length > 0 ? 'Continue' : "I've confirmed it"}
          </Button>
        )}
        <Button
          type="button"
          variant="ghost"
          size="sm"
          disabled={busy || unknown}
          onClick={() => void send({ cancel: true })}
          data-testid="secret-request-cancel"
        >
          Cancel
        </Button>
      </div>
    </div>
  )
}

const TERMINAL_TEXT: Record<Exclude<SessionStateSecretRequest['state'], 'pending'>, string> = {
  submitted: 'Saved',
  cancelled: 'Cancelled — nothing was stored.',
  stopped: 'Stopped — nothing was stored.',
  interrupted: 'Request unavailable — the gateway restarted before anything was stored. The agent can ask again.',
  refused: 'Refused — nothing was stored.',
  expired: 'Time is up — nothing was stored.',
}

/** FR-052: a chat that is loaded again knows only the state, so each state has one text; `submitted` and `stopped` have two. */
const STEP_END_TEXT: Record<Exclude<SessionStateSecretRequest['state'], 'pending' | 'submitted'>, string> = {
  cancelled: 'Closed — nothing was entered.',
  refused: 'Closed — the page has changed or did not take the answer. The agent looks at it.',
  expired: 'Time is up — nothing was entered. Write to the agent to try again.',
  stopped: 'Stopped — nothing was entered.',
  interrupted: 'Request unavailable — Omnipus was restarted. The agent can ask again.',
}

function endTextFor(request: SessionStateSecretRequest, state: Exclude<SessionStateSecretRequest['state'], 'pending'>): string {
  if (!isSignInStep(request)) return TERMINAL_TEXT[state]
  if (state === 'submitted') return request.fields.length > 0 ? 'Sent to the page.' : 'Done.'
  // Stop can come while the code is being typed, and the state doesn't say so.
  if (state === 'stopped' && request.fields.length > 0) return 'Stopped. If you had already sent the code, part of it may be on the page.'
  return STEP_END_TEXT[state]
}

/** A program has its own result line; a website login is known by the site and name above; a sign-in step stores nothing. */
function namesItsReference(kind: SessionStateSecretRequest['recipient']['kind']): boolean {
  return kind !== 'program' && kind !== 'website_login' && kind !== 'website_step'
}

function EndText({ request }: { request: SessionStateSecretRequest }) {
  const state = request.state as Exclude<SessionStateSecretRequest['state'], 'pending'>
  return (
    <p className="text-[var(--color-secondary)]" data-testid="secret-request-result">
      {state === 'submitted' && request.recipient.kind === 'program' ? (
        <ProgramCardResult request={request} />
      ) : (
        <span className={state === 'submitted' ? 'font-medium text-[color:var(--color-success)]' : undefined}>{endTextFor(request, state)}</span>
      )}
      {state === 'submitted' && namesItsReference(request.recipient.kind) && request.reference_names && request.reference_names.length > 0 && (
        <span className="text-[var(--color-muted)]"> · stored as {request.reference_names.join(', ')}</span>
      )}
    </p>
  )
}

function EndActions({ entry }: { entry: SecretRequestEntry }) {
  const { request } = entry
  return (
    <>
      {!entry.continuationUnconfirmed && (
        <Button type="button" variant="ghost" size="sm" onClick={() => {
          useSecretRequestStore.getState().dismiss(request.request_id)
          focusComposer()
        }}>
          Dismiss
        </Button>
      )}
      {entry.continuationUnconfirmed && (
        <ErrorState
          className="w-full items-start py-[var(--space-0)]"
          message="Saved, but the agent's next step is not confirmed. Reopen this chat to retry. Your values will not be sent again."
        />
      )}
    </>
  )
}

/**
 * A submitted program card (spec cli-credentials FR-051, S-54, S-140, S-141):
 * "Stored" plus the account check result of the card's OWN generation, read
 * from Settings → Programs' list after a reload too. Once the program's token
 * has been replaced, the card says so and never shows the newer token's
 * account.
 */
function ProgramCardResult({ request }: { request: SessionStateSecretRequest }) {
  const programId = request.recipient.program_id
  const generation = request.program_generation
  const programs = useQuery({
    queryKey: programsQueryKeys.list,
    queryFn: fetchPrograms,
    enabled: programId !== undefined && generation !== undefined,
    refetchInterval: (current) => (anyChecking(current.state.data?.entries) ? 1_000 : false),
  })
  const entry = programs.data?.entries.find((candidate) => candidate.id === programId)
  let detail: string | null = null
  let text = 'Stored'
  if (entry && generation !== undefined) {
    if (entry.connection.generation !== generation) {
      text = 'Stored — replaced by a newer token'
    } else if (entry.connection.state === 'checking') {
      text = 'Stored — checking the account…'
    } else if (entry.connection.state !== 'not_connected') {
      detail = connectionBadgeText(entry.connection)
      if ((entry.connection.state === 'check_failed' || entry.connection.state === 'saved_not_checked') && entry.connection.message) {
        detail = entry.connection.message
      }
    }
  }
  return (
    <span data-testid="secret-request-program-result">
      <span className="font-medium text-[color:var(--color-success)]">{text}</span>
      {/* The check result is its own element (S-54, S-140): the card shows the
          result text itself, the separator is only decoration. */}
      {detail && (
        <span className="text-[var(--color-muted)]">
          <span aria-hidden="true"> · </span>
          <span>{detail}</span>
        </span>
      )}
    </span>
  )
}
