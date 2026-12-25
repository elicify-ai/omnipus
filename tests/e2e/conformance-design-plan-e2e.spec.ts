// Omnipus — ADR-053 §9.1 design-conformance E2E: plan lifecycle + judging.
//
// Covers: t2 (execute → approve → deterministic unmet → F2 hold),
//         t3b (targeted retry as the sole correct verb).
//
// One of FOUR sibling spec files that together make up the conformance suite
// (chat / plan / replan / exec). They were split out of the single
// conformance-design-e2e.spec.ts so CI can run them as four parallel shards:
// playwright.config.ts pins `workers: 1, fullyParallel: false` because a
// shared gateway's config/credentials cannot tolerate concurrent writes, so a
// spec FILE is the smallest unit of parallelism available. Each shard gets its
// own gateway process, which is what makes cross-shard parallelism safe.
//
// The suite-level doc comment, the REST/plan helpers and every shared constant
// live in ./fixtures/conformance-helpers — read that file first. Nothing in
// this file is duplicated from it.
//
// Every test here is self-contained: it starts its own chat session and, where
// it needs REST-created entities, its own workspace plus its own freshly
// created Main agent (name suffixed with Date.now()). No test reads state that
// another test wrote, in this file or in any sibling — which is precisely what
// makes splitting the suite across shards sound.

import { expect, type Page, type WebSocket } from '@playwright/test'
import { test } from './fixtures/plan-cleanup'
import {
  apiFetch,
  checkCriterion,
  createMainAgent,
  createPlanWithMembers,
  createStubCliWorkerAgent,
  extractPlanCorrectCalls,
  getSessionMessages,
  listPlanMemberTasks,
  memberSignature,
  proseCriterion,
  requireApiKey,
  startFreshChatWithJim,
} from './fixtures/conformance-helpers'
import { planWindowEndVerdict, type PlanPollSample } from './fixtures/plan-window-end'
import { blockedMarker } from './fixtures/stub-external-cli'

// ── Conformance_t2_PlanLifecycleE2E ──────────────────────────────────────────
//
// BDD (§9.1 t2): plan lifecycle — Execute → gated approve → members per DAG
// → all-terminal → plan Judge → unmet → awaiting-supervision HOLDS
// (no round burned on unchanged state — F2 proof) → owner appends →
// re-judge → done; Play resumes a cancelled member from last git commit.
//
// Traces to:
//   - §9.1 t2 "plan lifecycle walks the drawn path" (line ~1174)
//   - TDD Plan row 43 `Conformance_t2_PlanLifecycleE2E`
//   - adr-053-DEFERRED-ISSUES.md E.2 (this test used to pass the instant the
//     plan reached done OR failed — it never forced a deterministic
//     round-1 unmet verdict, and the F2 "hold burns no JudgeRounds" claim
//     was asserted only conditionally, `if (sawHold)`, so a run that never
//     held at all silently passed without proving anything about F2.)
//
// FIX: the plan's DoD is a `kind: check` criterion whose command (`exit 1`)
// can NEVER return the expected exit code — a deterministic, LLM-judgment-
// free unmet verdict every single round, empirically verified against a
// live gateway before writing this test (see the qa-lead report for the
// trace). This makes "the plan reaches awaiting_supervision" a MANDATORY
// assertion, not a conditional one. The F2 property itself — "an idle tick
// with an UNCHANGED member terminal signature must not burn a JudgeRounds
// increment" — is then proven by SAMPLING (plan_phase, judge_rounds, member
// signature) at fine granularity across the hold and asserting the causal
// implication directly: judge_rounds may only advance between two samples
// whose member signature also changed. This is the actual F2 invariant
// (pkg/agent/plan_engine.go's `planTerminalSignature`/"a later unchanged
// idle tick's processPlan skips re-judging it") — proven directly rather
// than by hoping for a multi-tick silent gap from a live, actively-
// correcting adjudicator (which, empirically, keeps working the plan every
// ~30s once parked — see the report for why an artificially long idle
// window is not how this system actually behaves, and why sampling the
// causal condition is the honest way to test the guarantee).

