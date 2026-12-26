// PermissionRow — one tool or skill on Skills & Tools: Allow / Ask / Deny,
// "What the model sees" and the row's own save status (C-16).

import type { ReactNode } from 'react'
import { CaretDown, Lock, SealCheck } from '@phosphor-icons/react'
import { formatRelative } from '@/lib/formatRelative'
import type { ModelVisibility, ToolPolicy } from '@/lib/api/generated/openapi-types'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { TextToggle } from '@/components/ui/text-toggle'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { SAVE_TEXT, type PermissionSaveQueue, type PermissionSection, type SaveStatus } from '@/lib/permissionSaveQueue'
import {
  LEVELS,
  LEVEL_MEANINGS,
  LEVEL_WORDS,
  LOCKED_LEVEL_SENTENCE,
  POLICIES,
  POLICY_WORDS,
  PROSE_MEASURE,
  SKILL_TOOL_SENTENCE,
  fullTokensText,
  levelOf,
  policyOf,
  type CatalogItem,
} from './skillsToolsModel'

function statusText(status: SaveStatus): string {
  switch (status.kind) {
    case 'saving': return SAVE_TEXT.saving
    case 'saved': return SAVE_TEXT.saved
    case 'refused': return status.text
    case 'not_applied': return SAVE_TEXT.notApplied
    case 'checking': return SAVE_TEXT.checking
    case 'shown_stored': return SAVE_TEXT.shownStored
    case 'load_failed': return SAVE_TEXT.loadFailed
  }
}

const RETRYABLE: ReadonlySet<SaveStatus['kind']> = new Set(['refused', 'not_applied', 'load_failed'])

/**
 * A row's save status with its Retry, shown inside the row it belongs to.
 * "Saving…" and "Saved" go to a polite status region that stays mounted, but
 * only for the key that announces its click (queue.announces): a Set all of
 * five rows is one announcement, not five, and the other rows show the same
 * words as plain text (CA ruling decisions/2026-12-04-ca-2051-s03-s68-readings.md).
 * The trust block is its own click, so it announces its own save. A problem
 * uses role="alert".
 */
export function SaveStatusLine({ queue, section, name }: { queue: PermissionSaveQueue; section: PermissionSection; name?: string }) {
  const status = queue.statusOf(section, name)
  const problem = status !== undefined && status.kind !== 'saving' && status.kind !== 'saved'
  const progress = status && !problem ? statusText(status) : ''
  const announces = queue.announces(section, name)
  return (
    <div className="flex flex-wrap items-center gap-[var(--space-2)] text-[length:var(--type-caption-size)]">
      <span role="status" className="text-[var(--color-muted)]">{announces ? progress : ''}</span>
      {!announces && progress && <span className="text-[var(--color-muted)]">{progress}</span>}
      {status && problem && <span role="alert" className="text-[var(--color-warning)]">{statusText(status)}</span>}
      {status && RETRYABLE.has(status.kind) && (
        <Button variant="outline" size="sm" className="h-7 pointer-coarse:min-h-[var(--target-touch-minimum)]" onClick={() => queue.retry(section, name)}>
          Retry
        </Button>
      )}
    </div>
  )
}

const FACT_CLASS = 'text-[length:var(--type-caption-size)] text-[var(--color-muted)]'

/**
 * A line label shown only on a phone, where each row becomes a card with a
 * "Permission" and a "What the model sees" line (US-10 AS3, S-68, FR-051).
 */
function PhoneLabel({ children }: { children: string }) {
  return <span className={`sm:hidden ${FACT_CLASS}`}>{children}</span>
}

/**
 * A skill row's facts: the "Built-in · read-only" badge, Verified or Unverified
 * (S-34, C-5), the version chip and "by {author}" (founder Q2 A, 2026-12-05),
 * when it was last used (ADR-072 D3.1) and, at Full, what it costs (C-14, D18
 * rows 1-5).
 */
