package omnpkg

// kind_memory.go — the memory kind, export side (epic #1094 landing 1, slice
// B5, spec-b5-memory.md "The memory kind", D5-1, B5-01 to B5-11, B5-25,
// B5-26). One kind for the private room of an agent and the shared room of
// a workspace (CA Q-B6-2 A). Writer: BE2. The import side (Plan, Write,
// Publish, Undo, Present, CleanOwned, Changed) is kind_memory_import.go,
// written by BE5 only.
//
// Interface step: the type, Info, the D5-1 path builders and the name
// patterns are final. Owned and Collect are in kind_memory_collect.go
// (writer: BE5), Check in kind_memory_check.go (writer: BE6). The kind is
// registered (init, below) only now that all three are built, because a
// registered kind answering not_built would refuse every review and export
// that ticks Memory.

import (
	"path"
	"regexp"
	"strings"
	"time"
)

// memoryPrefix is the package prefix of every memory file (D5-1): one
// prefix for both owner types, so one per-file cap row and no overlap with
// omnipus/agents/ or omnipus/workspaces/.
const memoryPrefix = "omnipus/memory/"

// memorySchema is the highest memory element schema read (B5-10).
const memorySchema = 1

// Folder names inside a memory room (M1, M1b). Only these three are memory
// (B5-03); .index/ and counters.jsonl are never opened.
const (
	memoryRoomDir    = ".omnipus"      // the room under the owner's home
	memoryNotesDir   = "memories"      // notes, both owners
	memoryRetrosDir  = "retros"        // retrospectives, agent owner only
	memoryCarryDir   = "carry-forward" // end-of-chat summaries, workspace owner only
	memoryRetroDate  = "2006-01-02"    // a retrospective folder is a calendar date
	memoryNoteSuffix = ".md"
)

// Name patterns of B5-04. Every name also passes SafeFileName.
var (
	memoryNoteName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}\.md$`)
	memoryRetroName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,199}_retro\.md$`)
)

// memoryPart is one of the three memory file sorts of a room.
type memoryPart int

const (
	memoryPartNote    memoryPart = iota + 1 // memories/<id>.md
	memoryPartRetro                         // retros/<YYYY-MM-DD>/<name>_retro.md (agent)
	memoryPartSummary                       // carry-forward/<agent id>.md (workspace)
)

type memoryKind struct{}

var (
	_ ItemKind      = memoryKind{}
	_ OwnedCleaner  = memoryKind{}
	_ ChangeChecker = memoryKind{}
)

// The kind registers once Owned, Collect and Check are built (base S3,
// B6W-01). Its Order is OrderAgentMemory: after its owner kinds (agents are
// the landed path; workspace is OrderWorkspace), so the owners' targets are
// known when it plans (S3, I36).
func init() { RegisterKind(memoryKind{}) }

func (memoryKind) Info() KindInfo {
	return KindInfo{
		Type:          ElementTypeAgentMemory,
		Schema:        memorySchema,
		Prefix:        memoryPrefix,
		MaxFileBytes:  CapMemoryFileBytes,
		OwnerTypes:    []string{ElementTypeAgent, ElementTypeWorkspace},
		Order:         OrderAgentMemory,
		WritePhase:    PhaseAgentsPending,
		PublishPhase:  PhaseAgentsPending,
		LabelOne:      "memory",
		LabelMany:     "Memory",
		IncludeOption: IncludeMemory,
		ClaimsLeftOut: []string{ElementTypeAgentMemory},
	}
}

// memoryOwnerDir is the bundle folder of an owner's memory (D5-1):
// omnipus/memory/<owner type>/<owner source id>/.
func memoryOwnerDir(owner ElementRef) string {
	return memoryPrefix + owner.Type + "/" + owner.ID + "/"
}

// memoryPackagePath is the package path of room-relative path rel (for
// example "memories/n1.md") of owner's memory.
func memoryPackagePath(owner ElementRef, rel string) string {
	return memoryOwnerDir(owner) + rel
}

// memoryRoomPath splits a package path into its owner and room-relative
// path. ok is false for a path outside omnipus/memory/<agent|workspace>/<id>/.
func memoryRoomPath(pkgPath string) (owner ElementRef, rel string, ok bool) {
	rest, found := strings.CutPrefix(pkgPath, memoryPrefix)
	if !found {
		return ElementRef{}, "", false
	}
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) != 3 || parts[1] == "" || parts[2] == "" {
		return ElementRef{}, "", false
	}
	if parts[0] != ElementTypeAgent && parts[0] != ElementTypeWorkspace {
		return ElementRef{}, "", false
	}
	return ElementRef{Type: parts[0], ID: parts[1]}, parts[2], true
}

