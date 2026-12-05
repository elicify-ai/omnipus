// useNotificationTaskFocus — the Tasks panel's half of a notification's
// §7.6 task / plan target (notifications spec §7.6, S-05). The centre or a
// pop-up records which task or plan to open (useUiStore.notificationTaskFocus)
// and navigates to the workspace's Tasks panel; once this panel's own lists
// have loaded through the normal REST calls, it opens that object, or says
// "This task no longer exists." / "This plan no longer exists." and stays.

import { useEffect, useRef } from 'react'

import { fetchPlan, fetchTask, isApiError } from '@/lib/api'
import { getAccountEpoch } from '@/lib/accountEpoch'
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
  const mounted = useRef(true)

  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])

  useEffect(() => {
    if (!focus || focus.workspaceId !== workspaceId) return
    // #1604 TEAM-B-02d, §7.6 line 708: the cached list may still hold an
    // object deleted since it loaded, so the object itself is loaded fresh.
    // Only a 404 is "gone"; any other failure (a 500, the network) opens it
    // as before and its own screen shows the load state (row step 6).
    const decide = (check: () => Promise<unknown>, open: () => void, gone: string) => {
      setFocus(null)
      const account = getAccountEpoch()
      check().then(
        () => {
          if (getAccountEpoch() === account && mounted.current) open()
        },
        (err: unknown) => {
          if (getAccountEpoch() !== account) return
          if (isApiError(err) && err.status === 404) addToast({ message: gone, variant: 'error' })
          else if (mounted.current) open()
        },
      )
    }
    if (focus.taskId !== undefined) {
      if (taskIds === null) return
      const taskId = focus.taskId
      decide(() => fetchTask(taskId), () => onSelectTask(taskId), 'This task no longer exists.')
      return
    }
    if (focus.planId !== undefined) {
      if (planIds === null) return
      const planId = focus.planId
      decide(() => fetchPlan(planId), () => onSelectPlan(planId), 'This plan no longer exists.')
    }
  }, [focus, workspaceId, taskIds, planIds, onSelectTask, onSelectPlan, setFocus, addToast])
}
