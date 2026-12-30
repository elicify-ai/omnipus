package agentstore

// Exact before-image and restore of an agent's three stored files, and the
// additive assignment write of an agent Merge (#1094 B8: spec B8R-08c,
// B8R-12a, DB8-5; CA ruling 145 items 3 and 4).
//
// None of these runs bindingMutate: the bytes written are exactly the bytes
// read (RestoreExact) or the stored record plus only the added names
// (AddAssignments). agentstore must not import omnpkg, so the person-Undo
// guard crosses as the beforeWrite callback of RestoreExact.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/entity"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/skills"
)

// RawFile is one stored file exactly as read: Present tells an absent file
// from a present empty one (an absent and an empty AGENT.md give the same
// revision, so the revision alone cannot restore either).
type RawFile struct {
	Present bool
	Bytes   []byte
}

// RawState is the exact before-image of an agent: the entity record, SOUL.md
// and AGENT.md bytes with their presence, and the revision covering them (the
// same value ReadState reports).
type RawState struct {
	Entity, Soul, AgentMD RawFile
	Revision              string
}

// rawFileNames are the RestoreExact file names, in publication order (CA
// ruling 145 item 4).
const (
	rawFileEntity  = "entity"
	rawFileSoul    = "soul"
	rawFileAgentMD = "agent_md"
)

func readRawOptional(path, what string) (RawFile, error) {
	b, err := readOptional(path, what)
	if err != nil || b == nil {
		return RawFile{}, err
	}
	return RawFile{Present: true, Bytes: b}, nil
}

// readRawStateFiles reads the three files of id once, with presence. The
// entity must exist and parse as the record of exactly id (the rule of
// readStateFiles); the revision is revisionFor over the bytes read.
func readRawStateFiles(entityPath, soulPath, id string) (RawState, *config.AgentConfig, error) {
	entityBytes, err := os.ReadFile(entityPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return RawState{}, nil, entity.ErrNotFound
		}
		return RawState{}, nil, fmt.Errorf("agentstore: read entity: %w", err)
	}
	var agent config.AgentConfig
	if err = json.Unmarshal(entityBytes, &agent); err != nil {
		return RawState{}, nil, fmt.Errorf("agentstore: parse entity: %w", err)
	}
	if exactErr := confirmExactAgentID(entityPath, id, agent.ID); exactErr != nil {
		return RawState{}, nil, exactErr
	}
	soul, err := readRawOptional(soulPath, "soul")
	if err != nil {
		return RawState{}, nil, err
	}
	agentMD, err := readRawOptional(agentMDPathBeside(soulPath), "AGENT.md")
	if err != nil {
		return RawState{}, nil, err
	}
	return RawState{
		Entity:   RawFile{Present: true, Bytes: entityBytes},
		Soul:     soul,
		AgentMD:  agentMD,
		Revision: revisionFor(entityBytes, soul.Bytes, agentMD.Bytes),
	}, &agent, nil
}

// ReadRaw returns id's exact before-image under the entity lock (B8R-12a).
func (s *Store) ReadRaw(id string) (RawState, error) {
	if err := ValidateAgentID(id); err != nil {
		return RawState{}, err
	}
	var raw RawState
	err := s.inner.WithLock(id, func(entityPath string) error {
		var readErr error
		raw, _, readErr = readRawStateFiles(entityPath, s.soulPath(id), id)
		return readErr
	})
	if err != nil {
		return RawState{}, fmt.Errorf("agentstore: read raw %q: %w", id, err)
	}
	return raw, nil
}

func sameRawFile(a, b RawFile) bool {
	return a.Present == b.Present && bytes.Equal(a.Bytes, b.Bytes)
}

// rawTarget is one file RestoreExact may write: its name, path, the image
// bytes and the staged copy once staged.
type rawTarget struct {
	field, path, staged string
	want                RawFile
}

func (t *rawTarget) live(raw RawState) RawFile {
	switch t.field {
	case rawFileEntity:
		return raw.Entity
	case rawFileSoul:
		return raw.Soul
	default:
		return raw.AgentMD
	}
}

// validateRestoreImage refuses an image RestoreExact cannot write back: an
// absent or unparseable entity, or a record of another id. ReadRaw never
// returns such an image.
func validateRestoreImage(id string, img RawState) error {
	if len(img.Soul.Bytes) > maxAgentTextBytes || len(img.AgentMD.Bytes) > maxAgentTextBytes {
		return fspolicy.ErrConfinedTooLarge
	}
	if !img.Entity.Present {
		return fmt.Errorf("agentstore: restore image of %q has no entity record", id)
	}
	var agent config.AgentConfig
	if err := json.Unmarshal(img.Entity.Bytes, &agent); err != nil {
		return fmt.Errorf("agentstore: restore image of %q: parse entity: %w", id, err)
	}
	if agent.ID != "" && agent.ID != id {
		return fmt.Errorf("agentstore: restore image of %q holds the record of %q", id, agent.ID)
	}
	return nil
}

