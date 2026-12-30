package omnpkg

// catalog.go — the engine side of GET /api/v1/packages/catalog (epic #1094
// landing 1, base S15 and 2.1, I32; CA ruling 209): the fixed scope, kind and
// option lists next to the kinds, the agent rows, and BuildCatalog, which the
// gateway maps onto the generated PackageCatalog. The agent kind's own
// Catalog stays empty (kind_agent.go) so the landed export path's closure
// and capture do not change; the agent rows come from customAgents, the one
// rule the Everything selection also uses (ruling 194: built-in agents are
// never listed).

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// IncludeChatHistory is the include option the catalog lists as never
// available in this version (base 2.1: chat_history is an always-unavailable
// option). No selection accepts it.
const IncludeChatHistory = "chat_history"

// Catalog is what this install can export (base 2.1): the scopes, every
// registered kind, the items that can be chosen and the Include options.
// Names and plain text only.
type Catalog struct {
	Scopes  []CatalogScope
	Kinds   []CatalogKind
	Items   []CatalogItem
	Options []CatalogOption
}

// CatalogScope is one export scope (PackageCatalog.scopes[]).
type CatalogScope struct {
	Scope             string
	Label             string
	Available         bool
	UnavailableReason string
	DefaultTypes      []string // include options the scope ticks by default
}

// CatalogKind is one kind (PackageCatalog.kinds[]).
type CatalogKind struct {
	Kind              string
	LabelOne          string
	LabelMany         string
	Available         bool
	UnavailableReason string
	RootEligible      bool
	IncludeOption     string // owned kinds: the option that controls them
}

// CatalogOption is one Include option (PackageCatalog.options[]).
type CatalogOption struct {
	Type              string
	Label             string
	Description       string
	Available         bool
	UnavailableReason string
	OwnerKinds        []string
	DefaultOn         bool
}

// catalogScopes are the export scopes in display order (CA ruling 209 CQ2).
// Everything ticks EverythingDefaultTypes (founder Q130), the one server
// value; the other scopes tick none.
var catalogScopes = []CatalogScope{
	{Scope: ScopeAgents, Label: "Agents", Available: true},
	{Scope: ScopePick, Label: "Pick items", Available: true},
	{Scope: ScopeWorkspace, Label: "A workspace", Available: true},
	{Scope: ScopeEverything, Label: "Everything", Available: true},
}

// catalogOptionTexts are the Include options in display order with their
// texts (CA ruling 209 CQ2). Owner kinds come from the registered kinds whose
// IncludeOption names the option; chat_history is never available.
var catalogOptionTexts = []CatalogOption{
	{Type: IncludeMemory, Label: "Memory", Description: "What the chosen agents and workspaces remember."},
	{Type: IncludeKnowledge, Label: "Knowledge", Description: "The knowledge bases of the chosen workspaces."},
	{Type: IncludeFiles, Label: "Work files", Description: "The files in the work folders of the chosen workspaces."},
	{
		Type: IncludeChatHistory, Label: "Chat history", Description: "Past chats with the chosen agents.",
		UnavailableReason: "Chat history comes in a later version.", OwnerKinds: []string{ElementTypeAgent},
	},
}

// agentExcludeEffect is what happens on the other install when an agent is
// left out (r3 I12; CA ruling 209 CQ5), in the voice of the other rows.
const agentExcludeEffect = "The agent is not included; a workspace that has it on its team arrives without it."

// customAgents are the agents of the running config that an export may
// take: every listed agent with an ID that the Host does not count as built
// in (IsCoreAgent: shipped, subagent-tier, system, locked, core or system
// type; ruling 194), in config order. The Everything selection and the
// catalog both use it.
func customAgents(h Host) []config.AgentConfig {
	cfg := h.RunningConfig()
	if cfg == nil {
		return nil
	}
	var out []config.AgentConfig
	for _, a := range cfg.Agents.List {
		if a.ID != "" && !h.IsCoreAgent(a.ID) {
			out = append(out, a)
		}
	}
	return out
}

// agentUnlistedReasons are the plain reasons of an agent the export refuses,
// by refusal code.
var agentUnlistedReasons = map[string]string{
	CodeAgentPromptMissing:     "This agent has no prompt. Add one to export it.",
	CodeElementNotCreatable:    "This agent has no description. Add one to export it.",
	CodeAgentFileUnreadable:    "A file of this agent could not be read. Its prompt and instructions must be ordinary files of at most 1 MB.",
	CodeCoreAgentNotExportable: "Built-in agents can't be exported.",
}