function SkillFacts({ facts, sizeShown }: { facts: NonNullable<CatalogItem['skill']>; sizeShown: boolean }) {
  return (
    <>
      {/* The spaces keep each fact a separate word in the row's text. */}
      {' '}
      {facts.builtin && (
        <Badge variant="muted" title="Built-in skills update with Omnipus and cannot be removed">
          <Lock size={12} weight="bold" aria-hidden="true" />
          Built-in · read-only
        </Badge>
      )}
      {' '}
      {facts.verified ? (
        <span className={`inline-flex items-center gap-[var(--space-1)] ${FACT_CLASS}`}>
          <SealCheck size={12} weight="bold" aria-hidden="true" />
          Verified
        </span>
      ) : (
        // V-7: an unverified skill says so in words, not only by a missing mark.
        <span className={FACT_CLASS}>Unverified</span>
      )}
      {' '}
      {facts.version && (
        <Badge variant="outline" className="font-mono">{`v${facts.version}`}</Badge>
      )}
      {' '}
      {facts.author && <span className={FACT_CLASS}>{`by ${facts.author}`}</span>}
      {' '}
      <span className={FACT_CLASS}>
        {facts.lastInvoked ? `Last used ${formatRelative(facts.lastInvoked)}` : 'Never used'}
      </span>
      {' '}
      {sizeShown && facts.fullTokens !== undefined && (
        <span className={FACT_CLASS}>{fullTokensText(facts.fullTokens)}</span>
      )}
    </>
  )
}

interface PermissionRowProps {
  item: CatalogItem
  queue: PermissionSaveQueue
  disabled: boolean
  testIdPrefix: 'tool' | 'skill'
  onPolicy: (item: CatalogItem, policy: ToolPolicy) => void
  onLevel: (item: CatalogItem, level: ModelVisibility) => void
  onRowFocus: (key: string, choice: string | null) => void
  /** The row's own menu (More actions on a skill row). */
  actions?: ReactNode
  /** S-15: selects the Skills tab; the `Skill` row's sentence links to it. */
  onShowSkillsTab?: () => void
}

const SKILLS_TAB_WORDS = 'Skills tab'

/**
 * A fixed row's sentence. The `Skill` row's sentence names the Skills tab as
 * a link that selects that tab (spec S-15, T-Q2 A); the words stay the same.
 */
function FixedSentence({ sentence, onShowSkillsTab }: { sentence: string; onShowSkillsTab?: () => void }) {
  const at = sentence === SKILL_TOOL_SENTENCE && onShowSkillsTab ? sentence.indexOf(SKILLS_TAB_WORDS) : -1
  return (
    <p className="max-w-[28rem] text-[length:var(--type-caption-size)] text-[var(--color-muted)]">
      {at < 0 ? sentence : (
        <>
          {sentence.slice(0, at)}
          <Button asChild variant="link" size="sm" className="h-auto p-0 align-baseline text-[length:var(--type-caption-size)]">
            {/* A real link (the Skills tab of this page, hash route); a click
                selects the tab in place instead of reloading the route. */}
            <a
              tabIndex={0}
              href="/#/skills"
              onClick={(event) => {
                event.preventDefault()
                onShowSkillsTab?.()
              }}
            >
              {SKILLS_TAB_WORDS}
            </a>
          </Button>
          {sentence.slice(at + SKILLS_TAB_WORDS.length)}
        </>
      )}
    </p>
  )
}

