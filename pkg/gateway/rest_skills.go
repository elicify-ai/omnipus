// rest_skills.go: Installed skills and the skill marketplace

package gateway

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/elicify-ai/omnipus/pkg/utils"
)

// --- Skills ---

var readListedSkillRevision = func(root, id string) (string, error) {
	return skills.NewSkillWriter(root).SkillRevision(id)
}

// publishRESTSkill, when set, replaces the install publication (a test seam
// for response rendering). Nil in production: publication goes through
// skills.ApplyChange (publishInstall).
var publishRESTSkill func(root, name, stagedDir, expectedRevision string) (skills.PublishOutcome, error)

// HandleSkills handles GET /api/v1/skills and POST sub-paths (search, install).
func (a *restAPI) HandleSkills(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSuffix(r.URL.Path, "/")
	sub := strings.TrimPrefix(path, "/api/v1/skills")
	sub = strings.TrimPrefix(sub, "/")

	switch {
	case r.Method == http.MethodGet && sub == "":
		a.listSkills(w)
	case r.Method == http.MethodGet && sub == "marketplace":
		a.skillMarketplaceStatus(w)
	case r.Method == http.MethodGet && sub == "search":
		a.searchSkills(w, r)
	case r.Method == http.MethodPost && (sub == "install" || sub == "install/review"):
		a.installSkill(w, r)
	case (r.Method == http.MethodGet || r.Method == http.MethodDelete) && strings.HasPrefix(sub, "install/review/") &&
		strings.Count(sub, "/") == 2:
		a.handleInstallReview(w, r, strings.TrimPrefix(sub, "install/review/"))
	case r.Method == http.MethodPost && strings.HasSuffix(sub, "/trust-approval") && strings.Count(sub, "/") == 1:
		a.approveSkillVersion(w, r, strings.TrimSuffix(sub, "/trust-approval"))
	case r.Method == http.MethodPut && strings.HasSuffix(sub, "/category") && strings.Count(sub, "/") == 1:
		a.setSkillCategory(w, r, strings.TrimSuffix(sub, "/category"))
	case r.Method == http.MethodPost && strings.HasSuffix(sub, "/copy") && strings.Count(sub, "/") == 1:
		a.HandleSkillCopy(w, r)
	case r.Method == http.MethodDelete && sub != "":
		a.deleteSkill(w, r, sub)
	default:
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (a *restAPI) listSkills(w http.ResponseWriter) {
	if err := a.reconcileSkillKeys(); err != nil {
		jsonServerFailure(w, http.StatusInternalServerError, "could not update the skill permissions", err)
		return
	}
	jsonOK(w, a.skillInventory())
}

// skillInventory is the GET /skills listing: every installed skill with its
// wire fields.
func (a *restAPI) skillInventory() []gen.Skill {
	// Per-skill metadata (name, source, description, author, version) sourced from
	// the default agent's skills loader — the single source of truth for installed
	// skills (same loader that feeds GetStartupInfo's aggregate summary).
	detailed := a.agentLoop.ListSkillsDetailed()
	result := make([]gen.Skill, 0, len(detailed))
	// One read of the audit files answers for every skill of this request.
	// Without an audit logger (nil) the map is empty.
	lastInvoked := a.auditor.LastInvokedBySkill()
	for _, s := range detailed {
		// The skill's stable identifier is its slug (ID = directory name). The
		// display Name is the human-readable label (e.g. "Daily Briefing"). They
		// are kept separate so renaming the display label never changes the ID
		// used by DELETE, activation, or built-in detection.
		id := s.ID
		if id == "" {
			id = s.Name // defensive: older loaders may not populate ID
		}
		name := s.Name
		if name == "" {
			name = id
		}
		// A skill is "built-in" (system) when it ships embedded in the binary —
		// identified by its slug (ID), not the display name. DefaultSkillNames()
		// returns slugs. The embedded defaults are seeded into the global skills
		// dir on first boot, so the loader reports their source as "global"; we
		// override that here so they surface as system skills.
		isBuiltin := s.Source == "builtin" || isSystemSkill(id)

		skill := gen.Skill{
			Id:       id,
			Name:     name,
			Status:   gen.SkillStatusActive,
			Verified: isBuiltin, // built-in skills are Omnipus-team-verified.
		}
		// FR-063 (#1570): one unreadable skill is listed as "Cannot load"
		// with its reason; it never fails the whole list.
		revision, revisionErr := readListedSkillRevision(filepath.Dir(filepath.Dir(s.Path)), id)
		if revisionErr != nil {
			logsafeWarn("rest: compute skill revision", "skill", id, "error", revisionErr)
			markSkillUnloadable(&skill, revisionErr)
		} else {
			skill.Revision = revision
		}
		if !isBuiltin && revisionErr == nil {
			local, localErr := readListedSkillLocalChanges(filepath.Dir(filepath.Dir(s.Path)), id)
			if localErr != nil {
				logsafeWarn("rest: compute skill local changes", "skill", id, "error", localErr)
				markSkillUnloadable(&skill, localErr)
			} else {
				skill.HasLocalChanges = local
			}
		}

		if revisionErr == nil {
			a.fillSkillRecords(&skill, filepath.Dir(filepath.Dir(s.Path)), isBuiltin)
		} else {
			skill.Category = gen.SkillCategory(skills.CategoryUncategorised)
		}
		// C-14 "Page warning" (ruling spec-gaps-1): the size of the skill's
		// Full block, with the turn's estimator, whatever its level. Absent
		// when the skill cannot be read.
		if skill.LoadError == nil {
			if body, ok := skills.LoadSkillFile(skills.ResolvedSkill{Path: s.Path, Shelf: skills.SkillShelf(s.Source)}); ok {
				tokens := agent.FullSkillBlockTokens(s.ID, body)
				skill.FullTokens = &tokens
			}
		}

		// Version: SKILL.md frontmatter when present, else a neutral default.
		if s.Version != "" {
			skill.Version = s.Version
		} else {
			skill.Version = "0.0.0"
		}

		// Description (optional wire field): omit when empty.
		if s.Description != "" {
			desc := s.Description
			skill.Description = &desc
		}

		// Author (optional): built-ins are authored by Omnipus; otherwise use the
		// frontmatter author if present, omitting the field when absent.
		switch {
		case isBuiltin:
			author := "Omnipus"
			skill.Author = &author
		case s.Author != "":
			author := s.Author
			skill.Author = &author
		}

		// Source (optional): map the loader source onto the wire enum. Embedded
		// defaults report "builtin" regardless of the dir they were seeded into.
		effectiveSource := s.Source
		if isBuiltin {
			effectiveSource = "builtin"
		}
		if src, ok := skillSourceToWire(effectiveSource); ok {
			skill.Source = &src
		}

		// ArgumentHint (optional): surface the SKILL.md frontmatter argument-hint
		// in the wire response so the composer palette and ghost-text can use it
		// (FR-006/FR-014/R3). Omit when the skill declares no hint.
		if s.ArgumentHint != "" {
			hint := s.ArgumentHint
			skill.ArgumentHint = &hint
		}

		// LastInvoked (optional, ADR-072 D3.1): the most recent time this skill
		// was requested by name through the Skill tool's load path, sourced from
		// the real audit trail (pkg/audit.Logger.LastInvokedBySkill — both
		// "loaded" and "denied" load outcomes count, matching that function's
		// own documented contract). a.auditor is nil only in unit-test fixtures
		// that construct restAPI without an audit logger; the map has no entry when
		// the skill has never been invoked by name or no audit history exists,
		// in which case the field is correctly left unset rather than guessed.
		if invokedAt, found := lastInvoked[id]; found {
			skill.LastInvoked = &invokedAt
		}

		result = append(result, skill)
	}
	return result
}

// skillSourceToWire maps a skills-loader source string onto the generated
// SkillSource wire enum. Returns ok=false for unrecognized values so the caller
// can leave the optional field unset rather than emit an invalid enum.
func skillSourceToWire(source string) (gen.SkillSource, bool) {
	switch source {
	case "builtin":
		return gen.SkillSourceBuiltin, true
	case "global":
		return gen.SkillSourceGlobal, true
	case "workspace":
		return gen.SkillSourceWorkspace, true
	default:
		return "", false
	}
}

// skillSource returns the loader source ("builtin"/"global"/"workspace") for the
// skill addressed by id (the slug = directory name), or "" when the skill is not
// found. Used to enforce the built-in deletion guard (built-ins cannot be
// removed). The DELETE route param is the skill's Id (slug), so matching is keyed
// on the slug — never the human-readable display name.
func (a *restAPI) skillSource(id string) string {
	// Embedded defaults are system skills regardless of which dir they were
	// seeded into (the loader reports them as "global"). DefaultSkillNames()
	// returns slugs, so this check is keyed on the slug.
	if isSystemSkill(id) {
		return "builtin"
	}
	for _, s := range a.agentLoop.ListSkillsDetailed() {
		skillID := s.ID
		if skillID == "" {
			skillID = s.Name
		}
		if skillID == id {
			return s.Source
		}
	}
	return ""
}

// systemSkillNames is the set of embedded default skill names (the "built-in"
// system skills shipped inside the binary). They are seeded into the global
// skills dir on first boot, so they must be identified by NAME — not by the
// loader's directory-derived source — to be surfaced as built-in and protected
// from deletion.
var systemSkillNames = func() map[string]struct{} {
	names := skills.DefaultSkillNames()
	m := make(map[string]struct{}, len(names))
	for _, n := range names {
		m[n] = struct{}{}
	}
	return m
}()

// isSystemSkill reports whether name is one of the embedded default skills.
func isSystemSkill(name string) bool {
	_, ok := systemSkillNames[name]
	return ok
}

// installedSkillIDs returns the set of skill IDs currently known to the agent
// loop (same source as GET /api/v1/skills). An empty map is returned when no
// skills are installed, which lets the validation below produce a proper 400
// ("unknown skill id") rather than silently accepting any string.
func (a *restAPI) installedSkillIDs() map[string]struct{} {
	// Read the skills directories directly. This used to go through
	// GetStartupInfo, which sourced them from the DEFAULT AGENT's context
	// builder — so when no default agent existed the set came back empty, and
	// validateSkillIDs is documented to skip validation entirely on an empty
	// set. Unknown skill ids were then accepted, through three layers of
	// indirection, with nothing logged. Skills are install-wide; no agent is
	// needed to enumerate them.
	workspace := a.homePath
	if cfg := a.agentLoop.GetConfig(); cfg != nil && strings.TrimSpace(cfg.Agents.Defaults.Home) != "" {
		workspace = cfg.Agents.Defaults.Home
	}
	names := agent.InstalledSkillIDs(workspace)
	result := make(map[string]struct{}, len(names))
	for _, n := range names {
		result[n] = struct{}{}
	}
	return result
}

// validateSkillIDs returns an error string (for a 400 response) if any of the
// supplied skill IDs are not present in the installed-skills registry.
// Returns "" when all IDs are valid or when no skills are installed at all
// (to avoid false rejections in environments where the skills directory hasn't
// been populated yet — the agent loop's runtime filter is the final gate).
func (a *restAPI) validateSkillIDs(ids []string) string {
	return a.validateSkillIDsWith(ids, nil)
}

// validateSkillIDsWith is validateSkillIDs that also accepts the slugs in
// pending: skills a package import installs before it creates the agent
// (agentCreateInput.ImportSkills). A nil pending is validateSkillIDs.
func (a *restAPI) validateSkillIDsWith(ids []string, pending map[string]bool) string {
	if len(ids) == 0 {
		return ""
	}
	installed := a.installedSkillIDs()
	// Skip validation when the installed set is empty: the skills directory may
	// not exist yet (fresh install, test environment). Accept any id and let the
	// agent loop's skill filter gate unknown ids at runtime.
	if len(installed) == 0 {
		return ""
	}
	for _, id := range ids {
		if _, ok := installed[id]; !ok && !pending[id] {
			return fmt.Sprintf("unknown skill id: %q", id)
		}
	}
	return ""
}

// marketplaceEnabled reports whether at least one skill marketplace registry is
// enabled, read live from the current config. When false the search and
// slug-install endpoints refuse with 409 and the SPA hides its skill-browse UI.
// A marketplace is available when any entry in the unified Marketplaces list
// (FR-10.1) is enabled. ClawHub is enabled by default, so the default behavior
// is "on".
func (a *restAPI) marketplaceEnabled() bool {
	cfg := a.agentLoop.GetConfig()
	if cfg == nil {
		return false
	}
	for _, m := range cfg.Tools.Skills.Marketplaces {
		if m.Enabled {
			return true
		}
	}
	return false
}

// skillMarketplaceStatus handles GET /api/v1/skills/marketplace. It reports
// whether any skill marketplace registry is enabled so the SPA can gate its
// skill-browse UI (search / install-by-slug) on marketplace availability.
func (a *restAPI) skillMarketplaceStatus(w http.ResponseWriter) {
	cfg := a.agentLoop.GetConfig()

	status := gen.SkillMarketplaceStatus{}
	if cfg != nil {
		for _, m := range cfg.Tools.Skills.Marketplaces {
			name := m.Name
			if name == "" {
				name = m.Type
			}
			if m.Enabled {
				status.Enabled = true
			}
			status.Registries = append(status.Registries, struct {
				Enabled bool   `json:"enabled"`
				Name    string `json:"name"`
			}{Enabled: m.Enabled, Name: name})
		}
	}

	jsonOK(w, status)
}

// searchSkillsDefaultLimit / searchSkillsMaxLimit bound the number of marketplace
// results returned by GET /api/v1/skills/search.
const (
	searchSkillsDefaultLimit = 20
	searchSkillsMaxLimit     = 50
)

// searchSkills handles GET /api/v1/skills/search?q=<query>&limit=<n>. It queries
// the configured skill marketplace (ClawHub) and maps each registry hit onto the
// SkillSearchResult wire type. An empty query is a 400; a registry/transport
// failure is a 502 (not a 500) so the SPA can surface "registry unavailable".
func (a *restAPI) searchSkills(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		jsonErr(w, http.StatusBadRequest, "query parameter 'q' is required")
		return
	}

	limit := searchSkillsDefaultLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			jsonErr(w, http.StatusBadRequest, "limit must be a positive integer")
			return
		}
		limit = parsed
	}
	if limit > searchSkillsMaxLimit {
		limit = searchSkillsMaxLimit
	}

	if !a.marketplaceEnabled() {
		jsonErr(w, http.StatusConflict, "no skill marketplace is enabled")
		return
	}

	if a.skillRegistry == nil {
		logsafeWarn("rest: skill search requested but no registry configured")
		jsonErr(w, http.StatusBadGateway, "skill registry unavailable")
		return
	}

	results, err := a.skillRegistry.Search(r.Context(), q, limit)
	if err != nil {
		logsafeWarn("rest: skill search failed", "query", q, "error", err)
		jsonErr(w, http.StatusBadGateway, "skill registry unavailable")
		return
	}

	out := make([]gen.SkillSearchResult, 0, len(results))
	for _, res := range results {
		item := gen.SkillSearchResult{Slug: res.Slug}
		if res.DisplayName != "" {
			dn := res.DisplayName
			item.DisplayName = &dn
		}
		if res.Summary != "" {
			sm := res.Summary
			item.Summary = &sm
		}
		if res.Version != "" {
			v := res.Version
			item.Version = &v
		}
		if res.Score != 0 {
			score := res.Score
			item.Score = &score
		}
		if res.RegistryName != "" {
			rn := res.RegistryName
			item.RegistryName = &rn
		}
		if res.OwnerHandle != "" {
			oh := res.OwnerHandle
			item.OwnerHandle = &oh
		}
		out = append(out, item)
	}
	jsonOK(w, out)
}

