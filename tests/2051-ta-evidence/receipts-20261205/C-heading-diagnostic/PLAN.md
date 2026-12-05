Correction: the first draft called C's test timeout 90 seconds. That was wrong because `/workspace/scratch/2051-ta-next/tests/e2e/skills-tools.spec.ts` sets `test.setTimeout(240_000)`, overriding its configuration's 90-second default. The diagnostic uses the same effective 240-second test timeout, not a widened timeout; the existing openPage assertion still has its unchanged 15-second expectation timeout.

# C heading diagnostic — lead approval 5 Dec 11:36Z

One narrow diagnostic execution, only after the new post-relocation typecheck has actually completed. Use the already rebuilt native binary for `bac363a91e01b2641fc7f44608b0c90bbe3aed85`, retain exact HTTP/binary verification, and leave the existing `/workspace/scratch/2051-ta-next/tests/e2e/fixtures/skills-tools-native.ts::openPage` assertion and its 15-second timeout unchanged. Diagnostic test timeout matches C's effective 240 seconds.

Replicate C's real inventory, github service, private authenticated 390×844 mobile/touch context and first `/skills` navigation to External tools. Invoke the existing openPage; save its failure rather than bypassing it, collect the requested evidence, then rethrow that failure. Capture the page's actual URL, viewport/touch/root state, body accessibility snapshot, outerHTML of every h1 and explicit role=heading, ancestor visibility/inert/aria attributes, exact accessible-heading count and screenshot at the unmodified default root, 12 px and 14 px. Take a final default-root snapshot after restoring the original style. Snapshot/capture errors are fatal and reported, never swallowed into a successful diagnostic.

Use the installed Playwright `Locator.ariaSnapshot` API, whose current package type documentation was read. The diagnostic is JavaScript (`.spec.mjs`), as are the existing receipt harnesses, rather than a historical TypeScript source copy under the compiler tree. No TypeScript config, production code, existing test, selector, timeout or shared helper change.

Compare with the two recorded passing `b7afa5e9e169140a7dc23849ed3e9d47ed187fc2` receipts and historical source: same 390×844 touch context and same route/heading helper; the old case opened Skills, Omnipus tools, then External tools, whereas C requests External tools first. The default root was not recorded numerically in those old green receipts: mark it Unknown, not inferred from a browser default. Relevant page/header/fixture source bytes were unchanged between those commits; other product/dependency files changed, so do not equate this with identical full native input.

A successful diagnostic is not two passing C executions, not a root12/root14 geometry PASS, and not independent CHECK. No production mutant, paid call, second login, shared gateway, external session, deletion, or push. Preserve all original C failure artifacts. Precise cause must have file::symbol and runtime evidence, otherwise report Unknown plus what was checked; do not claim a missing heading from a visible screenshot alone.

skills: elicify-test-writing, omnipus-shared-rules, omnipus-design-system

| Claim | Evidence | Certainty |
|---|---|---|
| New clean typecheck completed before diagnostic preparation | /workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/C-clean-typecheck/results/summary.log: npm run typecheck / tsc -b --noEmit raw 0, started 11:35:46Z after move; source pre/post checks0; client0 | Verified |
| Prior green comparison is genuine but bounded | /workspace/scratch/2051-ta-next/tests/2051-ta-evidence/receipts-20261205/reaim/results/S68_1/census.json and corresponding S68_2 census: raw0, exact HTTP b7afa5e9e…, one pass each, no retry | Verified recorded execution; numeric old root Unknown |
| Self-check | Scoped one diagnostic under lead approval, unchanged primary assertion/timeouts, explicit capture/rethrow and no substitution for C/product PASS | Verified plan; diagnostic outcome pending |
