// What an approval card says about the request itself: the warning of a shell
// command, and how far an approval reaches. Shared by ToolApprovalPanel and
// ToolApprovalModal, so both read the same facts.
import { ONE_REQUEST_APPROVAL_NOTICE } from '@/lib/alwaysAskTools'
import type { ApprovalAction } from './ApprovalCard'

// A shell card carries its reason in the call's own args: `adr092_kind` and
// `note`, a sentence the server has written. The kinds the server sends:
//   - "destructive" (pkg/tools/shell_destructive.go): the command deletes
//     something or throws away git work; the note names what.
//   - "rule_ask" (pkg/agent/loop_policy.go::ruleAskRequestArgs): an operator
//     command rule asks for this command; the note names the rule.
// Any other kind gets a neutral headline.
const WARNING_HEADLINES: Record<string, string> = {
  destructive: 'This command deletes something or throws away git work.',
  rule_ask: 'An operator command rule requires approval for this command.',
}

export interface CommandWarning {
  kind: string
  headline: string
  detail: string
}

/** The warning of a shell card, or null when the call carries none. */
export function commandWarning(args: Record<string, unknown>): CommandWarning | null {
  const kind = args.adr092_kind
  const note = args.note
  if (typeof kind !== 'string' || typeof note !== 'string' || note.length === 0) return null
  return { kind, headline: WARNING_HEADLINES[kind] ?? 'This command needs your approval.', detail: note }
}

const TASK_LOGIN_NOTICE = 'If you approve, this task may use this website login now and in later runs of this task.'

// A browser_type form can fill a field from the saved username or password.
// This recognises the reference for display; the server validates the form.
function isSavedLoginField(field: unknown): boolean {
  if (!field || typeof field !== 'object' || Array.isArray(field)) return false
  const { selector, role, name, index, text, option, checked, saved_login } = field as Record<string, unknown>
  return (saved_login === 'username' || saved_login === 'password')
    && [selector, role, name].some((value) => typeof value === 'string' && value !== '')
    && (index == null || Number.isInteger(index))
    && text == null && option == null && checked == null
}

/**
 * The scope of the approval and the sentence that explains it, or null when
 * the card's own choices already say it. Follows the answers the server offers:
 *   - a time choice or a version approval reaches further, and its button says so;
 *   - a saved website login without a time choice is approved for the task;
 *   - every other card that can only be approved once is about this request.
 */
export function approvalReachNotice(card: {
  toolName: string
  args: Record<string, unknown>
  offeredActions: readonly ApprovalAction[]
  /** The one approval of this card installs a skill and approves its version. */
  approvesVersion?: boolean
}): { kind: 'task-login' | 'one-request'; text: string } | null {
  const { toolName, args, offeredActions, approvesVersion = false } = card
  if (approvesVersion || !offeredActions.includes('allow_once')) return null
  const reachesFurther = offeredActions.some(
    (action) => action === 'allow_for' || action === 'approve_version' || action === 'approve_version_allow_for',
  )
  if (reachesFurther) return null
  if (toolName === 'browser_type' && (
    typeof args.saved_login === 'string'
    || (Array.isArray(args.fields) && args.fields.some(isSavedLoginField))
  )) return { kind: 'task-login', text: TASK_LOGIN_NOTICE }
  return { kind: 'one-request', text: ONE_REQUEST_APPROVAL_NOTICE }
}