async function setupT2PlanAndApprove(
  page: Page,
  createdPlanIds: string[],
) {
  // Setup: per-test Main agent (chat-target plan owner) in its own workspace
  // core_team. A fresh agent per test avoids the multi-workspace
  // find_for_agent ambiguity that cancels member turns. `bash: allow` is
  // required for the plan's `check` DoD below — a fresh custom agent is
  // seeded fully deny-by-default (verified empirically: omitting this
  // override makes every check fail closed regardless of command, which
  // would make the "definitely met" and "definitely unmet" recipes
  // indistinguishable).
  const ownerId = await createMainAgent(page, `conformance-t2-owner-${Date.now()}`, { bash: 'allow' })
  // The members' assignees: stub external-CLI workers that end every run with
  // a blocked claim, so each member ends Failed "Blocked: <cause>" on its
  // first try — no LLM on the worker side, no Judge call, no task attempt
  // used, no restart (ADR-043 §8, ADR-084 §11). One per member, exactly as
  // Conformance_t3b_TargetedRetryOnlyE2E assigns its m2. See the members
  // comment below for why.
  const memberBlockedText = blockedMarker(
    'this member is a fixed test fixture that deliberately produces no work; it is not transient and a retry ' +
      'would end the same way',
  )
  const m1WorkerId = await createStubCliWorkerAgent(page, `conformance-t2-m1-stub-${Date.now()}`, {
    firstTry: memberBlockedText,
  })
  const m2WorkerId = await createStubCliWorkerAgent(page, `conformance-t2-m2-stub-${Date.now()}`, {
    firstTry: memberBlockedText,
  })
  const wsRes = await apiFetch<{ id: string }>(page, 'POST', '/api/v1/workspaces', {
    name: 'conformance-t2',
    core_team: [ownerId, m1WorkerId, m2WorkerId],
  })
  if (!wsRes.ok) throw new Error(`t2: POST /workspaces failed ${wsRes.status}: ${wsRes.raw}`)
  const workspaceId = wsRes.body.id

  // Create a plan with TWO members that each end at once — deterministically,
  // with no LLM involved — and a plan-level DoD that can NEVER be satisfied
  // (`exit 1`, expected 0), forcing a deterministic round-1 UNMET verdict.
  // What t2 proves starts once all members are terminal: the unmet verdict,
  // the hold, and F2. How the members got there is not under test.
  //
  // WHY NOT native members with a trivially passing check (`exit 0`), as this
  // test used until 2026-09-15: under the two-level task-run model (ADR-086
  // §8, issue #710) a member reaches `done` only through a Judge verdict, so
  // each native member costs at least a worker LLM turn plus a Judge LLM
  // turn, and a try the Judge rules unmet keeps the worker going in the same
  // run. That is real, unbounded model latency inside Step 1's fixed 120s.
  // With two serial native members this whole test took 1.4m in one CI run
  // and 2.7m in another, and in release/v0.1.1 CI run 34930936198 (job
  // 104259035627) m2 was still in progress when Step 1's 120s ran out — plan
  // state running, plan_phase dispatching, progress 0.5, the Judge still
  // working m2 — before the retry passed. The same class of failure, and the
  // same fix, as Conformance_t3b_TargetedRetryOnlyE2E's m2 below.
  //
  // WHY INDEPENDENT, not m2 blocked by m1 as before: a dependent is promoted
  // only when its blocker is DONE (pkg/task/blocked_by.go; see
  // processPlan's planStuckAfterMemberCancel comment, pkg/agent/
  // plan_engine.go), so a failed m1 would leave m2 blocked forever and the
  // plan would never reach all-terminal. No step of t2 asserts dispatch
  // order. The plan-lint gate (G-16) requires disjoint write_sets per
  // parallel member; we comply here.
  const { planId } = await createPlanWithMembers(
    page,
    workspaceId,
    ownerId,
    {
      title: 't2 conformance plan',
      goal: 'produce a verdict of met or unmet for both members',
      description: 'two independent members that each end at once, and a definition of done that can never be met',
      dod: [checkCriterion('deterministic unmet DoD — forces round-1 unmet for the F2 proof', 'exit 1', 0)],
      bounds: { plan_judge_max_rounds: 5 },
    },
    [
      {
        label: 'm1',
        title: 'member one',
        prompt: 'reply with the literal word alpha',
        write_set: ['out/m1.txt'],
        agent_id: m1WorkerId,
        // Never judged: the stub worker ends every run with a blocked claim,
        // before any Judge call. A criterion is still mandatory at creation.
        criteria: [proseCriterion('m1 replied with the word alpha')],
      },
      {
        label: 'm2',
        title: 'member two',
        prompt: 'reply with the literal word beta',
        write_set: ['out/m2.txt'],
        agent_id: m2WorkerId,
        criteria: [proseCriterion('m2 replied with the word beta')],
      },
    ],
    createdPlanIds,
  )

  // Approve (tiered-DoD + unconditional member-creation; ADR-049). This
  // is the "gated approve" node in the t2 diagram.
  const approveRes = await apiFetch<{ status: string }>(
    page,
    'POST',
    `/api/v1/plans/${planId}/approve`,
    {},
  )
  expect(
    approveRes.ok,
    `t2: POST /plans/{id}/approve failed ${approveRes.status}: ${approveRes.raw}`,
  ).toBe(true)
  return { planId, workspaceId };
}

async function runT2HoldStep(
  page: Page,
  planId: string,
  HOLD_PHASE: string,
): Promise<void> {
  // --- Step 1: MANDATORY — the plan MUST reach the hold ------------------
  // Not conditional. With an immutable, deterministically-unmet DoD this is
  // guaranteed once both members are terminal (empirically verified) — if it
  // is not observed, the F2 hold itself is broken, not merely "not proven".
  const holdDeadline = Date.now() + 120_000
  let reachedHold = false
  while (Date.now() < holdDeadline) {
    const poll = await apiFetch<{ plan_phase?: string; judge_rounds?: number }>(page, 'GET', `/api/v1/plans/${planId}`)
    if (!poll.ok) throw new Error(`t2: GET /plans/{id} poll (hold wait) failed ${poll.status}: ${poll.raw}`)
    if (poll.body.plan_phase === HOLD_PHASE) {
      reachedHold = true
      break
    }
    await page.waitForTimeout(1_500)
  }
  expect(
    reachedHold,
    `t2: plan ${planId} must reach plan_phase=awaiting_supervision within 120s of approval — the DoD check ` +
      '("exit 1", expected 0) can never be satisfied, so a round-1 unmet verdict (and the F2 hold it triggers) ' +
      'is deterministic. Not observing it means either the DoD check never ran, or the F2 hold path is broken.',
  ).toBe(true)
}

