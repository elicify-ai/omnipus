// useNotificationTaskFocus — the Tasks panel's half of a notification's
// §7.6 task / plan target (notifications spec §7.6, S-05). The centre or a
// pop-up records which task or plan to open (useUiStore.notificationTaskFocus)
// and navigates to the workspace's Tasks panel; once this panel's own lists
// have loaded through the normal REST calls, it opens that object, or says
// "This task no longer exists." / "This plan no longer exists." and stays.

import { useEffect } from 'react'

import { useUiStore } from '@/store/ui'

interface NotificationTaskFocusOptions {
  workspaceId: string
  taskIds: readonly string[] | null
  planIds: readonly string[] | null
  onSelectTask: (taskId: string) => void
  onSelectPlan: (planId: string) => void
}

/** `taskIds` / `planIds` are null until that list has loaded. */
export function useNotificationTaskFocus({ workspaceId, taskIds, planIds, onSelectTask, onSelectPlan }: NotificationTaskFocusOptions) {
  const focus = useUiStore((s) => s.notificationTaskFocus)
  const setFocus = useUiStore((s) => s.setNotificationTaskFocus)
  const addToast = useUiStore((s) => s.addToast)

  useEffect(() => {
    if (!focus || focus.workspaceId !== workspaceId) return
    if (focus.taskId !== undefined) {
      if (taskIds === null) return
      setFocus(null)
      if (taskIds.includes(focus.taskId)) onSelectTask(focus.taskId)
      else addToast({ message: 'This task no longer exists.', variant: 'error' })
      return
    }
    if (focus.planId !== undefined) {
      if (planIds === null) return
      setFocus(null)
      if (planIds.includes(focus.planId)) onSelectPlan(focus.planId)
      else addToast({ message: 'This plan no longer exists.', variant: 'error' })
    }
  }, [focus, workspaceId, taskIds, planIds, onSelectTask, onSelectPlan, setFocus, addToast])
}
