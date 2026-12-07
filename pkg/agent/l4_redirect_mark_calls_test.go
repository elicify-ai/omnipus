package agent

import "context"

// Signature adapters only. The RED payload has the same test bodies with the
// pre-id versions of these four calls; no production compatibility code is added.
func l4OrderMark(te *TaskExecutor, sid string) uint64        { return te.markRedirectStop(sid) }
func l4OrderEnd(te *TaskExecutor, sid string, id uint64)     { te.endRedirectStop(sid, id) }
func l4OrderRevived(te *TaskExecutor, sid string, id uint64) { te.redirectRevived(sid, id) }
func l4OrderContext(ctx context.Context, id uint64) context.Context {
	return withRedirectMarkID(ctx, id)
}