export function PermissionRow({ item, queue, disabled, testIdPrefix, onPolicy, onLevel, onRowFocus, actions, onShowSkillsTab }: PermissionRowProps) {
  const policy = policyOf(queue, item)
  const level = levelOf(queue, item)
  const statusSection = queue.statusOf(item.levelSection, item.key) && !queue.statusOf(item.policySection, item.key)
    ? item.levelSection
    : item.policySection
  return (
    <div
      data-testid={`${testIdPrefix}-row-${item.key}`}
      data-row-key={item.key}
      onFocus={(event) => onRowFocus(item.key, (event.target as HTMLElement).getAttribute('data-choice'))}
      className="flex flex-col gap-[var(--space-1)] border-b border-[var(--color-border)] py-[var(--space-2)] last:border-b-0 max-sm:my-[var(--space-1)] max-sm:rounded-md max-sm:border max-sm:px-[var(--space-2)] max-sm:last:border-b"
    >
      <div className="flex flex-wrap items-start justify-between gap-[var(--space-2)]">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-x-[var(--space-2)]">
            <span className="font-mono text-[length:var(--type-utility-xs-size)] text-[var(--color-secondary)] wrap-anywhere">{item.label}</span>
            {item.skill && <SkillFacts facts={item.skill} sizeShown={level === 'full' && !item.loadError} />}
          </div>
          {item.description && (
            <p className={`text-[length:var(--type-caption-size)] text-[var(--color-muted)] wrap-anywhere ${PROSE_MEASURE}`}>{item.description}</p>
          )}
          {item.loadError && (
            <p className={`text-[length:var(--type-caption-size)] wrap-anywhere ${PROSE_MEASURE}`}>
              <span className="font-medium text-[var(--color-error)]">Cannot load</span>
              <span className="text-[var(--color-muted)]">{`: ${item.loadError}`}</span>
            </p>
          )}
        </div>
        {item.fixedSentence ? (
          <FixedSentence sentence={item.fixedSentence} onShowSkillsTab={onShowSkillsTab} />
        ) : (
          <div className="flex shrink-0 flex-wrap items-center gap-[var(--space-1)] max-sm:w-full">
            <PhoneLabel>Permission</PhoneLabel>
            <div role="group" aria-label={`Permission for ${item.label}`} className="flex items-center gap-[var(--space-1)]">
              {POLICIES.map((choice) => (
                <TextToggle
                  key={choice}
                  size="sm"
                  data-choice={choice}
                  pressed={policy === choice}
                  disabled={disabled || item.refused.includes(choice)}
                  onPressedChange={() => { if (policy !== choice) onPolicy(item, choice) }}
                  className="pointer-coarse:min-h-[var(--target-touch-minimum)] pointer-coarse:min-w-[var(--target-touch-minimum)]"
                >
                  {POLICY_WORDS[choice]}
                </TextToggle>
              ))}
            </div>
            {actions}
          </div>
        )}
        {item.fixedSentence && actions}
      </div>
      <div className="flex flex-wrap items-center gap-[var(--space-2)]">
        {item.levelLocked ? (
          item.fixedSentence ? null : (
            <>
              <PhoneLabel>What the model sees</PhoneLabel>
              <p className="text-[length:var(--type-caption-size)] text-[var(--color-muted)]">{LOCKED_LEVEL_SENTENCE}</p>
            </>
          )
        ) : (
          <>
            <PhoneLabel>What the model sees</PhoneLabel>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button
                  variant="ghost"
                  size="sm"
                  disabled={disabled}
                  data-choice="level"
                  aria-label={`What the model sees for ${item.label}: ${LEVEL_WORDS[level]}`}
                  className="h-7 gap-[var(--space-1)] px-[var(--space-1)] text-[length:var(--type-caption-size)] text-[var(--color-muted)] pointer-coarse:min-h-[var(--target-touch-minimum)] pointer-coarse:min-w-[var(--target-touch-minimum)]"
                >
                  {LEVEL_WORDS[level]}
                  <CaretDown size={11} aria-hidden="true" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="start">
                {LEVELS.map((choice) => (
                  <DropdownMenuItem key={choice} onClick={() => { if (choice !== level) onLevel(item, choice) }}>
                    <span>
                      <span className="font-medium">{LEVEL_WORDS[choice]}</span>
                      {`: ${LEVEL_MEANINGS[choice]}`}
                    </span>
                  </DropdownMenuItem>
                ))}
              </DropdownMenuContent>
            </DropdownMenu>
          </>
        )}
        <SaveStatusLine queue={queue} section={statusSection} name={item.key} />
      </div>
    </div>
  )
}
