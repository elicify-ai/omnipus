import type { Page } from '@playwright/test';
import { WsFrame } from '../../../src/lib/api/generated/ws-schemas';

// Diagnostic only. Attach replies on one socket are serialized, and the reply
// carries the addressed session, not a request ID. Keep the FIFO per session.
export function chatWireReceipt(socket: number) {
  const attaches: Array<{ ordinal: number; reason: string }> = [];
  const pending = new Map<string, typeof attaches>();
  const completions: Array<{ request: number | null; reason: string; mode: string; forwarded: boolean }> = [];
  const stopAcks: Array<{ seq: number | null; stage: string }> = [];
  return {
    sent(frame: WsFrame) {
      if (frame.type !== 'attach_session') return;
      const reason = frame.ack_attention ? 'mark-seen' : attaches.length > 0 ? 'same-socket-attach' : socket > 1 ? 'reconnect' : 'open';
      const attach = { ordinal: attaches.length + 1, reason };
      attaches.push(attach);
      const queue = pending.get(frame.session_id) ?? [];
      queue.push(attach);
      pending.set(frame.session_id, queue);
    },
    received(frame: WsFrame, forwarded = true) {
      if (frame.type === 'catch_up_complete') {
        const attach = pending.get(frame.session_id)?.shift();
        completions.push({ request: attach?.ordinal ?? null, reason: attach?.reason ?? 'unmatched', mode: frame.mode, forwarded });
      } else if (frame.type === 'done' && frame.stats?.replay_error) {
        pending.get(frame.session_id)?.shift();
      } else if (frame.type === 'cancel_stage') {
        stopAcks.push({ seq: frame.seq ?? null, stage: frame.stage });
      }
    },
    summary: () => ({ socket, attaches, completionCount: completions.length, completions, stopAckCount: stopAcks.length, stopAcks }),
  };
}

export function watchChatWire(page: Page) {
  const receipts: ReturnType<typeof chatWireReceipt>[] = [];
  page.on('websocket', socket => {
    if (new URL(socket.url()).pathname !== '/api/v1/chat/ws') return;
    const receipt = chatWireReceipt(receipts.length + 1);
    receipts.push(receipt);
    socket.on('framesent', ({ payload }) => {
      const parsed = WsFrame.safeParse(JSON.parse(payload.toString()));
      if (parsed.success) receipt.sent(parsed.data);
    });
    socket.on('framereceived', ({ payload }) => {
      const parsed = WsFrame.safeParse(JSON.parse(payload.toString()));
      if (parsed.success) receipt.received(parsed.data);
    });
  });
  return () => receipts.map(receipt => receipt.summary());
}