// installSkill handles POST /api/v1/skills/install. It installs a skill from the
// ClawHub marketplace by its slug, optionally pinning a version. The slug is
// path-validated; the install is SSRF-safe (the registry's HTTP client honors
// the SSRF policy). On success it returns the freshly installed skill as it now
// appears in the local inventory.
func (a *restAPI) installSkill(w http.ResponseWriter, r *http.Request) {
	var req gen.SkillInstallRequest
	validateEnabled := a.agentLoop.GetConfig().Gateway.ValidateInbound
	if !decodeAndValidate(w, r, "SkillInstallRequest", &req, validateEnabled) {
		return
	}
	review := strings.HasSuffix(strings.TrimSuffix(r.URL.Path, "/"), "/install/review")
	if req.Category != nil && !skills.IsSkillCategory(string(*req.Category)) {
		jsonErr(w, http.StatusBadRequest, skills.UnknownCategoryError(string(*req.Category)).Error())
		return
	}
	ownerHandle := ""
	if req.OwnerHandle != nil {
		ownerHandle = strings.TrimSpace(*req.OwnerHandle)
	}
	// owner_handle names a catalog publisher: it goes only with a slug
	// (Chief Architect ruling, 6 Dec 2026 08:58Z, call 1).
	if ownerHandle != "" && req.UploadId != nil && strings.TrimSpace(*req.UploadId) != "" {
		jsonErr(w, http.StatusBadRequest, "owner_handle applies only to slug installs")
		return
	}
	// The handle travels to the catalog as a query value; the registry's
	// own identifier rule (utils.ValidateSkillIdentifier) applies here too,
	// so a refused handle is a 400, never a catalog or storage failure.
	if ownerHandle != "" && utils.ValidateSkillIdentifier(ownerHandle) != nil {
		jsonErr(w, http.StatusBadRequest, "invalid owner_handle")
		return
	}
	if !review && req.ReviewId != nil && strings.TrimSpace(*req.ReviewId) != "" {
		a.submitReviewedInstall(w, r, req, ownerHandle)
		return
	}
	slug := ""
	if req.Slug != nil {
		slug = strings.TrimSpace(*req.Slug)
	}
	uploadID := ""
	if req.UploadId != nil {
		uploadID = strings.TrimSpace(*req.UploadId)
	}
	if (slug == "") == (uploadID == "") {
		jsonErr(w, http.StatusBadRequest, "exactly one of slug or upload_id is required")
		return
	}
	// Path-traversal / identity guard: the slug becomes a directory name and
	// the prefix for a staged temporary directory. Use the strict canonical
	// slug allowlist, not merely the broader entity-ID denylist.
	if slug != "" && utils.ValidateSkillIdentifier(slug) != nil {
		jsonErr(w, http.StatusBadRequest, "invalid skill slug")
		return
	}
	if uploadID != "" && req.Version != nil {
		jsonErr(w, http.StatusBadRequest, "version applies only to slug installs")
		return
	}
	if ownerHandle != "" && slug == "" {
		jsonErr(w, http.StatusBadRequest, "owner_handle applies only to slug installs")
		return
	}
	if slug != "" && refuseBuiltinInstall(w, slug) {
		return
	}

	if slug != "" && !a.marketplaceEnabled() {
		jsonErr(w, http.StatusConflict, "no skill marketplace is enabled")
		return
	}

	if slug != "" && a.skillRegistry == nil {
		logsafeWarn("rest: skill install requested but no registry configured", "slug", slug)
		jsonErr(w, http.StatusBadGateway, "skill registry unavailable")
		return
	}

	version := ""
	if req.Version != nil {
		version = strings.TrimSpace(*req.Version)
	}

	skillsRoot := filepath.Join(a.homePath, "skills")
	stagingRoot := filepath.Join(skillsRoot, ".staging")
	var result *skills.InstallResult
	var stageDir string
	var err error
	if slug != "" {
		err = os.MkdirAll(stagingRoot, 0o755)
		if err == nil {
			const tempPrefix = "skill-install-"
			stageDir, err = os.MkdirTemp(stagingRoot, tempPrefix)
		}
		if err == nil {
			result, err = a.downloadCatalogSkill(r, slug, ownerHandle, version, stageDir)
		}
	} else {
		store := a.agentLoop.GetMediaStore()
		if store == nil {
			store = a.mediaStore
		}
		if store == nil {
			jsonErr(w, http.StatusServiceUnavailable, "upload store unavailable")
			return
		}
		var uploadPath string
		var meta media.MediaMeta
		uploadPath, meta, err = store.ResolveWithMeta(uploadID)
		if err == nil && !strings.HasPrefix(meta.Source, "upload:") {
			err = fmt.Errorf("upload_id does not identify an authorized upload")
		}
		if err == nil {
			root := filepath.Join(a.homePath, "uploads")
			rel, relErr := filepath.Rel(root, uploadPath)
			if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				err = fmt.Errorf("upload resolves outside the authorized upload store")
			}
		}
		if err == nil {
			slug, stageDir, err = skills.StageUploadedSkill(uploadPath, stagingRoot)
			skills.AuditUploadRefusal(personActor("rest-install"), uploadPath, err)
		}
		if err == nil {
			result, err = skills.UploadInstallResult(stageDir)
		}
	}
	if err != nil {
		if stageDir != "" {
			_ = os.RemoveAll(stageDir)
		}
		logsafeWarn("rest: skill install failed", "slug", slug, "version", version, "error", err)
		if errors.Is(err, skills.ErrUploadRefused) {
			// The uploaded file itself is at fault (UAT run 2 R2-2/R2-3):
			// a client error with its reason, never a storage fault.
			jsonErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, errOwnerScopeUnsupported) {
			jsonErr(w, http.StatusBadRequest, ownerScopeUnsupportedText)
			return
		}
		var catalogErr *skills.CatalogError
		if errors.As(err, &catalogErr) {
			writeCatalogFailure(w, slug, catalogErr)
			return
		}
		// Only a real local failure (staging folder, extraction) keeps the
		// storage text.
		jsonServerFailure(w, http.StatusBadGateway, "could not stage skill", err)
		return
	}
	// An uploaded skill's name is known only once it is staged.
	if uploadID != "" && refuseBuiltinInstall(w, slug) {
		_ = os.RemoveAll(stageDir)
		return
	}
	if refusal := a.stagedInstallRefusal(result, slug, review); refusal != nil {
		_ = os.RemoveAll(stageDir)
		jsonErr(w, refusal.status, refusal.text)
		return
	}
	if review {
		// The staged copy now belongs to the review (C-13).
		a.stageInstallReview(w, slug, ownerHandle, skillsRoot, stageDir, result)
		return
	}
	defer os.RemoveAll(stageDir)
	a.publishSkillInstall(w, req, slug, skillsRoot, stageDir, result)
}