// RestoreExact writes img back as it was read (B8R-12a): each file present in
// the image gets exactly its bytes, a file absent in the image is removed. It
// runs under the skills lock then the entity lock, checks expectedRevision
// first (a stale revision writes nothing and calls no guard), and never runs
// bindingMutate, so stale or missing skill grants come back as stored.
//
// Files are published in the order entity, SOUL.md, AGENT.md; a file that
// already equals the image is skipped. beforeWrite, when non-nil, is called
// in the same lock hold before each file is published, with the file name
// ("entity", "soul" or "agent_md") and the live raw state read under the lock
// at that moment (so it sees the files this call already restored). A
// non-nil error stops before that file: nothing further is written and the
// result names what was saved (ChangedFields) and what was not (NotSaved).
// A nil beforeWrite is the automatic undo (no check against later edits).
func (s *Store) RestoreExact(id, expectedRevision string, img RawState,
	beforeWrite func(file string, live RawState) error,
) (result MutationResult, err error) {
	result.PersistenceStatus = PersistenceNone
	result.ActivationStatus = ActivationNotAttempted
	if validateErr := ValidateAgentID(id); validateErr != nil {
		return result, validateErr
	}
	if validateErr := ValidateRevision(expectedRevision); validateErr != nil {
		return result, validateErr
	}
	if validateErr := validateRestoreImage(id, img); validateErr != nil {
		return result, validateErr
	}
	var restored *config.AgentConfig
	err = s.withSkillsLock(func() error {
		return s.inner.WithLock(id, func(entityPath string) error {
			soulPath := s.soulPath(id)
			live, _, readErr := readRawStateFiles(entityPath, soulPath, id)
			if readErr != nil {
				return readErr
			}
			if live.Revision != expectedRevision {
				return fmt.Errorf("%w: expected %s, current %s", ErrRevisionConflict, expectedRevision, live.Revision)
			}
			result.Revision = live.Revision
			all := []*rawTarget{
				{field: rawFileEntity, path: entityPath, want: img.Entity},
				{field: rawFileSoul, path: soulPath, want: img.Soul},
				{field: rawFileAgentMD, path: agentMDPathBeside(soulPath), want: img.AgentMD},
			}
			var pending []*rawTarget
			for _, t := range all {
				if !sameRawFile(t.live(live), t.want) {
					pending = append(pending, t)
				}
			}
			publishErr := s.publishRaw(entityPath, soulPath, id, live, pending, beforeWrite, &result)
			if publishErr != nil {
				return publishErr
			}
			actual, agent, actualErr := readRawStateFiles(entityPath, soulPath, id)
			if actualErr != nil {
				result.PersistenceStatus = PersistencePartial
				result.ErrorStage = "verify"
				return actualErr
			}
			result.PersistenceStatus = PersistenceComplete
			result.Revision = actual.Revision
			restored = agent
			if s.notifier != nil && len(result.ChangedFields) > 0 {
				s.notifier.AgentUpserted(id, restored)
			}
			return nil
		})
	})
	if err != nil {
		result.Message = err.Error()
		return result, fmt.Errorf("agentstore: restore exact %q: %w", id, err)
	}
	return result, nil
}

// publishRaw stages every present file of pending, then for each file in
// order runs beforeWrite on the live state and publishes it (rename, or
// removal for a file absent in the image). A stage failure publishes nothing;
// a later failure is partial when an earlier file was already published.
func (s *Store) publishRaw(entityPath, soulPath, id string, live RawState, pending []*rawTarget,
	beforeWrite func(string, RawState) error, result *MutationResult,
) error {
	defer func() {
		for _, t := range pending {
			if t.staged != "" {
				_ = os.Remove(t.staged)
			}
		}
	}()
	stop := func(i int, stage string, err error) error {
		result.PersistenceStatus = PersistenceNone
		if len(result.ChangedFields) > 0 {
			result.PersistenceStatus = PersistencePartial
		}
		result.ErrorStage = stage
		for _, t := range pending[i:] {
			result.NotSaved = append(result.NotSaved, t.field)
		}
		if result.PersistenceStatus == PersistencePartial {
			if actual, _, actualErr := readRawStateFiles(entityPath, soulPath, id); actualErr == nil {
				result.Revision = actual.Revision
			}
		}
		return err
	}
	for i, t := range pending {
		if !t.want.Present {
			continue
		}
		staged, err := s.stageFile(t.path, t.want.Bytes, 0o600)
		if err != nil {
			return stop(i, "stage_"+t.field, err)
		}
		t.staged = staged
	}
	for i, t := range pending {
		if i > 0 {
			current, _, readErr := readRawStateFiles(entityPath, soulPath, id)
			if readErr != nil {
				return stop(i, "read_"+t.field, readErr)
			}
			live = current
			if sameRawFile(t.live(live), t.want) {
				continue
			}
		}
		if beforeWrite != nil {
			if guardErr := beforeWrite(t.field, live); guardErr != nil {
				return stop(i, "before_write_"+t.field, guardErr)
			}
		}
		if t.want.Present {
			if err := s.replaceFile(t.staged, t.path); err != nil {
				return stop(i, "replace_"+t.field, err)
			}
			t.staged = ""
		} else if err := s.removeFile(t.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return stop(i, "remove_"+t.field, err)
		}
		result.ChangedFields = append(result.ChangedFields, t.field)
	}
	return nil
}

