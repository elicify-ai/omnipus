// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package credentials

import (
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// Injection scopes and operations reported by CredentialRefError.
const (
	ScopeProvider = "provider"
	ScopeMailbox  = "mailbox"
	// ScopeVoice, ScopeWebSearch and ScopeMarketplace label the non-channel
	// categories the shared non-channel enumeration (nonChannelRefsFor)
	// covers: voice transcriber keys, keyed web-search provider keys, and
	// skill-marketplace tokens. They exist so a failed non-channel ref is
	// attributed to the config category that declared it — the same
	// scoped-vs-store-wide classification gateway boot applies to providers
	// and mailboxes — instead of being mislabelled "provider".
	ScopeVoice       = "voice"
	ScopeWebSearch   = "web_search"
	ScopeMarketplace = "marketplace"

	opResolve = "credential"
	opSetEnv  = "set env"
)

// CredentialRefError names the ONE credential reference that failed to inject,
// and the config entry that referenced it. It carries no more information than
// the error string already did — its whole purpose is to let a caller tell a
// SCOPED failure ("this single provider's key is missing") apart from a
// STORE-WIDE one ("the vault is locked; nothing will resolve") without parsing
// the message.
//
// Why it exists (incident 2026-08-14): gateway boot treated ANY error out of
// InjectFromConfig as fatal, so one stale providers[] entry — an
// onboarding-created "openrouter_API_KEY" ref whose credential was never
// stored — made the gateway log "provider credential injection failed" and
// EXIT. Not one broken provider: the whole install, with no way to reach the
// UI and delete the entry. Boot now degrades that single provider loudly and
// keeps store-wide failures fatal, and the classification has to be reliable
// to do that. The alternative — matching on message text — is the approach
// gateway.go's enabledRefFromBundleError was forced into and documents as a
// misdirection hazard; a second instance of it is not wanted. Unknown error
// shapes stay fatal by default precisely because they are NOT this type.
//
// IMPORTANT — this type does NOT itself mean "degradable". *CredentialRefError
// is emitted for every per-ref failure this package's per-entry loop sees,
// including ones whose root cause is store-wide: a wrong/rotated master key
// (ErrWrongKey) or a corrupted credentials.json entry make EVERY credential
// unreadable, not just the one InjectFromConfig happened to be resolving
// when it hit the failure — it only LOOKS scoped because the per-ref loop
// attributes it to whichever ref it was checking. The reliable discriminator
// callers must use is the Err field's TYPE, checked with errors.As, exactly
// mirroring rest.go's describeCredentialResolutionError:
//   - Err is *NotFoundError: the ref genuinely is not in the vault. Scoped,
//     degradable — this ONE entry is unusable, nothing else is affected.
//   - Err is *EntryAuthError or *EntryEncodingError: defer the scope decision
//     until Store.HealthCheck independently proves readability with another
//     decryptable entry. A known damaged entry may then degrade its consumer;
//     a nonempty store with no readable witness remains a whole-store failure.
//   - Anything else (an unreadable credentials.json, an os.Setenv failure, …)
//     stays fatal, like the bare ErrStoreLocked short-circuit below. Gateway's
//     reportInjectionErrors is the canonical caller; degrading solely because
//     an error carries a ref would let a wrong master key boot as a local fault.
type CredentialRefError struct {
	// Scope is ScopeProvider or ScopeMailbox.
	Scope string
	// Owner is the provider's model_name, or the mailbox's agent id.
	Owner string
	// SubOwner is the mailbox's workspace id. Empty for providers.
	SubOwner string
	// Ref is the credential name that failed (the api_key_ref / password_ref value).
	Ref string
	// Op is opResolve (store lookup failed) or opSetEnv (os.Setenv failed).
	Op string
	// Err is the underlying cause — *NotFoundError, ErrWrongKey, an os error, …
	Err error
}

// Error reproduces, byte for byte, the message shape this package emitted
// before the type existed ("provider %q: credential %q: %v",
// "mailbox %q/%q: set env %q: %v", …) so operator-facing logs and any
// message-matching caller are unchanged by the refactor.
func (e *CredentialRefError) Error() string {
	if e.Scope == ScopeMailbox {
		return fmt.Sprintf("mailbox %q/%q: %s %q: %v", e.Owner, e.SubOwner, e.Op, e.Ref, e.Err)
	}
	return fmt.Sprintf("%s %q: %s %q: %v", e.Scope, e.Owner, e.Op, e.Ref, e.Err)
}

// Unwrap exposes the cause so errors.As/errors.Is still reach *NotFoundError,
// ErrWrongKey and friends through this wrapper.
func (e *CredentialRefError) Unwrap() error { return e.Err }

// InjectFromConfig iterates over cfg.Providers entries, reads each entry's
// APIKeyRef field, resolves the referenced credential name from store, and
// injects the plaintext value into the process environment under that name.
// It then does the same for mailbox password refs and for every ref the
// shared non-channel enumeration (nonChannelRefsFor) declares — voice keys
// (ElevenLabs, Groq), keyed web-search provider keys (Brave, Tavily,
// Perplexity, GLM Search, Baidu Search) and skill-marketplace tokens
// (ClawHub AuthTokenRef, GitHub TokenRef) — whose consumers read their keys
// via os.Getenv (pkg/config's APIKey getters, voice transcribers, the skills
// RegistryManagerFromConfig).
//
// The non-channel enumeration is SHARED with ResolveAll (via
// nonChannelRefsFor) so the two lists cannot drift again: before the shared
// helper existed, this loop was missing and a fully configured Tavily sat
// unused in the vault while search degraded to keyless DuckDuckGo.
//
// If a referenced credential is missing, the affected entry fails to
// initialize with a descriptive *CredentialRefError scoped to its category
// (provider / mailbox / voice / web_search / marketplace). Other entries
// continue. All errors are collected and returned as a slice.
//
// A LOCKED store is different in kind: nothing can resolve, so it is reported
// once as the bare ErrStoreLocked — deliberately NOT a *CredentialRefError,
// because callers use that distinction to decide fatal-vs-degrade (see the
// type's doc comment).
//
// Implements US-11 acceptance criteria (SEC-22).
func InjectFromConfig(cfg *config.Config, store *Store) []error {
	if store.IsLocked() {
		return []error{ErrStoreLocked}
	}

	var errs []error
	injected := map[string]bool{} // avoid re-injecting duplicates

	for i := range cfg.Providers {
		model := cfg.Providers[i]
		ref := strings.TrimSpace(model.APIKeyRef)
		if ref == "" {
			continue
		}
		if injected[ref] {
			continue
		}

		value, err := store.Get(ref)
		if err != nil {
			errs = append(errs, &CredentialRefError{
				Scope: ScopeProvider, Owner: model.Provider, Ref: ref, Op: opResolve, Err: err,
			})
			continue
		}

		if err := os.Setenv(ref, value); err != nil {
			errs = append(errs, &CredentialRefError{
				Scope: ScopeProvider, Owner: model.Provider, Ref: ref, Op: opSetEnv, Err: err,
			})
			continue
		}
		injected[ref] = true
		slog.Debug("credentials: injected", "ref", ref, "provider", model.Provider)
	}

	// Mailbox passwords (M11): email is a TOOL surface, and the per-(agent,
	// workspace) email tools resolve their mailbox password via
	// os.Getenv(password_ref) — the same env-injection pattern as provider
	// keys and skill marketplace credentials. cfg.Mailboxes is agent ID →
	// workspace ID → mailbox (pair-addressed 2026-07-03): the same agent may
	// own a distinct mailbox — and thus a distinct password ref — per
	// workspace.
	for agentID, byWorkspace := range cfg.Mailboxes {
		for workspaceID, mb := range byWorkspace {
			ref := strings.TrimSpace(mb.PasswordRef)
			if ref == "" || injected[ref] {
				continue
			}
			value, err := store.Get(ref)
			if err != nil {
				errs = append(errs, &CredentialRefError{
					Scope: ScopeMailbox, Owner: agentID, SubOwner: workspaceID, Ref: ref, Op: opResolve, Err: err,
				})
				continue
			}
			if err := os.Setenv(ref, value); err != nil {
				errs = append(errs, &CredentialRefError{
					Scope: ScopeMailbox, Owner: agentID, SubOwner: workspaceID, Ref: ref, Op: opSetEnv, Err: err,
				})
				continue
			}
			injected[ref] = true
			slog.Debug("credentials: injected", "ref", ref, "mailbox_agent", agentID, "mailbox_workspace", workspaceID)
		}
	}

	// Non-channel credential refs (voice, web-search providers, skill
	// marketplaces): the SAME enumeration ResolveAll walks for redaction,
	// via the shared helper nonChannelRefsFor. Consumers read these keys via
	// os.Getenv — pkg/config's APIKey getters (config_defaults_apply.go),
	// voice transcribers, and the skills RegistryManagerFromConfig — so
	// without this loop the vault holds the credential but the consumer
	// sees "".
	for _, cr := range nonChannelRefsFor(cfg) {
		ref := strings.TrimSpace(cr.ref)
		if ref == "" || injected[ref] {
			continue
		}
		value, err := store.Get(ref)
		if err != nil {
			errs = append(errs, &CredentialRefError{
				Scope: cr.scope, Owner: cr.owner, Ref: ref, Op: opResolve, Err: err,
			})
			continue
		}
		if err := os.Setenv(ref, value); err != nil {
			errs = append(errs, &CredentialRefError{
				Scope: cr.scope, Owner: cr.owner, Ref: ref, Op: opSetEnv, Err: err,
			})
			continue
		}
		injected[ref] = true
		slog.Debug("credentials: injected", "ref", ref, "scope", cr.scope, "owner", cr.owner)
	}

	return errs
}

// credentialRef is one entry of the shared non-channel enumeration
// (nonChannelRefsFor): the credential name plus the attribution a per-ref
// failure needs so the error names the config category and entry that
// declared it.
type credentialRef struct {
	ref   string
	scope string
	owner string
}

// nonChannelRefsFor enumerates every NON-CHANNEL credential reference in cfg
// — voice keys, keyed web-search provider keys, and skill-marketplace tokens
// — with the scope/owner attribution needed to report a per-ref failure. It
// is the ONE list of what boot injects beyond providers and mailboxes:
// InjectFromConfig walks it to publish plaintexts into the process
// environment (os.Setenv), and ResolveAll walks it to build the redaction
// bundle. A provider added here is automatically covered by BOTH — the
// drift-closure this helper exists to enforce, after InjectFromConfig and
// ResolveAll each kept their own list and a fully configured Tavily sat
// unused in the vault while search degraded to keyless DuckDuckGo.
//
// Empty refs are returned and skipped by the callers (TrimSpace + empty
// check), matching both callers' pre-helper behaviour exactly.
//
// Channel refs are deliberately absent: channels consume their refs
// per-instance directly from the store, not via os.Getenv.
func nonChannelRefsFor(cfg *config.Config) []credentialRef {
	var out []credentialRef
	add := func(ref, scope, owner string) {
		out = append(out, credentialRef{ref: ref, scope: scope, owner: owner})
	}
	add(cfg.Voice.ElevenLabsAPIKeyRef, ScopeVoice, "elevenlabs")
	add(cfg.Voice.GroqAPIKeyRef, ScopeVoice, "groq")
	// Keyed web-search providers derive from the single catalogue (ADR-096
	// D15/FR-035) — the enumeration feeding InjectFromConfig (os.Setenv) and
	// ResolveAll (the redaction bundle) covers every keyed catalogue entry
	// with no hand-list edit. Without a catalogue entry a provider's key
	// would sit in the vault, the process environment would never see it,
	// and search would silently degrade — exactly the Tavily defect this
	// function's shape fixed. Owner attribution uses the config section
	// name (glm_search / baidu_search), the pre-catalogue convention.
	for _, def := range config.SearchProviderCatalogue {
		if !def.Keyed || def.APIKeyRef == nil {
			continue
		}
		add(def.APIKeyRef(&cfg.Tools.Web), ScopeWebSearch, def.Section)
	}
	// Skill marketplace credential refs (FR-10.1 unified list): each
	// marketplace entry may carry a ClawHub AuthTokenRef and/or a GitHub
	// TokenRef, both resolved via the credential store (SEC-23).
	for _, m := range cfg.Tools.Skills.Marketplaces {
		owner := m.Name
		if owner == "" {
			owner = m.Type
		}
		add(m.AuthTokenRef, ScopeMarketplace, owner)
		add(m.TokenRef, ScopeMarketplace, owner)
	}
	return out
}

// ResolveAllReadHookForTest is a test-only hook point (channels-spec-r8,
// R8-MIN-001): when non-nil, ResolveAll calls it with the non-secret reference
// name right after each successful store read and before the next reference is
// read, so a test can pause a reload's bundle capture between two reads. It is
// nil in normal execution; tests that set it must restore it in cleanup. The
// callback never receives the secret value.
var ResolveAllReadHookForTest func(ref string)

// ResolveAll returns every resolved {ref → plaintext} pair for all provider and
// channel credential references in cfg, WITHOUT calling os.Setenv. It is the
// side-effect-free counterpart to InjectFromConfig — useful for sensitive-data
// redaction callers that need the plaintexts but must not publish them into the
// process environment.
//
// Empty refs are skipped. ErrNotFound for a configured ref is collected in the
// error slice but does not prevent other refs from resolving.
func ResolveAll(cfg *config.Config, store *Store) (map[string]string, []error) {
	if store.IsLocked() {
		return nil, []error{ErrStoreLocked}
	}

	result := make(map[string]string)
	var errs []error

	addRef := func(ref string) {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			return
		}
		if _, already := result[ref]; already {
			return
		}
		value, err := store.Get(ref)
		if err != nil {
			errs = append(errs, fmt.Errorf("ResolveAll: credential %q: %w", ref, err))
			return
		}
		result[ref] = value
		if hook := ResolveAllReadHookForTest; hook != nil {
			hook(ref)
		}
	}

	for _, ref := range configuredRefNames(cfg) {
		addRef(ref)
	}

	return result, errs
}

