import { useEffect } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useUiStore } from '@/store/ui'
import { leaveGateThen } from '@/components/panel-shell/leaveGate'

// Calendar tab — RETIRED AS A PAGE (wave 3, SP-6/SP-39). Day/Week/Month all
// render inside the side panel; this route is kept — deliberately — as a
// redirect stub (the workspaces.$workspaceId.media.tsx precedent): a
// bookmarked or deep-linked /workspaces/{id}/calendar URL must not 404 or
// dead-end. Landing here retargets to the deep-link form of the same
// destination (side-panel-shell-spec.md §8.2):
// `/workspaces/{id}/chat?panel=calendar` (replace). The chat route's
// deep-link restore owns the actual panel open — the redirect itself makes
// NO store call, so the panel state has exactly one writer: the URL contract.
//
// #2084: one exception, `?at=<epoch ms>` (a chat task card's "Open
// calendar" link, built from the task's next run the server reported). The
// chat route's `panel` contract has no date key, so — exactly like the
// retired Mail route and a §17 chat_link — this route opens the Calendar
// panel itself with the instant in its context, then lands on chat. The
// deep-link restore then finds the panel already open for this workspace and
// keeps that context.
interface CalendarRouteSearch {
  at?: number
}

/** A usable instant: a finite whole number of milliseconds (number or numeric string). */
function readAt(raw: unknown): number | undefined {
  const value = typeof raw === 'string' && raw.trim() !== '' ? Number(raw) : raw
  return typeof value === 'number' && Number.isSafeInteger(value) ? value : undefined
}

function WorkspaceCalendarRedirect() {
  const { workspaceId } = Route.useParams()
  const { at } = Route.useSearch()
  const navigate = useNavigate()

  useEffect(() => {
    const landOnChat = () => {
      void navigate({
        to: '/workspaces/$workspaceId/chat',
        params: { workspaceId },
        search: { panel: 'calendar' },
        replace: true,
      })
    }
    if (at === undefined) {
      landOnChat()
      return
    }
    leaveGateThen(useUiStore.getState().activePanel?.id ?? null, () => {
      useUiStore.getState().openPanel('calendar', { workspaceId, calendarFocus: { atMs: at } })
      landOnChat()
    })
  }, [workspaceId, at, navigate])

  return (
    <div className="flex items-center justify-center h-full min-h-[200px]">
      <div className="w-6 h-6 rounded-full border-2 border-[var(--color-accent)] border-t-transparent animate-spin" />
    </div>
  )
}

export const Route = createFileRoute('/_app/workspaces/$workspaceId/calendar')({
  validateSearch: (search: Record<string, unknown>): CalendarRouteSearch => ({
    at: readAt(search.at),
  }),
  component: WorkspaceCalendarRedirect,
})
