package notifications

import (
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
)

// Wire projects a stored entry onto the generated contract type (§7.1).
// schedule_id and the routing-only fields stay internal.
func (n Notification) Wire() gen.Notification {
	g := gen.Notification{
		Id:          n.ID,
		Type:        n.Type,
		Category:    n.Category,
		Title:       n.Title,
		Severity:    n.Severity,
		Read:        n.Read,
		CreatedAtMs: n.CreatedAtMs,
		Revision:    n.Revision,
		Body:        optString(n.Body),
		WorkspaceId: optString(n.WorkspaceID),
		AgentId:     optString(n.AgentID),
	}
	if g.Category == "" {
		g.Category = categoryOf(n.Type)
	}
	if n.UpdatedAtMs != 0 {
		v := n.UpdatedAtMs
		g.UpdatedAtMs = &v
	}
	if n.ResolvedAtMs != 0 {
		v := n.ResolvedAtMs
		g.ResolvedAtMs = &v
	}
	g.ProviderId = optString(n.ProviderID)
	g.Provider = optString(n.Provider)
	if n.AffectedChatCount > 0 {
		v := n.AffectedChatCount
		g.AffectedChatCount = &v
	}
	for _, c := range n.Causes {
		g.Causes = append(g.Causes, struct {
			Provider string `json:"provider"`
			Reason   string `json:"reason"`
		}{Provider: c.Provider, Reason: c.Reason})
	}
	if n.CausesOmitted > 0 {
		v := n.CausesOmitted
		g.CausesOmitted = &v
	}
	if t := n.Target; t != nil {
		g.Target = gen.NotificationTarget{
			Screen:       t.Screen,
			WorkspaceId:  optString(t.WorkspaceID),
			SessionId:    optString(t.SessionID),
			TaskId:       optString(t.TaskID),
			RunId:        optString(t.RunID),
			PlanId:       optString(t.PlanID),
			AgentId:      optString(t.AgentID),
			RootPath:     optString(t.RootPath),
			CollectionId: optString(t.CollectionID),
			ProviderId:   optString(t.ProviderID),
		}
	}
	return g
}

func optString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