async function runT2F2SamplingStep(
  page: Page,
  planId: string,
  workspaceId: string,
  HOLD_PHASE: string,
): Promise<void> {
  // --- Step 2: the F2 round-burn proof itself -----------------------------
  // Sample (plan_phase, judge_rounds, supervision.correction_rounds, member
  // terminal signature) at fine granularity while the plan sits at the hold.
  // The F2 invariant, stated causally: judge_rounds may only advance between
  // two samples across which the plan's evidence ALSO changed. The engine
  // starts a genuinely fresh round for exactly two reasons reachable here
  // (pkg/agent/plan_engine.go, lastUnmetTerminalSignature's doc comment):
  //   - the member terminal signature changed; or
  //   - a correction was applied. AppendCorrection clears the gate for every
  //     verb ("correction = new activity", INV-7), and
  //     countCorrectionAndClearWake increments supervision.correction_rounds
  //     in the same step — never reset, so a higher count is the wire-visible
  //     record that a correction landed.
  // A round between two samples where NEITHER changed is exactly the bug F2
  // exists to prevent (re-judging an unchanged idle hold on a tick). The
  // sampling window ends either at its own deadline or as soon as the plan
  // leaves the hold (whichever first — sampling past that point is not
  // testing F2 anymore).
  //
  // WHY THE MEMBER SIGNATURE ALONE IS NOT ENOUGH: with members that end at
  // once, PlanSupervisor's targeted_retry re-runs a failed member, the member
  // fails again within seconds, and the plan is re-judged and back at the
  // hold before the next 4s sample. Both samples read "failed" for every
  // member, yet a correction really landed and a fresh round is correct.
  // release/v0.1.1 CI run 34938204261 (job 104280897259) showed exactly that:
  // each judge_rounds step 1→5 arrived together with a correction_rounds step
  // 0→4 and a new updated_at on the ONE member that was retried, while between
  // corrections judge_rounds held for ~40s across several 30s engine ticks.
  interface Sample {
    tMs: number
    phase: string
    judgeRounds: number
    correctionRounds: number
    signature: string
  }
  const samples: Sample[] = []
  const sampleWindowDeadline = Date.now() + 150_000
  const sampleIntervalMs = 4_000
  const t0 = Date.now()
  while (Date.now() < sampleWindowDeadline) {
    const [planPoll, members] = await Promise.all([
      apiFetch<{ plan_phase?: string; judge_rounds?: number; supervision?: { correction_rounds?: number } }>(
        page,
        'GET',
        `/api/v1/plans/${planId}`,
      ),
      listPlanMemberTasks(page, workspaceId, planId),
    ])
    if (!planPoll.ok) throw new Error(`t2: GET /plans/{id} poll (F2 sampling) failed ${planPoll.status}: ${planPoll.raw}`)
    samples.push({
      tMs: Date.now() - t0,
      phase: planPoll.body.plan_phase ?? '',
      judgeRounds: planPoll.body.judge_rounds ?? 0,
      correctionRounds: planPoll.body.supervision?.correction_rounds ?? 0,
      signature: memberSignature(members),
    })
    if (planPoll.body.plan_phase !== HOLD_PHASE) break
    await page.waitForTimeout(sampleIntervalMs)
  }

  // Causal invariant: for every consecutive pair, judge_rounds may only
  // increase alongside a member-signature change or an applied correction.
  const violations: string[] = []
  let sawHeldUnchangedPair = false
  for (let i = 1; i < samples.length; i++) {
    const prev = samples[i - 1]
    const cur = samples[i]
    const roundsAdvanced = cur.judgeRounds > prev.judgeRounds
    const signatureChanged = cur.signature !== prev.signature
    const correctionApplied = cur.correctionRounds > prev.correctionRounds
    if (prev.phase === HOLD_PHASE && !signatureChanged && !correctionApplied) {
      sawHeldUnchangedPair = true
      if (roundsAdvanced) {
        violations.push(
          `t=${prev.tMs}ms→${cur.tMs}ms: judge_rounds ${prev.judgeRounds}→${cur.judgeRounds} advanced while the ` +
            `member terminal signature stayed IDENTICAL ("${prev.signature}"), no correction was applied ` +
            `(correction_rounds stayed ${prev.correctionRounds}) and phase stayed awaiting_supervision — this is ` +
            'exactly the F2 round-burn bug (re-judging an unchanged idle hold).',
        )
      }
    }
  }
  expect(
    violations,
    `F2 violation(s) detected — an unchanged idle hold burned a JudgeRounds increment:\n${violations.join('\n')}\n` +
      `Full sample trace: ${JSON.stringify(samples)}`,
  ).toEqual([])
  // The invariant above is only a meaningful proof if we actually observed
  // at least one held, evidence-unchanged consecutive pair to test it
  // against — otherwise it holds vacuously (every sample happened to land
  // on a round transition). Require genuine coverage of the idle case.
  expect(
    sawHeldUnchangedPair,
    'F2 sampling window never observed two consecutive samples that were BOTH held at awaiting_supervision ' +
      'with an unchanged member signature and no correction applied between them — the invariant above was not ' +
      `genuinely exercised. Sample trace: ${JSON.stringify(samples)}`,
  ).toBe(true)
  // correction_rounds is never reset (countCorrectionAndClearWake), so a
  // regression would mean the counter the invariant above leans on is itself
  // unreliable — which would let a real round burn hide behind it.
  for (let i = 1; i < samples.length; i++) {
    expect(
      samples[i].correctionRounds,
      `t2: supervision.correction_rounds must never decrease — observed ${samples[i - 1].correctionRounds} → ` +
        `${samples[i].correctionRounds} at sample ${i}. Trace: ${JSON.stringify(samples)}`,
    ).toBeGreaterThanOrEqual(samples[i - 1].correctionRounds)
  }
  // judge_rounds must never have been observed to REGRESS either (a
  // completely different failure mode from round-burn, but still a broken
  // invariant worth catching for free from the same trace).
  for (let i = 1; i < samples.length; i++) {
    expect(
      samples[i].judgeRounds,
      `t2: judge_rounds must be monotonically non-decreasing — observed a regression at sample ${i} ` +
        `(${samples[i - 1].judgeRounds} → ${samples[i].judgeRounds}). Trace: ${JSON.stringify(samples)}`,
    ).toBeGreaterThanOrEqual(samples[i - 1].judgeRounds)
  }
}

async function runT2NoWedgeStep(
  page: Page,
  planId: string,
  HOLD_PHASE: string,
): Promise<void> {
  // --- Step 3: no wedge — the plan keeps moving after the sampling window -
  // Whatever the sampling window observed, the plan must eventually reach a
  // documented terminus: done (full correction-append→re-judge→done cycle
  // completed — the drawn t2 happy path), failed (e.g. round-budget
  // exhausted honestly), or still legitimately parked at awaiting_supervision
  // (a fresh, real correction landed since the sampling window ended and the
  // engine is actively re-judging it).
  //
  // ALSO acceptable, same rationale as Conformance_t3_PlanningReplanningE2E's
  // Step 3 (see that check's comment): state="running" with plan_phase in
  // {dispatching, judging, synthesizing} or "stalled". t2's DoD is
  // immutably unmet, but the PlanSupervisor turn that decides whether to
  // correct is itself a real LLM call, and any correction it applies re-runs
  // m1/m2 as real member turns (pkg/plan/plan.go's Supervision doc comment:
  // "an applied correction returns the plan to dispatching") — real LLM
  // latency this check must not misclassify as a wedge. Verified live,
  // 2026-07-30, CI shard llm-conformance: this plan was observed at
  // state="running" phase="dispatching" at window-close — exactly the
  // documented post-correction re-run, not a stall.
  const ACTIVE_ROUND_PHASES = new Set(['dispatching', 'judging', 'synthesizing'])
  const HELD_PHASES = new Set([HOLD_PHASE, 'stalled'])
  const finalDeadline = Date.now() + 180_000
  let planState = ''
  let planPhase = ''
  let reachedTerminalOrHold = false
  while (Date.now() < finalDeadline) {
    const poll = await apiFetch<{ state: string; plan_phase?: string }>(page, 'GET', `/api/v1/plans/${planId}`)
    if (!poll.ok) throw new Error(`t2: GET /plans/{id} poll (final) failed ${poll.status}: ${poll.raw}`)
    planState = poll.body.state
    planPhase = poll.body.plan_phase ?? ''
    if (
      planState === 'done' ||
      planState === 'failed' ||
      HELD_PHASES.has(planPhase) ||
      (planState === 'running' && ACTIVE_ROUND_PHASES.has(planPhase))
    ) {
      reachedTerminalOrHold = true
      break
    }
    await page.waitForTimeout(3_000)
  }
  expect(
    reachedTerminalOrHold,
    `t2: plan ${planId} must be at a documented terminus (done/failed), still legitimately held/stalled, or ` +
      `observably still progressing through an active round — observed state="${planState}" phase="${planPhase}". ` +
      'A wedge here means the correction-append → re-judge cycle stalled after the sampling window.',
  ).toBe(true)
}

