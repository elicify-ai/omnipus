// #1604 RED-test harness — mounts the REAL pop-up host and the REAL catalogued
// Sheet primitives in a real browser so z-index/positioning/geometry are real
// layout (jsdom has no layout; an elementFromPoint there proves nothing).
//
// What is real (nothing is mocked):
//   - ToastContainer (src/components/ui/toast-container.tsx), which always
//     hosts NotificationPopups — the bottom-right `fixed … z-[100]` stack.
//   - Sheet/SheetContent/SheetHeader/SheetFooter/Button — the exact components
//     CalendarEventSlideOver composes its editor from, with the event editor's
//     own SheetContent/footer classes (`w-full sm:max-w-md flex flex-col p-0`,
//     `flex-row gap-… px-… py-… flex-shrink-0`), so the editor surface and its
//     Cancel button sit where the real event editor's do.
//   - The notifications store: pop-ups are injected through the store's real
//     `apply(notification_created, popup: true)` — the same entry the wire
//     handler uses (src/store/notifications.ts::apply) — never by DOM surgery.
//
// The harness page itself is test-owned scaffolding under tests/; no production
// file is touched. The router is the in-repo minimal real-router pattern
// (src/components/panel-shell/usePanelShell.standalone.test.tsx::renderSource).
import { useState } from 'react'
import { createRoot } from 'react-dom/client'
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import type { NotificationCreatedFrame } from '@/lib/api/generated/asyncapi-types'
import { Button } from '@/components/ui/button'
import { ToastContainer } from '@/components/ui/toast-container'
import {
  Sheet,
  SheetContent,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { useNotificationsStore } from '@/store/notifications'
import '@/styles/globals.css'

/** Exposed to the Playwright spec: inject a created frame through the store's
 * real apply() — the identical path a `notification_created` wire frame takes.
 * Never called by production code; exists so the test does not fabricate DOM. */
interface PopupTestHooks {
  applyCreated: (frame: NotificationCreatedFrame) => void
}
declare global {
  interface Window {
    __omnipusNotif1604Test?: PopupTestHooks
  }
}

function Harness() {
  const [editorOpen, setEditorOpen] = useState(false)
  return (
    <div style={{ width: '100%', height: '100vh', overflow: 'hidden' }}>
      <main style={{ padding: 'var(--space-4)' }}>
        <Button type="button" data-testid="harness-open-editor" onClick={() => setEditorOpen(true)}>
          Open event editor
        </Button>
      </main>
      {/* The event editor surface: a right-side Sheet with a Cancel/Save footer,
          composed exactly like CalendarEventSlideOver (same width class, same
          flex-column content, same footer row classes). */}
      <Sheet open={editorOpen} onOpenChange={setEditorOpen}>
        <SheetContent
          side="right"
          className="w-full sm:max-w-md flex flex-col p-0"
          data-testid="harness-editor"
        >
          <SheetHeader>
            <SheetTitle>Edit recurring task</SheetTitle>
          </SheetHeader>
          <div className="flex-1 overflow-y-auto px-[var(--space-4)] py-[var(--space-3)]">
            <p data-testid="harness-editor-body" style={{ color: 'var(--color-secondary)' }}>
              Editor body (scrollable area stands in for the event editor's form fields).
            </p>
          </div>
          <SheetFooter className="flex-row gap-[var(--space-2)] px-[var(--space-4)] py-[var(--space-3)] flex-shrink-0">
            <Button
              type="button"
              variant="ghost"
              className="flex-1"
              data-testid="harness-editor-cancel"
              onClick={() => setEditorOpen(false)}
            >
              Cancel
            </Button>
            <Button
              type="button"
              className="flex-1 bg-[var(--color-accent)] text-[var(--color-primary)]"
            >
              Save series
            </Button>
          </SheetFooter>
        </SheetContent>
      </Sheet>
      {/* Same mount level as the app: AppShell renders ToastContainer as a
          root-level sibling of the sheets (src/components/layout/AppShell.tsx). */}
      <ToastContainer />
    </div>
  )
}

const rootRoute = createRootRoute({ component: Harness })
const router = createRouter({
  routeTree: rootRoute,
  history: createMemoryHistory({ initialEntries: ['/'] }),
})

window.__omnipusNotif1604Test = {
  applyCreated: (frame) => useNotificationsStore.getState().apply(frame),
}

const container = document.getElementById('root')
if (!container) throw new Error('harness: #root missing')
createRoot(container).render(<RouterProvider router={router} />)
