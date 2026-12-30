package omnpkg

// builtin_memory.go — the memories of built-in agents in a full backup
// (export-memory-and-full-backup-spec FR-16 to FR-22). The agents themselves
// never travel, so such a memory is the one element whose owner may be
// missing from the file. Which agents that is, is decided here and nowhere
// else: the built-in agents format 4 knows. Whether an install writes such a
// memory into a backup is a second question, asked of that install
// (exportableBuiltIns).

import (
	"strconv"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// Warning codes of a built-in agent's memory on import.
const (
	// WarnBuiltInMemoryNew: left out because the mode is Add as new.
	WarnBuiltInMemoryNew = "builtin_memory_not_in_new"
	// WarnBuiltInMemoryMissing: left out because the agent isn't here.
	WarnBuiltInMemoryMissing = "builtin_memory_agent_missing"
	// WarnBuiltInMemoryAdded: the preview's line before Import (FR-21).
	WarnBuiltInMemoryAdded = "builtin_memory_added"
)

// builtInMemoryAgents are the built-in agents whose memory format 4 may carry
// without the agent, by ID, with the name they ship under. The list is part
// of the format: a file written today must read the same on a later build,
// whatever that build ships switched on, so it does not follow the defaults
// of the build that reads. A new built-in agent with a memory is added here;
// the judging agents, which have none, never are.
var builtInMemoryAgents = map[string]string{
	"mia":        "Mia",
	"jim":        "Jim",
	"omnipus":    "Omnipus",
	"worker":     "General Purpose",
	"planner":    "Planner",
	"researcher": "Researcher",
}

// builtInMemoryName is the shipped name of owner when owner is a built-in
// agent whose memory a file may carry without the agent.
func builtInMemoryName(owner ElementRef) (string, bool) {
	if owner.Type != ElementTypeAgent {
		return "", false
	}
	name, ok := builtInMemoryAgents[owner.ID]
	return name, ok
}

// builtInMemoryLabel names the memory of the built-in agent called name.
func builtInMemoryLabel(name string) string { return "Memory of " + name }

// exportableBuiltIns are the built-in agents of this install whose memory a
// full backup takes along: known to the format, built in here, and memory on
// here.
func exportableBuiltIns(h Host) []ElementRef {
	cfg := h.RunningConfig()
	if cfg == nil {
		return nil
	}
	var out []ElementRef
	for i := range cfg.Agents.List {
		a := &cfg.Agents.List[i]
		ref := ElementRef{Type: ElementTypeAgent, ID: a.ID}
		if _, ok := builtInMemoryName(ref); ok && a.MemoryEnabledEffective() && h.IsCoreAgent(a.ID) {
			out = append(out, ref)
		}
	}
	return out
}

// builtInHere reports whether the built-in agent id is on this install: the
// check the import's Write repeats before it adds anything.
func builtInHere(h Host, id string) (bool, error) {
	if !h.IsCoreAgent(id) {
		return false, nil
	}
	return memoryOwnerMatched(h, ElementTypeAgent, id)
}

// mayMissOwner reports whether a file of the given format may carry el
// although el's owner is not in it: format 4, a memory, and the owner is a
// built-in agent that has one. Any other missing owner is refused.
func mayMissOwner(format int, el ManifestElement) bool {
	if format < FormatVersionBuiltInMemory || el.Type != ElementTypeAgentMemory {
		return false
	}
	owner, ok := splitOwnerRef(el.Owner)
	if !ok {
		return false
	}
	_, builtIn := builtInMemoryName(owner)
	return builtIn
}

// mayMissSummaryAgent is mayMissOwner for an end-of-chat summary of agent id
// in a workspace's memory.
func mayMissSummaryAgent(format int, id string) bool {
	if format < FormatVersionBuiltInMemory {
		return false
	}
	_, builtIn := builtInMemoryName(ElementRef{Type: ElementTypeAgent, ID: id})
	return builtIn
}

// builtInMemoryAlone lists what el holds of built-in agents that are not in
// the file (inFile is the file's refs): the owner's name when el is such an
// agent's own memory, or the names of the agents whose end-of-chat summaries
// el, a workspace's memory, holds.
func builtInMemoryAlone(el ManifestElement, files []string, inFile map[string]bool) (owner string, summaries []string) {
	own, ok := splitOwnerRef(el.Owner)
	if !ok || el.Type != ElementTypeAgentMemory {
		return "", nil
	}
	if name, builtIn := builtInMemoryName(own); builtIn && !inFile[refText(own)] {
		return name, nil
	}
	for _, f := range files {
		id, ok := summaryAgentOf(own, f)
		if !ok {
			continue
		}
		agent := ElementRef{Type: ElementTypeAgent, ID: id}
		if name, builtIn := builtInMemoryName(agent); builtIn && !inFile[refText(agent)] {
			summaries = append(summaries, name)
		}
	}
	return "", summaries
}

// needsBuiltInMemoryFormat reports whether elements hold a memory or summary
// of a built-in agent without the agent, which only format 4 may carry.
func needsBuiltInMemoryFormat(elements []BundleElement) bool {
	inFile := make(map[string]bool, len(elements))
	for _, be := range elements {
		inFile[elementRef(be.Element)] = true
	}
	for _, be := range elements {
		files := make([]string, 0, len(be.Files))
		for _, f := range be.Files {
			files = append(files, f.Path)
		}
		if owner, summaries := builtInMemoryAlone(be.Element, files, inFile); owner != "" || len(summaries) > 0 {
			return true
		}
	}
	return false
}

// summaryAgentOf is the agent the end-of-chat summary at package path pkg of
// owner's memory is about; false for any other file.
func summaryAgentOf(owner ElementRef, pkg string) (string, bool) {
	fileOwner, rel, ok := memoryRoomPath(pkg)
	if !ok || fileOwner != owner {
		return "", false
	}
	if part, ok := memoryPartOf(owner.Type, rel); !ok || part != memoryPartSummary {
		return "", false
	}
	return memorySummaryAgent(rel), true
}

// BuiltInMemoryItemName is the name a person reads for journal item it when
// it is the memory of a built-in agent here.
func BuiltInMemoryItemName(it JournalItem) (string, bool) {
	if it.Kind != ElementTypeAgentMemory {
		return "", false
	}
	return builtInMemoryRowName(it.Owner, it.Target)
}

// builtInMemoryRowName is "Memory of <name>" for the memory of ownerRef that
// goes into target, when that is the built-in agent itself. A file can carry
// an agent of its own with a built-in agent's ID: that one gets a new ID, and
// its memory keeps the plain name.
func builtInMemoryRowName(ownerRef, target string) (string, bool) {
	owner, ok := splitOwnerRef(ownerRef)
	if !ok || target != owner.ID {
		return "", false
	}
	name, ok := builtInMemoryName(owner)
	if !ok {
		return "", false
	}
	return builtInMemoryLabel(name), true
}

// builtInMemoryAsNew reports whether mode leaves the memories of built-in
// agents out: Add as new never changes an agent that is here.
func builtInMemoryAsNew(mode string) bool {
	return mode != ItemActionReplace && mode != ItemActionMerge
}

// Whether a built-in agent the file does not carry is on this install.
const (
	builtInIsHere = iota
	builtInIsMissing
	builtInUnknown
)

// builtInStays reports whether what a file holds of the built-in agent id,
// which the file does not carry, is left out, and whether the agent is on
// this install. An agent that is not here is the reason in every mode: with
// Add as new too, since another mode would not add its memory either. With
// Add as new the memory is left out whatever the answer, so a check that
// fails does not stop the import: the line says that it could not be
// checked (builtInUnknown). In the other modes the failure ends the plan.
func builtInStays(h Host, id string, asNew bool) (out bool, state int, err error) {
	here, hereErr := builtInHere(h, id)
	switch {
	case hereErr != nil && asNew:
		// The person reads that the check failed; the cause is for whoever
		// looks after the install.
		logger.WarnCF("omnpkg", "could not check whether a built-in agent is on this install; its memory is left out with Add as new",
			map[string]any{"agent_id": id, "error": hereErr.Error()})
		return true, builtInUnknown, nil
	case hereErr != nil:
		return false, builtInUnknown, hereErr
	case !here:
		return true, builtInIsMissing, nil
	}
	return asNew, builtInIsHere, nil
}

// builtInMemoryStays is the line for the memory of the built-in agent
// called name that is left out, by what builtInStays found.
func builtInMemoryStays(ref, name string, state int) Warning {
	if state == builtInUnknown {
		return builtInMemoryNotChecked(ref, name)
	}
	return builtInMemoryLeftOut(ref, name, state == builtInIsHere)
}

// builtInSummariesStay are the lines for the end-of-chat summaries left out
// of the shared memory of workspace, one per reason: the mode (asNew), agents
// that are not here (missing), and agents that could not be checked.
func builtInSummariesStay(ref, workspace string, asNew, missing, unchecked []string) []Warning {
	var ws []Warning
	if len(asNew) > 0 {
		ws = append(ws, builtInSummariesLeftOut(ref, workspace, asNew, true))
	}
	if len(missing) > 0 {
		ws = append(ws, builtInSummariesLeftOut(ref, workspace, missing, false))
	}
	if len(unchecked) > 0 {
		ws = append(ws, builtInSummariesNotChecked(ref, workspace, unchecked))
	}
	return ws
}

// BuiltInMemoryNewWarnings are the lines that name what an import with Add
// as new leaves out of m because it belongs to a built-in agent. The first
// preview of a file shows them before a mode is chosen. Each agent gets the
// check and the words of the plan that follows (builtInStays): not on this
// install, not checked, or left out by the mode.
func BuiltInMemoryNewWarnings(h Host, m *Manifest) []Warning {
	if m == nil {
		return nil
	}
	inFile := make(map[string]bool, len(m.Elements))
	for _, el := range m.Elements {
		inFile[elementRef(el)] = true
	}
	var out []Warning
	for _, el := range m.Elements {
		own, ok := splitOwnerRef(el.Owner)
		if !ok || el.Type != ElementTypeAgentMemory {
			continue
		}
		owner, _ := builtInMemoryAlone(el, el.Files, inFile)
		if owner != "" {
			// Add as new: the check never fails the preview.
			_, state, _ := builtInStays(h, own.ID, true)
			out = append(out, builtInMemoryStays(elementRef(el), owner, state))
			continue
		}
		var asNew, missing, unchecked []string
		for _, f := range el.Files {
			id, isSummary := summaryAgentOf(own, f)
			if !isSummary {
				continue
			}
			agent := ElementRef{Type: ElementTypeAgent, ID: id}
			name, builtIn := builtInMemoryName(agent)
			if !builtIn || inFile[refText(agent)] {
				continue
			}
			switch _, state, _ := builtInStays(h, id, true); state {
			case builtInIsHere:
				asNew = append(asNew, name)
			case builtInIsMissing:
				missing = append(missing, name)
			default:
				unchecked = append(unchecked, name)
			}
		}
		out = append(out, builtInSummariesStay(elementRef(el), el.Name, asNew, missing, unchecked)...)
	}
	return out
}

// builtInMemoryLeftOut names the built-in agent's memory an import leaves
// out and why: Add as new, or the agent isn't on this install.
func builtInMemoryLeftOut(ref, name string, asNew bool) Warning {
	if asNew {
		return Warning{Code: WarnBuiltInMemoryNew, Ref: ref,
			Message: builtInMemoryLabel(name) + " is left out with Add as new. Use Replace or Merge to add these notes."}
	}
	return Warning{Code: WarnBuiltInMemoryMissing, Ref: ref,
		Message: builtInMemoryLabel(name) + " is left out because " + name + " isn't on this install."}
}

// builtInNotChecked is the second sentence of an Add as new line when
// Omnipus could not find out whether the agents who are on this install:
// the notes are left out by the mode either way, and the person learns that
// another mode may not add them.
func builtInNotChecked(who string, several bool) string {
	if several {
		return "Omnipus could not check whether " + who + " are on this install, so Replace or Merge may leave them out too."
	}
	return "Omnipus could not check whether " + who + " is on this install, so Replace or Merge may leave this out too."
}

// builtInMemoryNotChecked is builtInMemoryLeftOut for Add as new when the
// check for the agent called name failed.
func builtInMemoryNotChecked(ref, name string) Warning {
	return Warning{Code: WarnBuiltInMemoryNew, Ref: ref,
		Message: builtInMemoryLabel(name) + " is left out with Add as new. " + builtInNotChecked(name, false)}
}

// builtInSummariesNotChecked is builtInSummariesLeftOut for Add as new when
// the check for the agents names failed.
func builtInSummariesNotChecked(ref, workspace string, names []string) Warning {
	return Warning{Code: WarnBuiltInMemoryNew, Ref: ref,
		Message: summariesLeftOut(workspace, names) + " with Add as new. " + builtInNotChecked(joinNames(names), len(names) > 1)}
}

// summariesLeftOut starts the line about the end-of-chat summaries of the
// built-in agents names in the shared memory of workspace.
func summariesLeftOut(workspace string, names []string) string {
	what := "The end-of-chat summaries of " + joinNames(names)
	if workspace = shownName(workspace); workspace != "" {
		what += " in " + workspace
	}
	return what + " are left out"
}

// builtInSummariesLeftOut is builtInMemoryLeftOut for the end-of-chat
// summaries of the built-in agents names in the shared memory of workspace.
func builtInSummariesLeftOut(ref, workspace string, names []string, asNew bool) Warning {
	who := joinNames(names)
	what := summariesLeftOut(workspace, names)
	switch {
	case asNew:
		return Warning{Code: WarnBuiltInMemoryNew, Ref: ref, Message: what + " with Add as new. Use Replace or Merge to add them."}
	case len(names) == 1:
		return Warning{Code: WarnBuiltInMemoryMissing, Ref: ref, Message: what + " because " + who + " isn't on this install."}
	}
	return Warning{Code: WarnBuiltInMemoryMissing, Ref: ref, Message: what + " because these agents aren't on this install."}
}

// builtInMemoryAddedWarning is the line before Import (FR-21): how much goes
// into whose memory, and to import only a file one trusts. notes and retros
// are what is added, without what is here already.
func builtInMemoryAddedWarning(ref, name string, notes, retros int) Warning {
	var what string
	switch {
	case notes == 0 && retros == 0:
		what = "Nothing is added to " + name + "'s memory: these notes are already here."
	case notes == 1 && retros == 0:
		what = "1 note is added to " + name + "'s memory."
	case retros == 0:
		what = strconv.Itoa(notes) + " notes are added to " + name + "'s memory."
	default:
		what = "Added to " + name + "'s memory: " +
			memoryCountsText(map[string]int{"notes": notes, "retrospectives": retros}) + "."
	}
	return Warning{Code: WarnBuiltInMemoryAdded, Ref: ref, Message: what + " Import only files you trust."}
}

// builtInSummaryAddedWarning is builtInMemoryAddedWarning for one end-of-chat
// summary: whose it is, in which workspace of the file, and to import only a
// file one trusts.
func builtInSummaryAddedWarning(ref, name, workspace string) Warning {
	what := "An end-of-chat summary of " + name
	if workspace = shownName(workspace); workspace != "" {
		what += " in " + workspace
	}
	return Warning{Code: WarnBuiltInMemoryAdded, Ref: ref, Message: what + " is added. Import only files you trust."}
}

// shownName is a name from a file as a sentence shows it: without spaces
// around it and no longer than an agent name may be.
func shownName(name string) string {
	name = strings.TrimSpace(name)
	if len([]rune(name)) > MaxAgentNameLen {
		return strings.TrimSpace(truncateRunes(name, MaxAgentNameLen)) + "…"
	}
	return name
}

// BuiltInMemoryOnlyRefusal answers an import that would add nothing because
// all the file holds are memories of built-in agents, which ws say are left
// out; nil when ws name no such memory. It repeats the lines of ws, so the
// refusal says for each agent what the preview said: that another mode adds
// the memory, or that the agent isn't here.
func BuiltInMemoryOnlyRefusal(ws []Warning) *PackageError {
	lines := make([]string, 0, len(ws))
	start := "nothing would be added. "
	for _, w := range ws {
		switch w.Code {
		case WarnBuiltInMemoryNew:
			start = "with Add as new nothing would be added. This file holds only memories of built-in agents. "
		case WarnBuiltInMemoryMissing:
		default:
			continue
		}
		lines = append(lines, w.Message)
	}
	if len(lines) == 0 {
		return nil
	}
	return newErr(CodeNoSupportedElement, "reason", start+strings.Join(lines, " "))
}

// joinNames is "Mia", "Mia and Jim" or "Mia, Jim and Omnipus".
func joinNames(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	last := len(names) - 1
	return strings.Join(names[:last], ", ") + " and " + names[last]
}