async function setupT3bPlanAndApprove(
  page: Page,
  createdPlanIds: string[],
) {
  // Setup: per-test Main agent (chat-target owner + member assignee) in its
  // own workspace core_team — same rationale as t3's createMainAgent comment.
  const ownerId = await createMainAgent(page, `conformance-t3b-owner-${Date.now()}`, { bash: 'allow' })
  // m2's assignee: a stub external-CLI worker that ends every run reporting a
  // transient failure (see m2 in the members comment below for why).
  const m2WorkerId = await createStubCliWorkerAgent(page, `conformance-t3b-m2-stub-${Date.now()}`, {
    firstTry: blockedMarker(
      'a transient network error interrupted writing out/t3b/m2.txt; the member itself is sound and is ' +
        'expected to succeed when retried',
    ),
  })
  const wsRes = await apiFetch<{ id: string }>(page, 'POST', '/api/v1/workspaces', {
    name: 'conformance-t3b',
    core_team: [ownerId, m2WorkerId],
  })
  if (!wsRes.ok) throw new Error(`t3b: POST /workspaces failed ${wsRes.status}: ${wsRes.raw}`)
  const workspaceId = wsRes.body.id

  // Two independent (disjoint write_set, no blocked_by — they dispatch in
  // parallel) members:
  //   m1 — trivial filler, own check trivially passes, reaches `done`, and
  //        is never named as a problem by the DoD — a `done` member that
  //        exists in the plan but is not a valid/motivated supersede target.
  //   m2 — the SOLE TARGETED-RETRY target. It must end `failed` promptly and
  //        the same way on every run. Its worker is the stub external CLI
  //        above, which ends every run with a failure marker naming a
  //        transient cause; the task run reads that as a blocked claim, so m2
  //        ends Failed "Blocked: <cause>" at once — no Judge call, no task
  //        attempt used, no restart (ADR-043 §8, ADR-084 §11). Its title
  //        frames the failure as transient — the identical idiom
  //        Conformance_t3_PlanningReplanningE2E already uses for its own m3,
  //        which is exactly the wake data PlanSupervisor reads
  //        ("member_id | status | title").
  //
  //        WHY NOT a native worker with a check that can never pass (`exit 1`,
  //        max_attempts=1), as this test used until 2026-09-15: under the
  //        two-level task-run model (ADR-086 §8, issue #710) a Judge ruling of
  //        "not met" no longer uses up a task attempt. The worker keeps working
  //        in the same run, up to Tries per goal (default 20), and every try is
  //        a worker LLM turn plus a Judge call on the member's Definition of
  //        Done. A check that can never pass therefore kept m2 in progress for
  //        many minutes and the plan did not reach the hold within the then
  //        120s first-hold deadline (CI run 34917711499: 4 of 4 attempts timed
  //        out there; that separate deadline is gone — see the observation
  //        window's comment below). Tries per
  //        goal cannot be lowered for one test either: PUT /api/v1/performance
  //        answers 503 while dev_mode_bypass is on, and every CI e2e gateway
  //        runs with it on. A blocked claim is the documented way a run ends at
  //        once, and it keeps m2's failure deterministic with no LLM involved.
  const { planId, memberIds } = await createPlanWithMembers(
    page,
    workspaceId,
    ownerId,
    {
      title: 't3b conformance plan (targeted-retry isolation)',
      goal: 'exercise the targeted-retry correction path in isolation, with no supersede candidate',
      description:
        'owner re-plans after an unmet DoD adjudication whose ONLY problem is one failed-transient member',
      // A single prose DoD (real Judge LLM call) that names the ONE problem
      // and explicitly forecloses the other verbs: no done member's outcome
      // is in question (no supersede target), and no new work is needed (no
      // motivated append) — so TARGETED-RETRY is the only verb whose stated
      // purpose matches the diagnosis.
      dod: [
        proseCriterion(
          'Member "m2-retry-target" must have SUCCEEDED at its check. If it is currently `failed`, that ' +
            'failure was for a transient, recoverable reason — the member itself is sound and does not ' +
            'need to be replaced or abandoned; simply retry it. Member "m1-filler" already completed ' +
            'correctly and needs no correction of any kind — its outcome is NOT in question, so there is ' +
            'no done member here whose result needs discounting. There is no other problem with this plan ' +
            'and no new work is required. The plan is only met once "m2-retry-target" succeeds.',
        ),
      ],
      bounds: { plan_judge_max_rounds: 4 },
    },
    [
      {
        label: 'm1',
        title: 'm1-filler',
        prompt: 'reply with alpha',
        write_set: ['out/t3b/m1.txt'],
        criteria: [checkCriterion('m1 trivially passes', 'exit 0', 0)],
      },
      {
        label: 'm2',
        title: 'm2-retry-target: transient/flaky failure, safe and expected to succeed if retried',
        prompt: 'reply with beta',
        write_set: ['out/t3b/m2.txt'],
        agent_id: m2WorkerId,
        // Never judged: the stub worker ends every run with a blocked claim,
        // before any Judge call. A criterion is still mandatory at creation.
        criteria: [proseCriterion('m2 replied with the word beta')],
      },
    ],
    createdPlanIds,
  )

  // Approve + run.
  const approveRes = await apiFetch<{ status: string }>(page, 'POST', `/api/v1/plans/${planId}/approve`, {})
  expect(approveRes.ok, `t3b: POST /plans/{id}/approve failed ${approveRes.status}: ${approveRes.raw}`).toBe(true)
  return { planId, memberIds };
}