// agentUnlistedReason is the plain reason for the refusal err of an agent.
// It never carries the error's own text (a path or stored text).
func agentUnlistedReason(err error) string {
	var pe *PackageError
	if errors.As(err, &pe) {
		if s, ok := agentUnlistedReasons[pe.Code]; ok {
			return s
		}
	}
	return "The settings of this agent could not be read, so it can't be exported now."
}

// catalogAgents are the agent rows of the catalog (CA ruling 209 CQ1): every
// custom agent, sorted by folded name then ID, with its agent kind and the
// refs every registered kind's Dependencies names for it (skills, MCP
// servers). An agent the export would refuse (collectAgentFiles, the export's
// own check) is listed as not exportable with a plain reason and without
// refs. A failed Dependencies call of any other agent fails the catalog.
func catalogAgents(h Host) ([]CatalogItem, error) {
	agents := customAgents(h)
	out := make([]CatalogItem, 0, len(agents))
	kinds := Kinds()
	for _, a := range agents {
		ref := ElementRef{Type: ElementTypeAgent, ID: a.ID}
		requires := []string{}
		name := strings.TrimSpace(a.Name)
		if name == "" {
			name = a.ID
		}
		if _, err := collectAgentFiles(h, a.ID); err != nil {
			out = append(out, CatalogItem{
				Ref: refText(ref), Kind: ElementTypeAgent, ID: a.ID, Name: name,
				Reason: agentUnlistedReason(err), AgentKind: agentRowKind(a), Requires: requires,
				ExcludeEffect: agentExcludeEffect,
			})
			continue
		}
		seen := map[string]bool{}
		for _, k := range kinds {
			deps, err := k.Dependencies(h, []ElementRef{ref})
			if err != nil {
				return nil, fmt.Errorf("omnpkg: catalog: %s dependencies of agent %s: %w", k.Info().Type, a.ID, err)
			}
			for _, d := range deps {
				s := refText(d)
				if d == ref || seen[s] {
					continue
				}
				seen[s] = true
				requires = append(requires, s)
			}
		}
		out = append(out, CatalogItem{
			Ref: refText(ref), Kind: ElementTypeAgent, ID: a.ID, Name: name,
			Exportable: true, AgentKind: agentRowKind(a), Requires: requires,
			ExcludeEffect: agentExcludeEffect,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// BuildCatalog is the catalog of this install (base S15): the scopes, every
// registered kind in Kinds() order (all available in this build), the agent
// rows first and then each kind's Catalog rows in kind order, and the
// Include options. Any failure fails the whole catalog, never a partial list
// (CA ruling 209 CQ3). It writes nothing.
func BuildCatalog(h Host) (Catalog, error) {
	if h == nil {
		return Catalog{}, fmt.Errorf("omnpkg: catalog: no host")
	}
	var c Catalog
	for _, s := range catalogScopes {
		if s.Scope == ScopeEverything {
			s.DefaultTypes = append([]string(nil), EverythingDefaultTypes...)
		}
		c.Scopes = append(c.Scopes, s)
	}
	ownerKinds := map[string][]string{}
	kinds := Kinds()
	for _, k := range kinds {
		info := k.Info()
		c.Kinds = append(c.Kinds, CatalogKind{
			Kind: info.Type, LabelOne: info.LabelOne, LabelMany: info.LabelMany, Available: true,
			RootEligible: len(info.OwnerTypes) == 0, IncludeOption: info.IncludeOption,
		})
		if info.IncludeOption != "" {
			for _, o := range info.OwnerTypes {
				if !containsEnd(ownerKinds[info.IncludeOption], o) {
					ownerKinds[info.IncludeOption] = append(ownerKinds[info.IncludeOption], o)
				}
			}
		}
	}
	agents, err := catalogAgents(h)
	if err != nil {
		return Catalog{}, err
	}
	c.Items = append(c.Items, agents...)
	for _, k := range kinds {
		items, err := k.Catalog(h)
		if err != nil {
			return Catalog{}, fmt.Errorf("omnpkg: catalog: %s: %w", k.Info().Type, err)
		}
		for _, it := range items {
			if it.Requires == nil {
				it.Requires = []string{}
			}
			c.Items = append(c.Items, it)
		}
	}
	for _, o := range catalogOptionTexts {
		if o.Type != IncludeChatHistory {
			o.OwnerKinds = ownerKinds[o.Type]
			o.Available = len(o.OwnerKinds) > 0
			if !o.Available {
				o.UnavailableReason = "Nothing in this version uses this option."
			}
		}
		o.OwnerKinds = append([]string{}, o.OwnerKinds...)
		c.Options = append(c.Options, o)
	}
	return c, nil
}
