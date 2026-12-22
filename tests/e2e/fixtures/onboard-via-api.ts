import { E2E_FALLBACK, E2E_PRIMARY } from './e2e-model.js';
import { keyEnvNamesFor, lookupModelKey } from './e2e-model-keys.js';

// The models all e2e tests run on are the ONE central setting,
// tests/e2e/e2e-model.json (a primary and a fallback pair), threaded through
// fixtures/e2e-model.ts and, for the shell surfaces (pr.yml, sandbox-uat.yml,
// the Fly CI runner's runci.sh), scripts/e2e-model.sh.
//
// NOTE: the nightly evals (.github/workflows/evals-nightly.yml +
// evals/cmd/eval-runner) follow the SAME central setting: the evals agent
// and the judge default to its primary, with its fallback (founder decision
// 2026-09-27), so tests and evals cannot drift apart on which model they run.
// Credentials never travel through Playwright's request client: the Playwright
// test runner records every request a context sends — JSON bodies included —
// into the trace, and CI uploads retained traces as artifacts (artifacts are not
// secret-masked). This file therefore talks to the gateway with Node's own
// fetch, which no trace observes. tests/e2e/trace-secret-canary.spec.ts pins
// that a canary key sent through here never appears in a retained trace.
const DEFAULT_USERNAME = 'admin';

interface PlainResponse {
  status: number;
  ok: boolean;
  text: string;
  /** The raw Set-Cookie lines of the answer (one entry per cookie). */
  setCookies: string[];
}