// memoryPartOf classifies a room-relative path of an owner of ownerType by
// the D5-1 layout and the B5-04 patterns: notes for both owners,
// retrospectives for agents, summaries for workspaces. ok is false for
// anything else (B5-10: outside the memory layout; B5-04: wrong_format).
func memoryPartOf(ownerType, rel string) (part memoryPart, ok bool) {
	segs := strings.Split(rel, "/")
	for _, s := range segs {
		if good, _ := SafeFileName(s); !good {
			return 0, false
		}
	}
	switch {
	case len(segs) == 2 && segs[0] == memoryNotesDir:
		return memoryPartNote, memoryNoteName.MatchString(segs[1])
	case len(segs) == 3 && segs[0] == memoryRetrosDir && ownerType == ElementTypeAgent:
		if _, err := time.Parse(memoryRetroDate, segs[1]); err != nil {
			return 0, false
		}
		return memoryPartRetro, memoryRetroName.MatchString(segs[2])
	case len(segs) == 2 && segs[0] == memoryCarryDir && ownerType == ElementTypeWorkspace:
		id, found := strings.CutSuffix(segs[1], memoryNoteSuffix)
		return memoryPartSummary, found && id != ""
	}
	return 0, false
}

// memoryNoteID is the id a note's front matter must carry: its file name
// without .md (B5-04).
func memoryNoteID(rel string) string {
	return strings.TrimSuffix(path.Base(rel), memoryNoteSuffix)
}

// memorySummaryAgent is the agent id a summary is about: its file name
// without .md (M1b; B5-15 renames it to the new or target agent id).
func memorySummaryAgent(rel string) string {
	return strings.TrimSuffix(path.Base(rel), memoryNoteSuffix)
}

// memoryRef is the owned ref of owner's memory, agent_memory:<owner ref>
// (B5-01).
func memoryRef(owner ElementRef) ElementRef {
	return ElementRef{Type: ElementTypeAgentMemory, ID: refText(owner)}
}

// The names and the plain "could not be read" reasons of a memory row.
const (
	memoryAgentName         = "Agent memory"
	memoryWorkspaceName     = "Shared memory"
	memoryAgentUnlisted     = "The memory of this agent could not be read, so it can't be exported now."
	memoryWorkspaceUnlisted = "The shared memory of this workspace could not be read, so it can't be exported now."
)

// Catalog lists one row per exportable agent and per workspace that has
// memory, owned by it; an owner without memory has no row. A workspace whose
// only memory is end-of-chat summaries of built-in agents has a row marked
// EverythingOnly: the same rule as the file's (fullBackupSummaryAgents), so
// the overview of a full backup shows what the file will hold. A built-in agent's
// memory is listed by the agent's name, because its owner is not in the
// catalog: only a full backup takes it along. Memory that
// cannot be read, or that is only reached through a link, marks its own row
// with a plain reason and never fails the kind. It looks at
// names and sizes only and opens no memory file (surveyMemory).
func (memoryKind) Catalog(h Host) ([]CatalogItem, error) {
	workspaces, err := listWorkspacesForExport(h)
	if err != nil {
		return nil, err
	}
	agents := customAgents(h)
	exportable := make(map[string]bool, len(agents))
	for _, a := range agents {
		exportable[a.ID] = true
	}
	// inFullBackup adds the built-in agents whose summaries a full backup
	// takes along to the agents that travel.
	inFullBackup := fullBackupSummaryAgents(h, nil)
	for id := range exportable {
		inFullBackup[id] = true
	}
	var out []CatalogItem
	add := func(owner ElementRef, name, unlisted string) {
		found, size, err := surveyMemory(h, owner, exportable)
		everythingOnly := false
		if err == nil && !found && owner.Type == ElementTypeWorkspace {
			found, size, err = surveyMemory(h, owner, inFullBackup)
			everythingOnly = err == nil && found
		}
		if err == nil && !found {
			return
		}
		ref := memoryRef(owner)
		item := CatalogItem{
			Ref: refText(ref), Kind: ref.Type, ID: ref.ID, Name: name,
			Exportable: err == nil, Owner: refText(owner), Bytes: size, EverythingOnly: everythingOnly,
		}
		if err != nil {
			item.Reason = unlisted
		}
		out = append(out, item)
	}
	for _, a := range agents {
		add(ElementRef{Type: ElementTypeAgent, ID: a.ID}, memoryAgentName, memoryAgentUnlisted)
	}
	for _, owner := range exportableBuiltIns(h) {
		name, _ := builtInMemoryName(owner)
		add(owner, builtInMemoryLabel(name), memoryAgentUnlisted)
	}
	for _, w := range workspaces {
		add(ElementRef{Type: ElementTypeWorkspace, ID: w.ID}, memoryWorkspaceName, memoryWorkspaceUnlisted)
	}
	return out, nil
}

func (memoryKind) Dependencies(Host, []ElementRef) ([]ElementRef, error) { return nil, nil }