// configuredRefNames is the names-only walk ResolveAll resolves: provider
// keys, every channel *_ref field, mailbox passwords and the shared
// non-channel enumeration (nonChannelRefsFor), in that order. It returns the
// raw names (untrimmed, duplicates and empties kept) and never touches the
// store, so ResolveAll keeps its exact behaviour and ReferencedNames lists
// the same set without a second hand-kept walk (CA ruling 106, spec-b4 R4).
func configuredRefNames(cfg *config.Config) []string {
	var out []string

	// Provider API keys.
	for _, m := range cfg.Providers {
		out = append(out, m.APIKeyRef)
	}

	// Channel credential refs — walk all instances in the map and collect every
	// *_ref field. The union struct carries only the relevant refs per type; empty
	// strings are skipped by the callers.
	for _, inst := range cfg.Channels {
		out = append(out,
			inst.TokenRef,
			inst.BotTokenRef,
			inst.AppTokenRef,
			inst.AppSecretRef,
			inst.EncryptKeyRef,
			inst.VerificationTokenRef,
			inst.ClientSecretRef,
			inst.AccessTokenRef,
			inst.CryptoPassphraseRef,
			inst.ChannelSecretRef,
			inst.ChannelAccessTokenRef,
			inst.SecretRef,
			inst.WebhookURLRef,
			inst.ServiceAccountJSONRef,
			inst.PasswordRef,
			inst.NickServPasswordRef,
			inst.SASLPasswordRef,
		)
	}

	// Mailbox passwords (M11) — sensitive, must be collected for redaction.
	// cfg.Mailboxes is agent ID → workspace ID → mailbox (pair-addressed).
	for _, byWorkspace := range cfg.Mailboxes {
		for _, mb := range byWorkspace {
			out = append(out, mb.PasswordRef)
		}
	}

	// Non-channel credential refs — the shared enumeration, shared with
	// InjectFromConfig so the two lists cannot drift again.
	for _, cr := range nonChannelRefsFor(cfg) {
		out = append(out, cr.ref)
	}

	return out
}

// ResolveRef looks up a single credential reference and returns its plaintext.
// Returns a descriptive error if the store is locked or the ref is not found.
func ResolveRef(store *Store, ref string) (string, error) {
	if store.IsLocked() {
		return "", ErrStoreLocked
	}
	return store.Get(ref)
}