// AddAssignments is the agent Merge write (B8R-08c, S-03b): under the entity
// lock, after the revision check, it appends to the stored record only the
// skill names (keys of skills) and MCP server ids (mcp) the agent does not
// hold yet, binds a grant only for each added skill whose generation is
// non-empty (skills is key → generation, the shape of AddSkillBindings), and
// leaves every other stored member and every existing grant (stale or missing
// ones included) exactly as stored, without bindingMutate. When nothing is
// missing nothing is written. The result is typed like MutateStateWithAgentMD.
func (s *Store) AddAssignments(id, expectedRevision string, skillsToAdd map[string]string, mcp []string) (result MutationResult, err error) {
	result.PersistenceStatus = PersistenceNone
	result.ActivationStatus = ActivationNotAttempted
	if validateErr := ValidateAgentID(id); validateErr != nil {
		return result, validateErr
	}
	if validateErr := ValidateRevision(expectedRevision); validateErr != nil {
		return result, validateErr
	}
	var updated *config.AgentConfig
	err = s.inner.WithLock(id, func(entityPath string) error {
		soulPath := s.soulPath(id)
		live, agent, readErr := readRawStateFiles(entityPath, soulPath, id)
		if readErr != nil {
			return readErr
		}
		if live.Revision != expectedRevision {
			return fmt.Errorf("%w: expected %s, current %s", ErrRevisionConflict, expectedRevision, live.Revision)
		}
		result.Revision = live.Revision
		newEntity, changed, buildErr := appendAssignments(live.Entity.Bytes, agent, skillsToAdd, mcp)
		if buildErr != nil {
			return buildErr
		}
		if !changed {
			result.PersistenceStatus = PersistenceComplete
			return nil
		}
		files := []*stagedFile{{field: rawFileEntity, path: entityPath, data: newEntity}}
		if publishErr := s.publishStaged(entityPath, id, files, &result); publishErr != nil {
			return publishErr
		}
		actual, actualAgent, actualErr := readRawStateFiles(entityPath, soulPath, id)
		if actualErr != nil {
			result.PersistenceStatus = PersistencePartial
			result.ErrorStage = "verify"
			return actualErr
		}
		result.PersistenceStatus = PersistenceComplete
		result.Revision = actual.Revision
		updated = actualAgent
		if s.notifier != nil {
			s.notifier.AgentUpserted(id, updated)
		}
		return nil
	})
	if err != nil {
		result.Message = err.Error()
		return result, fmt.Errorf("agentstore: add assignments %q: %w", id, err)
	}
	return result, nil
}