/** One JSON request with Node fetch (NOT Playwright's request client). */
async function send(
  baseURL: string,
  method: 'GET' | 'POST' | 'PUT',
  path: string,
  body?: unknown,
  headers: Record<string, string> = {},
): Promise<PlainResponse> {
  const res = await fetch(new URL(path, baseURL), {
    method,
    headers: body === undefined ? headers : { 'Content-Type': 'application/json', ...headers },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await res.text();
  return { status: res.status, ok: res.ok, text, setCookies: res.headers.getSetCookie() };
}

/**
 * The request headers that sign a Node fetch in as the account onboarding
 * just created: the omnipus-session cookie and the CSRF cookie from the
 * onboarding answer, plus the CSRF value echoed in X-Csrf-Token (cookie
 * callers must pass the double-submit check). The onboarding answer carries
 * no bearer token (issue #2229), so the session cookie is the credential.
 * An answer with neither cookie yields no headers — the calls then rely on
 * dev-mode bypass, as CI's seeded config sets (the same fallback the former
 * optional bearer had). One cookie without the other is refused: that
 * answer is broken, not cookie-free.
 */
function sessionHeadersFrom(setCookies: string[]): Record<string, string> {
  const pairs = cookiePairs(setCookies);
  const session = pairs.get('omnipus-session');
  const csrfName = pairs.has('__Host-csrf') ? '__Host-csrf' : 'csrf';
  const csrf = pairs.get(csrfName);
  if (!session && !csrf) return {};
  if (!session || !csrf) {
    throw new Error(
      'onboard-via-api: POST /api/v1/onboarding/complete answered 200 with only one of ' +
        `the omnipus-session and CSRF cookies (got: ${[...pairs.keys()].join(', ') || 'none'})`,
    );
  }
  return {
    Cookie: `omnipus-session=${session}; ${csrfName}=${csrf}`,
    'X-Csrf-Token': csrf,
  };
}

/** The cookie pairs (name -> value) of an answer's Set-Cookie lines. */
function cookiePairs(setCookies: string[]): Map<string, string> {
  const pairs = new Map<string, string>();
  for (const line of setCookies) {
    const first = line.split(';', 1)[0] ?? '';
    const eq = first.indexOf('=');
    if (eq > 0) pairs.set(first.slice(0, eq).trim(), first.slice(eq + 1).trim());
  }
  return pairs;
}

/**
 * The CSRF double-submit pair from an answer's Set-Cookie lines: the CSRF
 * cookie sent back plus its value echoed in X-Csrf-Token. A state-changing
 * request with no bearer and no session (the set-up window PUT below) still
 * passes the CSRF gate, which only exempts bearer callers and a fixed list of
 * routes; PUT /api/v1/providers/{id} is not on that list.
 */
function csrfHeadersFrom(setCookies: string[], what: string): Record<string, string> {
  const pairs = cookiePairs(setCookies);
  const csrfName = pairs.has('__Host-csrf') ? '__Host-csrf' : 'csrf';
  const csrf = pairs.get(csrfName);
  if (!csrf) {
    throw new Error(
      `onboard-via-api: ${what} set no CSRF cookie (got: ${[...pairs.keys()].join(', ') || 'none'})`,
    );
  }
  return { Cookie: `${csrfName}=${csrf}`, 'X-Csrf-Token': csrf };
}

interface SetupState {
  onboardingComplete: boolean;
  /** The CSRF pair GET /api/v1/state issued (safe requests mint one). */
  csrfHeaders: Record<string, string>;
}

/**
 * GET /api/v1/state: whether onboarding is already complete, and the CSRF
 * cookie the gateway mints on a safe request that carries none. Anything but a
 * 200 with a boolean onboarding_complete is a hard error.
 */
async function readSetupState(baseURL: string): Promise<SetupState> {
  const res = await send(baseURL, 'GET', '/api/v1/state');
  if (res.status !== 200) {
    throw new Error(`onboard-via-api: GET /api/v1/state returned ${res.status}: ${res.text}`);
  }
  const done = (parseJSON(res.text) as { onboarding_complete?: unknown } | undefined)?.onboarding_complete;
  if (typeof done !== 'boolean') {
    throw new Error(`onboard-via-api: GET /api/v1/state carried no boolean onboarding_complete: ${res.text}`);
  }
  return { onboardingComplete: done, csrfHeaders: csrfHeadersFrom(res.setCookies, 'GET /api/v1/state') };
}

function parseJSON(text: string): unknown {
  try {
    return JSON.parse(text) as unknown;
  } catch {
    return undefined;
  }
}
const DEFAULT_PASSWORD = 'admin123';

export interface OnboardingOptions {
  baseURL: string;
  providerID?: string;
  apiKey?: string;
  model?: string;
  username?: string;
  /** @minLength 8 — backend enforces ≥8 chars; W4-7 throws at fixture-build time if violated. */
  password?: string;
}

/**
 * Call POST /api/v1/onboarding/complete to seed an admin user + provider
 * without navigating the UI wizard. Bypasses the "Continue button stays
 * disabled because no model was auto-selected" trap in the UI flow.
 *
 * Contract from pkg/gateway/rest_onboarding.go:
 *   - Endpoint is CSRF-exempt (see rest_onboarding.go:310).
 *   - Body: { provider: {id, api_key, model}, admin: {username, password} }.
 *   - 200 on success, 409 if already complete — both are treated as success.
 *   - Password must be ≥8 characters.
 *   - The backend PROBES the key against the real provider before
 *     completing onboarding (see the "Provider API-key validation" block in
 *     rest_onboarding.go) and returns 400 when the provider confirms the key
 *     is wrong (`providers.OutcomeInvalidKey`) — no_credit / unreachable /
 *     restricted still proceed with a warning.
 *
 * Provider and model default to the central primary (E2E_PRIMARY). The key is
 * looked up by provider (fixtures/e2e-model-keys.ts): MINIMAX_API_KEY_CI then
 * MINIMAX_API_KEY for the MiniMax primary, OPENROUTER_API_KEY_CI then
 * OPENROUTER_API_KEY for OpenRouter. A missing key throws immediately, before
 * any request, naming both variables — a placeholder key would only fail
 * later and more confusingly.
 *
 * It seeds the fallback too, because the product falls back per agent only
 * (issue #1340). Call order:
 *   1. GET /api/v1/state (readSetupState): onboarding_complete and a CSRF cookie;
 *   2. not yet complete: PUT /api/v1/providers/<fallback provider> with the
 *      fallback key and model, CSRF pair only, no sign-in
 *      (putFallbackProviderInSetupWindow). The set-up window lets an
 *      anonymous caller configure a provider before any account exists, and
 *      with no account in the request there is no re-auth step. Since issue
 *      #2229 nothing else can mint that re-auth for the new admin on a gateway
 *      with dev-mode bypass on: the bypass answers a cookie-only request as
 *      its own stand-in user, and onboarding returns no bearer;
 *   3. POST /api/v1/onboarding/complete (200, or 409 accepted as before);
 *   4. after a 200: GET /api/v1/agents, then PUT /api/v1/agents/<id>
 *      {fallback_models:[fallback]} for each agent, signed in by the session
 *      the onboarding answer set (seedAgentFallbackModels).
 * Already complete (step 1): no provider PUT; the 409 is accepted as before.
 * When the job already runs on the fallback (job-start check), there is
 * nothing to fall back to and steps 2 and 4 are skipped.
 */
export async function onboardViaAPI(opts: OnboardingOptions): Promise<void> {
  // W4-7: validate password length at fixture-build time, not at 400-response time.
  // The backend requires >= 8 characters; failing here gives a clear error message.
  const password = opts.password ?? DEFAULT_PASSWORD;
  if (password.length < 8) {
    throw new Error(
      `onboard-via-api: password must be at least 8 characters (got ${password.length})`
    );
  }

  const providerID = opts.providerID ?? E2E_PRIMARY.provider;
  const model = opts.model ?? E2E_PRIMARY.model;
  const apiKey = opts.apiKey ?? lookupModelKey(providerID);
  if (!apiKey) {
    const [ciName, localName] = keyEnvNamesFor(providerID);
    throw new Error(
      `onboard-via-api: no API key for the primary provider "${providerID}". Set ${ciName} ` +
        `(CI) or ${localName} (local), or pass { apiKey } explicitly. Onboarding ` +
        'probes the key against the real provider before completing (see ' +
        'pkg/gateway/rest_onboarding.go), so the suite cannot run against a placeholder.'
    );
  }

  const seedFallback =
    !(providerID === E2E_FALLBACK.provider && model === E2E_FALLBACK.model);
  let fallbackKey: string | undefined;
  if (seedFallback) {
    fallbackKey = lookupModelKey(E2E_FALLBACK.provider);
    if (!fallbackKey) {
      const [ciName, localName] = keyEnvNamesFor(E2E_FALLBACK.provider);
      throw new Error(
        `onboard-via-api: no API key for the fallback provider "${E2E_FALLBACK.provider}". ` +
          `Set ${ciName} (CI) or ${localName} (local). Every agent gets the fallback model, ` +
          'so the suite does not turn red when the primary is unavailable.'
      );
    }
  }

  const state = await readSetupState(opts.baseURL);
  if (seedFallback && fallbackKey && !state.onboardingComplete) {
    await putFallbackProviderInSetupWindow(opts.baseURL, state.csrfHeaders, fallbackKey);
  }

  {
    const res = await send(opts.baseURL, 'POST', '/api/v1/onboarding/complete', {
      provider: {
        auth_method: 'api_key',
        id: providerID,
        api_key: apiKey,
        model,
      },
      admin: {
        username: opts.username ?? DEFAULT_USERNAME,
        password,
      },
    });

    // 200 = fresh onboard: seed the fallback row and every agent's fallback.
    if (res.status === 200) {
      if (state.onboardingComplete) {
        // GET /state said complete, so no fallback row was put in step 2:
        // seeding the agents now would point them at a missing row.
        throw new Error(
          'onboard-via-api: GET /api/v1/state said onboarding was complete, but ' +
            'POST /api/v1/onboarding/complete answered 200',
        );
      }
      if (seedFallback && fallbackKey) {
        await seedAgentFallbackModels(opts.baseURL, sessionHeadersFrom(res.setCookies));
      }
      return;
    }

    // 409 = already complete on this $OMNIPUS_HOME (e.g. second test shard
    // hitting the same instance). Accept ONLY when the body confirms the known
    // sentinel — any other 409 is an unexpected error and must be surfaced.
    if (res.status === 409) {
      const body = res.text;
      // Accept the 409 only when the body contains the expected sentinel.
      // The backend returns {"error":"onboarding_already_complete",...} or similar text.
      if (
        body.includes('onboarding_already_complete') ||
        body.toLowerCase().includes('already complete') ||
        body.toLowerCase().includes('already been completed')
      ) {
        return;
      }
      throw new Error(
        `onboard-via-api: POST /api/v1/onboarding/complete returned unexpected 409: ${body}`,
      );
    }

    // 400 with the key-rejected outcome is a distinct, actionable failure from
    // any other 400 (malformed body, bad username, etc.): the configured key
    // is wrong or revoked. Surface that plainly instead of letting the raw
    // provider-rejection message read like a suite bug.
    if (res.status === 400) {
      const body = res.text;
      if (body.toLowerCase().includes('rejected')) {
        throw new Error(
          `onboard-via-api: the configured key for "${providerID}" was rejected by the provider — ` +
            `check ${keyEnvNamesFor(providerID).join('/')} is a valid, active key. ` +
            `Server said: ${body}`,
        );
      }
      throw new Error(
        `onboard-via-api: POST /api/v1/onboarding/complete returned 400: ${body}`,
      );
    }

    throw new Error(
      `onboard-via-api: POST /api/v1/onboarding/complete returned ${res.status}: ${res.text}`,
    );
  }
}

/**
 * Step 2: add the fallback provider row inside the set-up window (no account
 * exists yet). The PUT carries only the CSRF pair from GET /api/v1/state: no
 * bearer, no session, so the handler sees no signed-in user and asks for no
 * re-auth (pkg/gateway/rest_providers.go, the requireAuthOutsideOnboarding
 * and re-auth gate). Any refusal is a hard error.
 */
async function putFallbackProviderInSetupWindow(
  baseURL: string,
  csrfHeaders: Record<string, string>,
  fallbackKey: string,
): Promise<void> {
  const providerPath = `/api/v1/providers/${encodeURIComponent(E2E_FALLBACK.provider)}`;
  const put = await send(
    baseURL,
    'PUT',
    providerPath,
    { auth_method: 'api_key', api_key: fallbackKey, model: E2E_FALLBACK.model },
    csrfHeaders,
  );
  if (!put.ok) {
    throw new Error(
      `onboard-via-api: PUT ${providerPath} (fallback provider, before onboarding) returned ${put.status}: ${put.text}`,
    );
  }
}

/**
 * Step 4: give every agent the fallback in its fallback_models. headers sign
 * each call in with the session the onboarding answer set
 * (sessionHeadersFrom); empty, the calls rely on dev-mode bypass.
 */
async function seedAgentFallbackModels(baseURL: string, headers: Record<string, string>): Promise<void> {
  const list = await send(baseURL, 'GET', '/api/v1/agents', undefined, headers);
  if (!list.ok) {
    throw new Error(`onboard-via-api: GET /api/v1/agents returned ${list.status}: ${list.text}`);
  }
  const agents = parseJSON(list.text);
  if (!Array.isArray(agents) || agents.length === 0) {
    throw new Error('onboard-via-api: GET /api/v1/agents returned no agents to give the fallback');
  }
  const fallbackModels = [{ provider: E2E_FALLBACK.provider, model: E2E_FALLBACK.model }];
  for (const agent of agents) {
    const { id, revision } = agent as { id?: unknown; revision?: unknown };
    if (typeof id !== 'string' || id === '') {
      throw new Error('onboard-via-api: GET /api/v1/agents returned an agent with no id');
    }
    // An agent update must carry the revision it read (409/400 otherwise, ADR-091 era).
    if (typeof revision !== 'string' || revision === '') {
      throw new Error(`onboard-via-api: GET /api/v1/agents returned no revision for agent ${id}`);
    }
    const path = `/api/v1/agents/${encodeURIComponent(id)}`;
    const res = await send(baseURL, 'PUT', path, { revision, fallback_models: fallbackModels }, headers);
    if (!res.ok) {
      throw new Error(`onboard-via-api: PUT ${path} (fallback_models) returned ${res.status}: ${res.text}`);
    }
  }
}
