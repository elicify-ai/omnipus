// #1994 — after a Board task run finishes (Done, "Goal met"), its open task
// chat still shows "Waiting for response..." with a red Stop button until a
// reload. Expected (issue): the composer returns to normal when the run ends,
// without a reload.
//
// The one live completion signal the contract gives the client is
// task_run_status (contracts/asyncapi.yaml TaskRunStatusFrame: "emitted at
// run open and close"). The link from a task/run to its chat session is the
// task's / the run's session_id (generated Task.session_id; TaskRun.session_id
// is "the chat session this run produced"), which the SPA already uses to
// open the task chat (TaskDetailPanel → OpenInChatButton). This test seeds
// every real lookup surface the frames slice already touches (the task detail
// and list keys, the runs key it invalidates) and pins only the issue's
// outcome: after the close frame, the open chat's turn display ends — no
// reload. The mechanism the fix chooses is its own; if it reads a different
// surface, the test is reconciled by the test author, not silently.
import { describe, expect, it, beforeEach } from 'vitest'
import { act } from 'react'
import { useChatStore } from './store'
import { useSessionStore } from '@/store/session'
import { queryClient } from '@/lib/queryClient'
import { tasksQueryKeys } from '@/lib/api'
import type { Task } from '@/lib/api/generated/openapi-types'
import type { TaskRunStatusFrame } from '@/lib/api/generated/asyncapi-types'

const TASK_ID = 'task-1994'
const RUN_ID = 'run-1994'
const CHAT_SID = 'session-task-1994-chat'
const OTHER_SID = 'session-task-1994-other'

const task = {
  id: TASK_ID,
  title: 'Summarize the run',
  action: 'llm',
  status: 'in_progress',
  session_id: CHAT_SID,
} as unknown as Task

function openStreamingTaskChat(sid: string) {
  act(() => {
    useChatStore.setState((state) => ({
      sessionsById: {
        ...state.sessionsById,
        // A real attached session carries a history bucket; the foreground
        // sync after any frame walks it (bucket.messageOrder), so the
        // fabricated chat gets the same empty-bucket shape.
        [sid]: {
          ...(state.sessionsById[sid] ?? {}),
          messagesById: {},
          messageOrder: [],
          isStreaming: true,
          activeTurnId: 'turn-1994',
        },
      },
    }))
    useSessionStore.setState({ activeSessionId: sid, attachedTaskTitle: 'Summarize the run' })
  })
}

function streaming(sid: string): boolean | undefined {
  return useChatStore.getState().sessionsById[sid]?.isStreaming
}

beforeEach(() => {
  act(() => {
    useChatStore.setState(useChatStore.getInitialState(), true)
    useSessionStore.setState(useSessionStore.getInitialState(), true)
  })
  queryClient.clear()
  queryClient.setQueryData(tasksQueryKeys.detail(TASK_ID), task)
  queryClient.setQueryData(tasksQueryKeys.list(), [task])
  queryClient.setQueryData(tasksQueryKeys.runs(TASK_ID), [
    { run_id: RUN_ID, task_id: TASK_ID, status: 'in_progress', session_id: CHAT_SID },
  ])
})

describe("#1994: a finished task run must end its open chat's turn display without a reload", () => {
  it('task_run_status done clears the streaming state of the run chat', () => {
    openStreamingTaskChat(CHAT_SID)
    expect(streaming(CHAT_SID), 'fixture: the task chat is mid-run (Waiting for response..., Stop)').toBe(true)

    act(() => {
      const frame: TaskRunStatusFrame = { type: 'task_run_status', task_id: TASK_ID, run_id: RUN_ID, status: 'done' }
      useChatStore.getState().handleFrame(frame)
    })

    expect(
      streaming(CHAT_SID),
      '#1994: after the run is done, the open task chat must stop showing Waiting for response/Stop without a reload',
    ).toBe(false)
  })

  it("an open run (in_progress) and another task's run leave the chat untouched", () => {
    openStreamingTaskChat(CHAT_SID)
    useChatStore.setState((state) => ({
      sessionsById: { ...state.sessionsById, [OTHER_SID]: { ...(state.sessionsById[OTHER_SID] ?? {}), isStreaming: true } },
    }))

    act(() => {
      useChatStore.getState().handleFrame({ type: 'task_run_status', task_id: TASK_ID, run_id: RUN_ID, status: 'in_progress' })
      useChatStore.getState().handleFrame({ type: 'task_run_status', task_id: 'task-other-1994', run_id: 'run-other', status: 'done' })
    })

    expect(streaming(CHAT_SID), 'a run that has not finished keeps its chat streaming').toBe(true)
    expect(streaming(OTHER_SID), "another task's run must not end this chat").toBe(true)
  })
})