// appendAssignments returns the stored record with only the missing skill
// names, their grants and the missing MCP server ids appended. It edits the
// raw JSON members skills, skill_grants and tools.mcp.servers; every other
// member keeps its stored value. changed is false when nothing is missing.
func appendAssignments(stored []byte, agent *config.AgentConfig, skillsToAdd map[string]string, mcp []string) ([]byte, bool, error) {
	keys := make([]string, 0, len(skillsToAdd))
	for key := range skillsToAdd {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	addSkills := make([]string, 0, len(keys))
	addGrants := map[string]string{}
	seenSkill := map[string]bool{}
	for _, key := range keys {
		k := skills.SkillKey(key)
		if k == "" || seenSkill[k] || holdsSkill(agent, key) {
			continue
		}
		seenSkill[k] = true
		addSkills = append(addSkills, key)
		if gen := skillsToAdd[key]; gen != "" {
			addGrants[k] = gen
		}
	}
	held := map[string]bool{}
	if agent.Tools != nil {
		for _, b := range agent.Tools.MCP.Servers {
			held[b.ID] = true
		}
	}
	addMCP := make([]string, 0, len(mcp))
	for _, name := range mcp {
		if name == "" || held[name] {
			continue
		}
		held[name] = true
		addMCP = append(addMCP, name)
	}
	if len(addSkills) == 0 && len(addMCP) == 0 {
		return nil, false, nil
	}
	var rec map[string]json.RawMessage
	if err := json.Unmarshal(stored, &rec); err != nil {
		return nil, false, fmt.Errorf("agentstore: stored record is not a JSON object: %w", err)
	}
	if rec == nil {
		return nil, false, errors.New("agentstore: stored record is not a JSON object")
	}
	if len(addSkills) > 0 {
		if err := appendRawList(rec, "skills", toAnyList(addSkills)); err != nil {
			return nil, false, err
		}
		if len(addGrants) > 0 {
			if err := mergeRawObject(rec, "skill_grants", addGrants); err != nil {
				return nil, false, err
			}
		}
	}
	if len(addMCP) > 0 {
		if err := appendRawMCP(rec, addMCP); err != nil {
			return nil, false, err
		}
	}
	out, encodeErr := json.MarshalIndent(rec, "", "  ")
	if encodeErr != nil {
		return nil, false, fmt.Errorf("agentstore: encode record: %w", encodeErr)
	}
	var check config.AgentConfig
	if parseErr := json.Unmarshal(out, &check); parseErr != nil {
		return nil, false, fmt.Errorf("agentstore: appended record does not parse: %w", parseErr)
	}
	return out, true, nil
}

func toAnyList(names []string) []any {
	out := make([]any, 0, len(names))
	for _, n := range names {
		out = append(out, n)
	}
	return out
}

func isRawNull(raw json.RawMessage) bool {
	return len(raw) == 0 || string(raw) == "null"
}

// appendRawList appends items to the JSON array member key of rec (created
// when absent or null); the existing elements keep their stored values.
func appendRawList(rec map[string]json.RawMessage, key string, items []any) error {
	var list []json.RawMessage
	if raw, ok := rec[key]; ok && !isRawNull(raw) {
		if err := json.Unmarshal(raw, &list); err != nil {
			return fmt.Errorf("agentstore: stored %s is not a JSON array: %w", key, err)
		}
	}
	for _, item := range items {
		b, err := json.Marshal(item)
		if err != nil {
			return fmt.Errorf("agentstore: encode %s entry: %w", key, err)
		}
		list = append(list, b)
	}
	b, err := json.Marshal(list)
	if err != nil {
		return fmt.Errorf("agentstore: encode %s: %w", key, err)
	}
	rec[key] = b
	return nil
}

// mergeRawObject adds entries to the JSON object member key of rec (created
// when absent or null); existing entries keep their stored values.
func mergeRawObject(rec map[string]json.RawMessage, key string, add map[string]string) error {
	obj := map[string]json.RawMessage{}
	if raw, ok := rec[key]; ok && !isRawNull(raw) {
		if err := json.Unmarshal(raw, &obj); err != nil {
			return fmt.Errorf("agentstore: stored %s is not a JSON object: %w", key, err)
		}
	}
	for k, v := range add {
		if _, exists := obj[k]; exists {
			continue
		}
		b, err := json.Marshal(v)
		if err != nil {
			return fmt.Errorf("agentstore: encode %s entry: %w", key, err)
		}
		obj[k] = b
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return fmt.Errorf("agentstore: encode %s: %w", key, err)
	}
	rec[key] = b
	return nil
}

// rawObjectMember decodes the JSON object member key of rec (empty when
// absent or null).
func rawObjectMember(rec map[string]json.RawMessage, key string) (map[string]json.RawMessage, error) {
	obj := map[string]json.RawMessage{}
	if raw, ok := rec[key]; ok && !isRawNull(raw) {
		if err := json.Unmarshal(raw, &obj); err != nil {
			return nil, fmt.Errorf("agentstore: stored %s is not a JSON object: %w", key, err)
		}
	}
	return obj, nil
}

// appendRawMCP appends {"id": name} bindings to tools.mcp.servers.
func appendRawMCP(rec map[string]json.RawMessage, names []string) error {
	tools, err := rawObjectMember(rec, "tools")
	if err != nil {
		return err
	}
	mcpObj, err := rawObjectMember(tools, "mcp")
	if err != nil {
		return fmt.Errorf("agentstore: tools: %w", err)
	}
	items := make([]any, 0, len(names))
	for _, n := range names {
		items = append(items, map[string]string{"id": n})
	}
	if err := appendRawList(mcpObj, "servers", items); err != nil {
		return err
	}
	for _, step := range []struct {
		parent map[string]json.RawMessage
		key    string
		value  map[string]json.RawMessage
	}{{tools, "mcp", mcpObj}, {rec, "tools", tools}} {
		b, err := json.Marshal(step.value)
		if err != nil {
			return fmt.Errorf("agentstore: encode %s: %w", step.key, err)
		}
		step.parent[step.key] = b
	}
	return nil
}