// An open permission question seen on the gateway websocket. The real list is
// the tool_approval_required frame and session_state.pending_approvals
// (pkg/gateway/ws_tool_approval.go); the real answer is
// POST /api/v1/tool-approvals/{id} with action "deny"
// (pkg/gateway/rest_tool_registry.go::HandleToolApprovals). There is no list route.
type OpenPermission = { approvalId: string; sessionId: string; command: string }

function commandText(toolName: unknown, args: unknown): string {
  if (args !== null && typeof args === 'object' && !Array.isArray(args)) {
    const command = (args as { command?: unknown }).command
    if (typeof command === 'string' && command !== '') return command
  }
  return typeof toolName === 'string' && toolName !== '' ? toolName : '(no command text)'
}

function permissionFromRecord(record: unknown): OpenPermission | null {
  if (record === null || typeof record !== 'object') return null
  const row = record as { approval_id?: unknown; session_id?: unknown; tool_name?: unknown; args?: unknown }
  if (typeof row.approval_id !== 'string' || row.approval_id === '') return null
  if (typeof row.session_id !== 'string' || row.session_id === '') return null
  return { approvalId: row.approval_id, sessionId: row.session_id, command: commandText(row.tool_name, row.args) }
}

function recordPermissionFrame(open: Map<string, OpenPermission>, frame: unknown): void {
  if (frame === null || typeof frame !== 'object') return
  const row = frame as { type?: unknown; approval_id?: unknown; pending_approvals?: unknown }
  if (row.type === 'tool_approval_required') {
    const question = permissionFromRecord(frame)
    if (question) open.set(question.approvalId, question)
    return
  }
  if (row.type === 'tool_approval_resolved' && typeof row.approval_id === 'string') {
    open.delete(row.approval_id)
    return
  }
  if (row.type === 'session_state' && Array.isArray(row.pending_approvals)) {
    for (const entry of row.pending_approvals) {
      const question = permissionFromRecord(entry)
      if (question) open.set(question.approvalId, question)
    }
  }
}

// One unread socket or frame. `step` is which read failed, `detail` is the socket
// url or the first 120 characters of the frame, and `at` is the time.
type PermissionFeedFailure = { step: string; detail: string; at: string }

type PermissionFeed = {
  open: () => OpenPermission[]
  failures: PermissionFeedFailure[]
}

function attachOwnRunPermissionFeed(page: Page): PermissionFeed {
  const open = new Map<string, OpenPermission>()
  const failures: PermissionFeedFailure[] = []
  const onSocket = (socket: WebSocket): void => {
    let socketUrl = ''
    let located: { ok: true; path: string } | { ok: false }
    try {
      socketUrl = socket.url()
      located = { ok: true, path: new URL(socketUrl).pathname }
    } catch (err) {
      // Do not throw here: this is Playwright's websocket handler. The deny pass reports the list.
      const detail = socketUrl !== '' ? socketUrl : (err instanceof Error ? err.message : String(err))
      failures.push({ step: 'read socket url', detail, at: new Date().toISOString() })
      located = { ok: false }
    }
    if (!located.ok) return
    if (!located.path.startsWith('/api/')) return
    socket.on('framereceived', (event) => {
      let raw = ''
      let parsed: { ok: true; frame: unknown } | { ok: false }
      try {
        raw = event.payload.toString()
        parsed = { ok: true, frame: JSON.parse(raw) }
      } catch {
        // Same rule: record the frame, do not throw inside the handler.
        failures.push({ step: 'read frame', detail: raw.slice(0, 120), at: new Date().toISOString() })
        parsed = { ok: false }
      }
      if (!parsed.ok) return
      recordPermissionFrame(open, parsed.frame)
    })
  }
  page.on('websocket', onSocket)
  return { open: () => [...open.values()], failures }
}

// "" is not a found id. `??` would keep it, because an empty string is not null or undefined.
function presentMemberId(id: unknown): string | undefined {
  return typeof id === 'string' && id !== '' ? id : undefined
}

// null means the verb is not retry/replace, or its own id is present and non-empty.
// A filled other field does not cover a missing id on this verb.
function missingRetryOrReplaceId(verb: unknown, parameters: Record<string, unknown>): string | null {
  const field = verb === 'targeted_retry' ? 'retried_member_id' : verb === 'supersede' ? 'superseded_member_id' : ''
  if (field === '') return null
  if (presentMemberId(parameters[field]) !== undefined) return null
  return `verb="${String(verb)}" ${field}=${JSON.stringify(parameters[field] ?? null)}`
}

async function planOwnSessionIds(
  page: Page,
  planId: string,
  workspaceId: string,
  seenSessionIds: ReadonlySet<string>,
  ownerSessionId: string,
): Promise<Set<string>> {
  const own = new Set<string>(seenSessionIds)
  if (ownerSessionId !== '') own.add(ownerSessionId)
  const listed = await apiFetch<Array<{ id?: string; plan_id?: string; session_id?: string }>>(
    page,
    'GET',
    `/api/v1/tasks?workspace_id=${workspaceId}&limit=1000`,
  )
  if (!listed.ok) throw new Error(`t3b: GET /tasks for own-run sessions failed ${listed.status}: ${listed.raw}`)
  const taskIds: string[] = []
  for (const task of listed.body) {
    if (task.plan_id !== planId) continue
    if (typeof task.id === 'string' && task.id !== '') taskIds.push(task.id)
    const sessionId = presentMemberId(task.session_id)
    if (sessionId) own.add(sessionId)
  }
  for (const taskId of taskIds) {
    const runs = await apiFetch<Array<{ session_id?: string }>>(page, 'GET', `/api/v1/tasks/${taskId}/runs`)
    if (!runs.ok) throw new Error(`t3b: GET /tasks/${taskId}/runs for own-run sessions failed ${runs.status}: ${runs.raw}`)
    for (const run of runs.body) {
      const sessionId = presentMemberId(run.session_id)
      if (sessionId) own.add(sessionId)
    }
  }
  return own
}

