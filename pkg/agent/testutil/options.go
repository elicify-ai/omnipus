package testutil

import "github.com/elicify-ai/omnipus/pkg/config"

// Option is a functional option applied to harnessConfig before StartTestGateway fires.
type Option func(*harnessConfig)

// harnessConfig holds the pre-boot settings assembled by Option functions.
type harnessConfig struct {
	scenario   *ScenarioProvider
	agents     []config.AgentConfig
	sandbox    *config.OmnipusSandboxConfig
	bearerAuth bool
	allowEmpty bool
	apiBase    string // optional override for Providers[0].APIBase
	// providerRows, when non-empty, replaces the single default provider row.
	providerRows []*config.ModelConfig
	// credentials are extra credential-store entries written after the
	// default seed; a name here overwrites the seeded value.
	credentials map[string]string

	// seededAdmin opts the boot config into a real gateway.users admin
	// account (WithSeededAdmin). setup() fills adminTokenHash; buildConfig
	// writes the entry when seededAdmin is set.
	seededAdmin    bool
	adminTokenHash config.BcryptHash

	// cliToken opts the boot config into a gateway.cli_token entry
	// (WithCLIToken). setup() fills cliTokenHash; buildConfig writes it.
	cliToken     bool
	cliTokenHash config.BcryptHash
}

// WithScenario uses the provided ScenarioProvider instead of a fresh empty one.
func WithScenario(s *ScenarioProvider) Option {
	return func(hc *harnessConfig) {
		hc.scenario = s
	}
}

// WithAgents injects a pre-seeded agents list (useful for handoff tests needing Ray+Max).
func WithAgents(agents []config.AgentConfig) Option {
	return func(hc *harnessConfig) {
		hc.agents = agents
	}
}

// WithSandboxConfig lets tests override the gateway's sandbox settings.
func WithSandboxConfig(sandbox config.OmnipusSandboxConfig) Option {
	return func(hc *harnessConfig) {
		hc.sandbox = &sandbox
	}
}

// WithBearerAuth seeds gateway.users with one admin/admin123 so all requests are authenticated.
// The token is stored on TestGateway and added to requests made via NewRequest automatically.
func WithBearerAuth() Option {
	return func(hc *harnessConfig) {
		hc.bearerAuth = true
	}
}

// WithSeededAdmin opts the gateway into bearer auth AND seeds a real
// gateway.users admin account whose bearer token is the harness's own bearer
// (testBearerToken — the same token WithBearerAuth exposes via Token() and
// NewRequest). The account carries no password hash, so it authenticates only
// by bearer, never by login.
//
// Why it exists: the /reload endpoint's authorizer (issues #276/#640,
// pkg/channels/manager.go::reloadBearerAuthorizer) accepts ONLY a Gateway.Users
// or Gateway.CLIToken bearer — not the OMNIPUS_BEARER_TOKEN env fallback, not
// a session cookie, not dev_mode_bypass. A test that must drive /reload (e.g.
// SeedCLIToken) therefore needs a real account credential in the gateway's
// config, which WithBearerAuth alone does not provide. WithSeededAdmin puts
// one there before boot and implies WithBearerAuth.
func WithSeededAdmin() Option {
	return func(hc *harnessConfig) {
		hc.seededAdmin = true
		hc.bearerAuth = true
	}
}

// WithCLIToken seeds the machine-only CLI bearer (gateway.cli_token) into
// the boot config, as `omnipus start` does in production before it serves
// (clitoken.EnsureCLIToken). Read the plaintext with TestGateway.CLIToken().
// It changes nothing else: auth mode, users and the pre-auth onboarding
// window are as without it (a CLI token is not an account).
//
// Why it exists: no sign-in answer carries a bearer token (issue #2229), so a
// test that must drive /reload — whose authorizer accepts ONLY a
// Gateway.Users or Gateway.CLIToken bearer — after a real onboarding and
// login takes the CLI bearer, the same one tools read from cli.token.
func WithCLIToken() Option {
	return func(hc *harnessConfig) {
		hc.cliToken = true
	}
}

// WithAllowEmpty passes the allow-empty flag so boot succeeds without a default model.
func WithAllowEmpty() Option {
	return func(hc *harnessConfig) {
		hc.allowEmpty = true
	}
}

// WithAPIBase overrides Providers[0].APIBase. Used by perf tests to redirect
// LLM traffic to a local httptest.Server (see tests/perf/mock_openrouter_test.go)
// so the load test exercises the gateway pipeline without depending on a real
// OpenRouter endpoint, network latency, or rate limits.
func WithAPIBase(apiBase string) Option {
	return func(hc *harnessConfig) {
		hc.apiBase = apiBase
	}
}

// WithProviderRows replaces the single default provider row with rows (in
// order), and points agents.defaults.default_model at rows[0]. A loopback
// APIBase on any row pins Context.DefaultContextWindow to 128000 when it is
// nil, same as WithAPIBase (local rows are refused without a window). Used by
// the two-provider fallback proof (an Anthropic-protocol primary plus an
// OpenAI-compatible fallback, each pointed at its own local stub).
func WithProviderRows(rows []*config.ModelConfig) Option {
	return func(hc *harnessConfig) {
		hc.providerRows = make([]*config.ModelConfig, 0, len(rows))
		for _, r := range rows {
			if r == nil {
				continue
			}
			cp := *r
			hc.providerRows = append(hc.providerRows, &cp)
		}
	}
}

// WithCredentials sets credential-store entries after the default seed. It
// never reads the process environment; values in the map overwrite the same
// name. Tests pass fake keys only.
func WithCredentials(keys map[string]string) Option {
	return func(hc *harnessConfig) {
		if hc.credentials == nil {
			hc.credentials = make(map[string]string, len(keys))
		}
		for k, v := range keys {
			hc.credentials[k] = v
		}
	}
}
