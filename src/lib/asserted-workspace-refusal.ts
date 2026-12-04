// asserted-workspace-refusal — the plain sentence a person sees when the
// server refuses a send that asserted a workspace (Mark & ask, founder Q3 A).
//
// Mark & ask sends the FILE's workspace as metadata.workspace_id; when the
// chat is bound to another workspace the server's ValidateWorkspaceReuse
// refuses with ErrWorkspaceImmutable (pkg/session/workspace_binding.go), sent
// as an error frame tagged with the chat but with no client_message_id
// (pkg/gateway/websocket_chat.go). The same server text can come from other
// paths, which assert no file, so the file sentence is used only while the
// chat's last message on the wire is an asserted send the server has not yet
// accepted; any other refusal keeps the server's own words.
//
// The record is set in bound-send.ts deliver() once the message really goes
// out, and cleared when that message is accepted (message_status other than
// failed, session_started), when the chat's turn ends (done), when the next
// send to that chat starts, on sign-out, and when the refusal is shown.

/** The server's ErrWorkspaceImmutable text (pkg/session/workspace_binding.go). */
const SERVER_WORKSPACE_REFUSAL = 'this conversation cannot change workspace; open the conversation in the workspace you want'

/** What the person sees in that chat. */
export const ASSERTED_WORKSPACE_REFUSAL_TEXT =
  "I couldn't take this request: this chat belongs to a different workspace than the file you marked. Open a chat in the file's workspace and send it again."

/** What the person sees when Send finds recovered Mark & ask text about files
 *  in two or more workspaces in one box: nothing is sent, the box stays.
 *  Wording not final (Chief Architect). */
export const ASKS_IN_TWO_WORKSPACES_TEXT =
  "I didn't send this: it points to files in different workspaces. Send them one at a time."

/** Chat id -> client_message_id of its asserted send awaiting an answer. */
const awaitingAnswer = new Map<string, string>()

/** An asserted send to `sessionId` went on the wire. */
export function noteAssertedWorkspaceSend(sessionId: string, clientMessageId: string): void {
  awaitingAnswer.set(sessionId, clientMessageId)
}

/** The chat has no asserted send awaiting an answer any more. */
export function forgetAssertedWorkspaceSend(sessionId: string): void {
  awaitingAnswer.delete(sessionId)
}

/** The server accepted this message: it can no longer be refused. */
export function forgetAssertedWorkspaceMessage(clientMessageId: string): void {
  for (const [sessionId, id] of awaitingAnswer) {
    if (id === clientMessageId) awaitingAnswer.delete(sessionId)
  }
}

/** Sign-out: nothing is awaiting an answer. */
export function forgetAllAssertedWorkspaceSends(): void {
  awaitingAnswer.clear()
}

/** The sentence to show for an error frame, or undefined to keep the
 *  frame's own message. Consumes the chat's pending asserted send. */
export function assertedWorkspaceRefusalText(sessionId: string | undefined, message: string | undefined): string | undefined {
  if (!sessionId || !awaitingAnswer.has(sessionId)) return undefined
  if (!message?.startsWith(SERVER_WORKSPACE_REFUSAL)) return undefined
  awaitingAnswer.delete(sessionId)
  return ASSERTED_WORKSPACE_REFUSAL_TEXT
}