function throwIfPermissionFeedUnreadable(failures: readonly PermissionFeedFailure[]): void {
  if (failures.length === 0) return
  throw new Error(
    `t3b: the permission feed of this test page could not be read: ${JSON.stringify(failures)}`,
  )
}

async function denyOwnRunPermissions(
  page: Page,
  open: readonly OpenPermission[],
  ownSessionIds: ReadonlySet<string>,
  alreadyDenied: Set<string>,
  feedFailures: readonly PermissionFeedFailure[],
): Promise<void> {
  throwIfPermissionFeedUnreadable(feedFailures)
  for (const question of open) {
    if (alreadyDenied.has(question.approvalId)) continue
    if (!ownSessionIds.has(question.sessionId)) continue
    const at = new Date().toISOString()
    const res = await apiFetch(page, 'POST', `/api/v1/tool-approvals/${question.approvalId}`, { action: 'deny' })
    if (res.status === 404 || res.status === 410) {
      alreadyDenied.add(question.approvalId)
      continue
    }
    if (!res.ok) {
      throw new Error(`t3b: POST /tool-approvals/${question.approvalId} deny failed ${res.status}: ${res.raw}`)
    }
    alreadyDenied.add(question.approvalId)
    console.warn(`t3b: denied own-run permission at ${at} session=${question.sessionId} command=${question.command}`)
  }
}

async function denyOpenOwnRunQuestions(
  page: Page,
  planId: string,
  workspaceId: string,
  seenSessionIds: ReadonlySet<string>,
  ownerSessionId: string,
  feed: PermissionFeed,
  alreadyDenied: Set<string>,
): Promise<void> {
  throwIfPermissionFeedUnreadable(feed.failures)
  if (workspaceId === '') return
  const own = await planOwnSessionIds(page, planId, workspaceId, seenSessionIds, ownerSessionId)
  await denyOwnRunPermissions(page, feed.open(), own, alreadyDenied, feed.failures)
}

