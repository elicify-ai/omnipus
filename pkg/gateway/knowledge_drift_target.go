package gateway

import (
	"log/slog"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/notifications"
)

// knowledgeDriftHolder is one place a drifting collection is open: the
// workspace and the collection root relative to that workspace's work tree.
type knowledgeDriftHolder struct {
	workspaceID string
	rootPath    string
}

// DriftHolders returns the (workspace_id, root_path) pairs of every mount that
// holds the collection at collectionRoot (notifications spec §7.6,
// "Knowledge-drift mapping"), in (workspace_id, mount name) order. A mount is
// keyed by its name, a single path segment in the work tree, which is its
// root_path. A work-tree collection is keyed by its own resolved root; its
// root_path is that root relative to the workspace's resolved work tree ("."
// for the work tree itself). A work-tree holder whose relative path cannot be
// derived inside the work tree is left out rather than guessed.
func (kl *KnowledgeLifecycle) DriftHolders(collectionRoot string) []knowledgeDriftHolder {
	if kl == nil {
		return nil
	}
	realRoot, err := knowledge.ResolveCollectionRoot(collectionRoot)
	if err != nil {
		realRoot = filepath.Clean(collectionRoot)
	}
	kl.mu.Lock()
	c, ok := kl.byRoot[realRoot]
	var keys []knowledgeMountKey
	if ok {
		keys = make([]knowledgeMountKey, 0, len(c.holders))
		for k := range c.holders {
			keys = append(keys, k)
		}
	}
	kl.mu.Unlock()
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].workspaceID != keys[j].workspaceID {
			return keys[i].workspaceID < keys[j].workspaceID
		}
		return keys[i].name < keys[j].name
	})
	out := make([]knowledgeDriftHolder, 0, len(keys))
	for _, k := range keys {
		if !filepath.IsAbs(k.name) {
			out = append(out, knowledgeDriftHolder{workspaceID: k.workspaceID, rootPath: k.name})
			continue
		}
		workDir := kl.resolvedWorkDir(k.workspaceID)
		if workDir == "" {
			continue
		}
		rel, rerr := filepath.Rel(workDir, k.name)
		if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			continue
		}
		out = append(out, knowledgeDriftHolder{workspaceID: k.workspaceID, rootPath: filepath.ToSlash(rel)})
	}
	return out
}

// liveKnowledgeLifecycles is every lifecycle not yet stopped. The drift
// notifier receives only a knowledge.DriftReport, whose identity is its
// resolved collection root; this set is how it finds the mount registry that
// holds that root without guessing (§7.6). Roots are resolved real paths, so
// two lifecycles never hold the same root in practice; the first holder wins.
var liveKnowledgeLifecycles = struct {
	mu  sync.Mutex
	set map[*KnowledgeLifecycle]struct{}
}{set: make(map[*KnowledgeLifecycle]struct{})}

func trackLiveKnowledgeLifecycle(kl *KnowledgeLifecycle, live bool) {
	liveKnowledgeLifecycles.mu.Lock()
	defer liveKnowledgeLifecycles.mu.Unlock()
	if live {
		liveKnowledgeLifecycles.set[kl] = struct{}{}
		return
	}
	delete(liveKnowledgeLifecycles.set, kl)
}

// knowledgeDriftTarget builds the knowledge_base target of a drift report from
// the mount holders (§7.6): the first holder in (workspace_id, mount name)
// order and the collection's collection_id. ok is false when no live
// lifecycle holds the root, or the collection id cannot be derived.
func knowledgeDriftTarget(root string) (notifications.Target, bool) {
	liveKnowledgeLifecycles.mu.Lock()
	all := make([]*KnowledgeLifecycle, 0, len(liveKnowledgeLifecycles.set))
	for kl := range liveKnowledgeLifecycles.set {
		all = append(all, kl)
	}
	liveKnowledgeLifecycles.mu.Unlock()
	for _, kl := range all {
		holders := kl.DriftHolders(root)
		if len(holders) == 0 {
			continue
		}
		id, err := kl.CollectionIDFor(root)
		if err != nil || id == "" {
			slog.Error("knowledge: drift collection id could not be derived", "collection", root, "error", err)
			return notifications.Target{}, false
		}
		return notifications.Target{
			Screen:       notifications.ScreenKnowledgeBase,
			WorkspaceID:  holders[0].workspaceID,
			RootPath:     holders[0].rootPath,
			CollectionID: id,
		}, true
	}
	return notifications.Target{}, false
}
