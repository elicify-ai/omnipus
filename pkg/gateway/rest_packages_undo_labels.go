package gateway

import (
	"cmp"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// captureLabels takes names before the inverse. The completed import supplies
// the names it used; an older journal can still use a live workspace or agent
// name. A missing name never turns a target ID into a display name.
func (u *packageUndoRun) captureLabels() {
	u.labels = make(map[string]gen.PackageItemRow)
	res, found, resultErr := completedPackageResult(u.j)
	if resultErr != nil {
		logsafeWarn("packages: read the completed item names for undo", "staging_id", u.id, "error", resultErr)
		u.warnings = append(u.warnings, packageWarning{
			Code: omnpkg.WarnResultUnavailable, Message: "Some imported names could not be loaded. The list shows the item kind when a name is unavailable.",
		})
	}
	if found && res.Items != nil {
		for _, row := range *res.Items {
			row.Name = cmp.Or(derefStr(row.FinalName), derefStr(row.TargetName), row.Name)
			u.labels[row.Ref] = row
		}
	}
	for _, it := range u.j.Items {
		if it.Kind != omnpkg.ElementTypeWorkspace || u.labels[it.Ref].Name != "" {
			continue
		}
		if ws, err := readWorkspaceFile(u.a.homePath, it.Target); err == nil {
			u.labels[it.Ref] = gen.PackageItemRow{Name: ws.Name}
		}
	}
	bases := agentBaselines(u.j)
	store := agentstore.New(u.a.homePath)
	for _, id := range u.j.IDs() {
		base := bases[id]
		base.NewID = id
		ref := (&packageUndoAgent{base: base}).ref()
		row := u.labels[ref]
		row.Name = cmp.Or(base.Name, row.Name)
		if row.Name == "" {
			if agent, err := store.Get(id); err == nil {
				row.Name = agent.Name
			}
		}
		u.labels[ref] = row
	}
}

// undoDisplayRow describes a logical kind item without changing the automatic
// rollback's preview-based row builder or the metadata used by an inverse.
func (u *packageUndoRun) undoDisplayRow(it omnpkg.JournalItem) gen.PackageItemRow {
	known := u.labels[it.Ref]
	name, label, noun := known.Name, known.KindLabel, "Item"
	if k, ok := omnpkg.KindOf(it.Kind); ok {
		info := k.Info()
		label = cmp.Or(info.LabelMany, label)
		if info.LabelOne != "" {
			noun = strings.ToUpper(info.LabelOne[:1]) + info.LabelOne[1:]
		}
	}
	if owner := u.labels[it.Owner].Name; owner != "" {
		switch it.Kind {
		case omnpkg.ElementTypeAgentMemory, omnpkg.ElementTypeWorkFiles:
			name = noun + " of " + owner
		}
	}
	return packageUndoneItemRow(it, omnpkg.ItemRow{Name: cmp.Or(name, noun), KindLabel: cmp.Or(label, noun)})
}