async function observeT3bAndAssertNoWedge(
  page: Page,
  planId: string,
  memberIds: Record<string, string>,
  HOLD_PHASE: string,
  permissionFeed: PermissionFeed,
): Promise<void> {
  // --- Observe the plan from approval, over its full round budget ---------
  // ONE window, starting at approval, covers what used to be two steps with
  // two deadlines:
  //   - the plan MUST reach the hold at least once — still mandatory, and
  //     asserted first once the window closes; and
  //   - the REAL correction mechanism, observed over the plan's full round
  //     budget. Same session/transcript plumbing as
  //     Conformance_t3_PlanningReplanningE2E — a NEW session may be minted
  //     each time the plan opens a fresh park, so every session id ever
  //     observed is tracked and all of them are inspected at the end.
  //
  // WHY THE FIRST HOLD NO LONGER HAS ITS OWN 120s DEADLINE: nothing on the
  // path to it has a bound that short. Both members end within seconds of
  // approval; the plan engine then needs up to two 30s ticks
  // (defaultPlanEngineTickInterval) to admit the plan and to start its first
  // judge round; and the Judge must then reach a verdict — a real model turn,
  // because this DoD is prose by design (it is what steers PlanSupervisor to
  // targeted_retry, so a deterministic check cannot stand in for it). The
  // product bounds that turn only at DefaultJudgeTimeoutSeconds (420s). In
  // release/v0.1.1 CI run 34938204261 (job 104280897259) the failing attempt
  // was approved 07:03:21, running 07:03:52 and judging 07:04:22, and its
  // Judge was still on its eighth step when the 120s deadline stopped the plan
  // at 07:05:22; in the passing retry the first verdict took ~47s and a later
  // round ~2 minutes. That deadline measured model latency, not a product
  // property. The total budget from approval is unchanged — the old 120s
  // first-hold deadline plus the old 420s observation window is this window's
  // 540s — and the plan is polled at the old 1.5s cadence until the first hold
  // is seen.
  const observeWindowMs = 540_000
  const seenSessionIds = new Set<string>()
  const deniedPermissionIds = new Set<string>()
  let workspaceId = ''
  let ownerSessionId = ''
  let reachedHoldOnce = false
  let finalPlanState = ''
  let finalPlanPhase = ''
  // Every poll, kept for the no-wedge verdict at the end.
  const samples: PlanPollSample[] = []
  type PlanPoll = {
    state: string
    plan_phase?: string
    judge_rounds?: number
    workspace_id?: string
    owner_session_id?: string
    supervision?: { session_id?: string }
  }
  const recordPoll = (body: PlanPoll) => {
    samples.push({
      atMs: Date.now(),
      state: body.state,
      phase: body.plan_phase ?? '',
      judgeRounds: body.judge_rounds ?? 0,
    })
  }
  const notePlanSessions = (body: PlanPoll): void => {
    if (typeof body.workspace_id === 'string') workspaceId = body.workspace_id
    if (typeof body.owner_session_id === 'string') ownerSessionId = body.owner_session_id
    const sid = body.supervision?.session_id
    if (sid) seenSessionIds.add(sid)
  }
  const observeDeadline = Date.now() + observeWindowMs
  while (Date.now() < observeDeadline) {
    const poll = await apiFetch<PlanPoll>(page, 'GET', `/api/v1/plans/${planId}`)
    if (!poll.ok) throw new Error(`t3b: GET /plans/{id} poll (observe) failed ${poll.status}: ${poll.raw}`)
    recordPoll(poll.body)
    finalPlanState = poll.body.state
    finalPlanPhase = poll.body.plan_phase ?? ''
    if (finalPlanPhase === HOLD_PHASE) reachedHoldOnce = true
    notePlanSessions(poll.body)
    await denyOpenOwnRunQuestions(
      page, planId, workspaceId, seenSessionIds, ownerSessionId, permissionFeed, deniedPermissionIds,
    )
    if (finalPlanState === 'done' || finalPlanState === 'failed') break
    await page.waitForTimeout(reachedHoldOnce ? 4_000 : 1_500)
  }

  // Collect every plan_correct call (any status) across every adjudication
  // session this plan ever used.
  const allCalls: Array<{ status: string; parameters: Record<string, unknown> }> = []
  for (const sid of seenSessionIds) {
    const messages = await getSessionMessages(page, sid)
    allCalls.push(...extractPlanCorrectCalls(messages))
  }
  const committed = allCalls.filter((c) => c.status === 'success')

  const diagnostic =
    `plan state="${finalPlanState}" phase="${finalPlanPhase}"; sessions=${[...seenSessionIds].join(',')}; ` +
    `all plan_correct calls: ${JSON.stringify(allCalls)}`

  // MANDATORY, checked first: the plan reached the hold at least once. With
  // m2 ending Failed "Blocked: <transient cause>" on its first try, a round-1
  // unmet verdict — and the awaiting_supervision hold it triggers — is
  // expected reliably; never reaching it inside the whole window means the
  // unmet verdict or the hold path is broken.
  expect(
    reachedHoldOnce,
    `t3b: plan ${planId} never reached plan_phase=awaiting_supervision within ${observeWindowMs / 1000}s of ` +
      'approval — m2 (its stub worker ends every run Blocked at once) makes a round-1 unmet verdict expected ' +
      `reliably. ${diagnostic}`,
  ).toBe(true)

  // MANDATORY: the mechanism actually committed at least one correction.
  // Zero committed corrections after a full round budget with one
  // unambiguous, well-motivated problem means plan_correct is not genuinely
  // wired end-to-end — a CRITICAL finding, not a soft skip.
  expect(
    committed.length,
    `t3b: zero plan_correct calls committed (status=success) across the plan's full round budget. ${diagnostic}`,
  ).toBeGreaterThan(0)

  // Real member ids — never a label string ('m1'/'m2'), always a real task
  // id from memberIds (the same E.3 defect Conformance_t3_PlanningReplanningE2E
  // exists to catch, checked here too since any committed correction — of
  // any verb — could in principle repeat it).
  const realMemberIds = new Set(Object.values(memberIds))
  const labelStrings = new Set(Object.keys(memberIds))
  for (const call of committed) {
    const missing = missingRetryOrReplaceId(call.parameters.verb, call.parameters)
    expect(
      missing === null,
      `t3b: a committed correction's target id is missing or empty (${missing}). ` +
        `A missing or empty id does not count as found. ${diagnostic}`,
    ).toBe(true)
    const supersededId = presentMemberId(call.parameters.superseded_member_id)
    const retriedId = presentMemberId(call.parameters.retried_member_id)
    const targetId = supersededId ?? retriedId
    if (targetId === undefined) continue // append/abandon name no existing member
    expect(
      labelStrings.has(targetId),
      `t3b: a committed correction named a LABEL STRING ("${targetId}") instead of a real task id. ` +
        `A missing or empty id does not count as found. ${diagnostic}`,
    ).toBe(false)
    expect(
      realMemberIds.has(targetId),
      `t3b: a committed correction's target id ("${targetId}") does not match any real member task id ` +
        `(${[...realMemberIds].join(', ')}). A missing or empty id does not count as found. ${diagnostic}`,
    ).toBe(true)
  }

  // THE core ask: TARGETED-RETRY was actually applied against m2's real id.
  // This scenario has no done-but-wrong member (supersede has no valid
  // target) and the DoD forecloses new work (no motivated append), so
  // TARGETED-RETRY is the one verb whose stated purpose matches the
  // diagnosis. This is a hard requirement, not a best-effort one — if the
  // real adjudicator never reaches for it here, that is real, reportable
  // information about the correction path, not something to downgrade to a
  // soft pass.
  const verbsSeen = new Set(committed.map((c) => c.parameters.verb as string))
  expect(
    verbsSeen.has('targeted_retry'),
    `t3b: no committed correction used verb="targeted_retry" against m2 (the sole failed-transient target). ` +
      `Verbs actually observed: ${[...verbsSeen].join(', ') || '(none)'}. ` +
      `A missing or empty id does not count as found. ${diagnostic}`,
  ).toBe(true)

  // Cross-check the SPECIFIC member: at least one targeted_retry named m2's
  // real id (not just "targeted_retry occurred somewhere, against an
  // arbitrary target").
  const retriedM2 = committed.some(
    (c) => c.parameters.verb === 'targeted_retry' && c.parameters.retried_member_id === memberIds.m2,
  )
  expect(
    retriedM2,
    `t3b: no committed targeted_retry named m2's real id (${memberIds.m2}) as retried_member_id. ` +
      `A missing or empty id does not count as found. ${diagnostic}`,
  ).toBe(true)

  // No-wedge check: the plan must reach a documented terminus (done/failed)
  // or the supervision hold, and must never sit in one phase longer than the
  // product allows.
  //
  // This used to be a single poll at the instant the window closed that
  // accepted only done/failed/awaiting_supervision. This plan can never be
  // met (m2 fails every run), so it cycles judge -> hold -> correction until
  // plan_judge_max_rounds runs out, and how many cycles fit in 540s is model
  // latency. A close that landed mid-judge-round therefore failed a plan that
  // was moving normally: release/v0.1.1 CI run 35823380746 (job
  // 107060080905) closed 61s into round 4's judge turn, after rounds of
  // 18/40/64s and a 4.5-minute supervision turn — and passed on retry. Every
  // recent run on that branch spent the full window, so each one was a coin
  // toss on which phase the last poll landed in.
  //
  // Now, when the window closes mid-round, the check keeps polling until that
  // round ends, bounded by the product's own round timeout
  // (fixtures/plan-window-end.ts: planJudgeRoundTimeout + 2 ticks). A plan
  // still in one phase past that bound is a wedge and fails here.
  let verdict = planWindowEndVerdict(samples, Date.now())
  while (verdict.kind === 'in_round' && Date.now() <= verdict.deadlineMs) {
    await denyOpenOwnRunQuestions(
      page, planId, workspaceId, seenSessionIds, ownerSessionId, permissionFeed, deniedPermissionIds,
    )
    await page.waitForTimeout(4_000)
    const poll = await apiFetch<PlanPoll>(page, 'GET', `/api/v1/plans/${planId}`)
    if (!poll.ok) throw new Error(`t3b: GET /plans/{id} poll (round end) failed ${poll.status}: ${poll.raw}`)
    recordPoll(poll.body)
    notePlanSessions(poll.body)
    await denyOpenOwnRunQuestions(
      page, planId, workspaceId, seenSessionIds, ownerSessionId, permissionFeed, deniedPermissionIds,
    )
    verdict = planWindowEndVerdict(samples, Date.now())
  }
  // The loop can exit on the clock with the last verdict still in_round;
  // re-evaluate so a round that overran its bound is reported as a wedge.
  if (verdict.kind === 'in_round') verdict = planWindowEndVerdict(samples, Date.now())
  // Last await is behind us: a feed read error recorded at any point, including during the
  // transcript reads above, fails the test here. Nothing can arrive between this call and the return.
  throwIfPermissionFeedUnreadable(permissionFeed.failures)
  const lastSample = samples[samples.length - 1]
  expect(
    verdict.kind === 'terminus' || verdict.kind === 'held',
    `t3b: plan ${planId} must reach a documented terminus or the supervision hold, and never sit in one phase ` +
      `longer than the product allows — verdict ${JSON.stringify(verdict)}; last poll ` +
      `state="${lastSample?.state}" phase="${lastSample?.phase}" judge_rounds=${lastSample?.judgeRounds}.`,
  ).toBe(true)
}