// refuseBuiltinInstall answers BUILTIN_NAME_RESERVED (409, §5.6) for an
// install onto a built-in name and reports whether it did. It runs before the
// download and before any trust decision (the pipeline's step 0, §7.1): a
// reserved name never installs, so no review or trust answer applies to it.
func refuseBuiltinInstall(w http.ResponseWriter, slug string) bool {
	err := skills.RefuseBuiltinTarget(skills.ChangeRequest{
		Kind: skills.KindInstall, Slug: slug, Actor: personActor("rest-install"),
	})
	if err == nil {
		return false
	}
	writeSkillChangeFailure(w, slug, skills.PublishOutcome{
		PersistenceStatus: skills.PersistenceNone, ActivationStatus: skills.ActivationNotAttempted,
	}, err)
	return true
}

// publishSkillInstall publishes a staged skill for a direct install and
// answers the installed skill.
func (a *restAPI) publishSkillInstall(w http.ResponseWriter, req gen.SkillInstallRequest, slug, skillsRoot, stageDir string, result *skills.InstallResult) {
	skill, publish, err := a.publishStagedSkill(req, slug, skillsRoot, stageDir, result)
	if err != nil {
		writeSkillChangeFailure(w, slug, publish, err)
		return
	}
	jsonOK(w, skill)
}