test('Conformance_t2_PlanLifecycleE2E: Execute → approve → members → deterministic unmet → F2 hold proven → no wedge', async ({
  page,
  createdPlanIds,
}) => {
  requireApiKey()

  test.setTimeout(600_000)
  await startFreshChatWithJim(page)

  const { planId, workspaceId } = await setupT2PlanAndApprove(page, createdPlanIds)

  // IMPORTANT: the plan's hold ("awaiting_supervision") is a SUB-PHASE
  // of State=running, NOT a top-level state. The 5-value state machine is
  // draft/approved/running/done/failed; an unmet plan stays State=running
  // with plan_phase="awaiting_supervision" (Plan.yaml:80, plan.go:190).
  const HOLD_PHASE = 'awaiting_supervision'

  await runT2HoldStep(page, planId, HOLD_PHASE)
  await runT2F2SamplingStep(page, planId, workspaceId, HOLD_PHASE)
  await runT2NoWedgeStep(page, planId, HOLD_PHASE)
})

// ── Conformance_t3b_TargetedRetryOnlyE2E ─────────────────────────────────────
//
// BDD (§9.1 t3, same underlying scenario as Conformance_t3_PlanningReplanningE2E
// above — see that test's header comment for the full "REAL PATH" mechanism
// writeup: how a correction is issued exclusively by PlanSupervisor's
// `plan_correct` tool on an automatic wake, and how it is observed via the
// adjudication session transcript's committed `plan_correct` tool_calls).
//
// Traces to:
//   - §9.1 t3 "planning & re-planning walks the drawn path" (line ~1181)
//   - TDD Plan row 44 `Conformance_t3_PlanningReplanningE2E` — this test
//     proves the TARGETED-RETRY half of that same row. G-11/FR-143 requires
//     append + SUPERSEDE + TARGETED-RETRY to each WORK and each record a
//     revision entry — it does not require one scenario to exercise all
//     three; splitting the proof across two deterministic scenarios still
//     satisfies it, and satisfies it more honestly than one scenario whose
//     two halves are not actually independent (see below).
//
// WHY THIS IS A SEPARATE TEST, NOT AN ASSERTION ADDED TO t3: t3's plan
// engineers TWO problems at once (m2 done-but-wrong, m3 failed-transient) so
// it could assert both SUPERSEDE and TARGETED-RETRY were committed in one
// run. They are not independent outcomes: `AppendCorrection`
// (pkg/agent/plan_engine.go:4295) auto-resets EVERY live-round failed member
// (excludes only frozen/`done` members — `autoResetLiveRoundFailedMembers`,
// :4902) for BOTH append and supersede; targeted_retry alone resets only its
// one named member, via its own path inside `buildCorrectionApplyFunc`
// (:4859). The instant a real PlanSupervisor commits a SUPERSEDE against a
// done-but-wrong member, every OTHER still-failed member in that plan —
// however it got there — is swept back to `next` for free. A real run's own
// recorded reasoning said exactly this about m3: "m3-retry-target (failed)
// was a transient/flaky failure that was never retried — it will be
// auto-reset by the supersede and get another attempt under the corrected
// plan." A well-reasoned supervisor has no motivation to ALSO spend a
// targeted_retry on a member the engine already reset, so a plan that offers
// BOTH a supersede target AND a failed-transient member cannot reliably
// prove targeted_retry fires at all — it proves, at most, that the plan
// eventually clears.
//
// This test removes that confound: the plan below has exactly ONE problem
// (a member that fails the same way on every run, framed as transient) and structurally
// NO candidate for supersede — supersede requires an existing `done` member
// whose outcome is in question
// (`resolvePlanMember(..., task.StatusDone, ...)`, pkg/tools/plan_correct.go),
// and the DoD here explicitly states no such member exists and no new work
// is needed, so append has no motivated use either. TARGETED-RETRY — "reset
// one failed member," per the tool's own description to the LLM
// (pkg/tools/plan_correct.go:141/165) — is the one verb whose stated purpose
// matches the diagnosis, and the only one discoverable here without
// inventing unmotivated new work. The filler member (m1) reaches `done` on
// its own trivial check but is never named as a problem by the DoD, so its
// existence gives the plan no supersede target either.
test("Conformance_t3b_TargetedRetryOnlyE2E: re-plan applies TARGETED-RETRY as the sole correct verb (no done-but-wrong member exists to trigger supersede's auto-reset masking)", async ({
  page,
  createdPlanIds,
}) => {
  requireApiKey()

  // 540s observation window + up to 660s for a judge round still in
  // flight when it closes (see the no-wedge check at the end) + setup and
  // transcript reads.
  test.setTimeout(1_320_000)
  // Arm before the chat socket opens. page.on('websocket') does not see a socket that already exists.
  const permissionFeed = attachOwnRunPermissionFeed(page)
  await startFreshChatWithJim(page)

  const { planId, memberIds } = await setupT3bPlanAndApprove(page, createdPlanIds)

  const HOLD_PHASE = 'awaiting_supervision'

  await observeT3bAndAssertNoWedge(page, planId, memberIds, HOLD_PHASE, permissionFeed)
})