// installedSkillVersion is the version label of an install result.
func installedSkillVersion(result *skills.InstallResult) string {
	if result != nil && result.Version != "" && result.Version != "latest" {
		return result.Version
	}
	return "0.0.0"
}

// publishStagedSkill publishes a staged skill and stores its category and
// install-time verification in Omnipus data (C-5). A failed record write
// is reported on the skill, not hidden: it is installed but listed as
// uncategorised and unverified.
func (a *restAPI) publishStagedSkill(req gen.SkillInstallRequest, slug, skillsRoot, stageDir string, result *skills.InstallResult) (gen.Skill, skills.PublishOutcome, error) {
	requested := ""
	if req.Category != nil {
		requested = string(*req.Category)
	}
	category, err := skills.InstallCategory(requested, stageDir)
	if err != nil {
		return gen.Skill{}, skills.PublishOutcome{Message: err.Error()}, err
	}
	expected := ""
	if req.Revision != nil {
		expected = strings.TrimSpace(*req.Revision)
	}
	replaceLocal := req.ReplaceLocalChanges != nil && *req.ReplaceLocalChanges
	var publish skills.PublishOutcome
	if publishRESTSkill != nil {
		publish, err = publishRESTSkill(skillsRoot, slug, stageDir, expected)
	} else {
		slug, publish, err = publishInstall(skillsRoot, slug, stageDir, expected, replaceLocal)
	}
	if err != nil {
		return gen.Skill{}, publish, err
	}
	verified := result != nil && result.Verified
	rec := skills.InstallRecord{Category: category}
	if verified {
		rec.VerifiedRevision = publish.Revision
	}
	if recErr := skills.WriteInstallRecord(skillsRoot, slug, rec); recErr != nil {
		logsafeWarn("rest: skill installed but its category and verification were not saved", "slug", slug, "error", recErr)
		publish.Warning = strings.TrimSpace(publish.Warning + " The category and verification were not saved: " + recErr.Error())
		category, verified = skills.CategoryUncategorised, false
	}

	skill := gen.Skill{
		Id:       slug,
		Name:     slug,
		Version:  installedSkillVersion(result),
		Status:   gen.SkillStatusActive,
		Verified: verified,
		Revision: publish.Revision,
		Category: gen.SkillCategory(category),
	}
	persistence := gen.SkillPersistenceStatus(publish.PersistenceStatus)
	activation := gen.SkillActivationStatus(publish.ActivationStatus)
	changed := publish.ChangedFields
	skill.PersistenceStatus = &persistence
	skill.ActivationStatus = &activation
	skill.ChangedFields = &changed
	if publish.Warning != "" {
		skill.Message = &publish.Warning
	}
	if result != nil && result.Summary != "" {
		summary := result.Summary
		skill.Description = &summary
	}
	if src, ok := skillSourceToWire("global"); ok {
		skill.Source = &src
	}
	return skill, publish, nil
}
