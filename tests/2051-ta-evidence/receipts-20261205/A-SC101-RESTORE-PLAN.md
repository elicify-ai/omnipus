# A-Q1 — restore the spec-fixed native catalogue minimum

Authority: dispatcher design-agent-first-navigation, 5 Dec 12:03Z: SC-101 is still the oracle; add one >41 assertion next to the existing native non-empty/rendering checks, replacing none; separate test-only commit after B, in the same as-yet-unsubmitted B job. Report actual RED/count rather than lower the threshold.

## Oracle, fixed before edit

`/workspace/scratch/2051-ta-next/docs/internal/specs/uxh-spec1-showstoppers-and-registry.md::SC-101`, line250: `GET /api/v1/tools` on a default install returns **>41 entries**. This commission restores only that numeric property, not the old retired tool-name assertions. A bounded search of current architecture/spec and coordination decision sources did not find a named replacement for this number; that is not proof of absence from all history. The dispatcher's express ruling fixes the present action.

## Cases / real boundary

The existing UXH-1 test already reads the actual native authenticated GET through the generated schema, requires a nonempty builtin set, and checks exact rendered equality/counts. Add `expect(registry.length, ...).toBeGreaterThan(41)` immediately after its non-empty control; do not touch any old assertion or the C overlap test. Values40/41 fail and42 passes by this literal strict bound; do not manufacture alternate product catalogues merely to test the assertion library. Actual native execution supplies the product observation.

No network/handler/catalogue mock. Existing fixture scripts only the external model/MCP edge, and UXH-1 does not add an MCP server. Run only the named UXH-1 once, serially after B and the two commissioned heading probes in the same remote job. The preserved real native binary is bac363a91e01b2641fc7f44608b0c90bbe3aed85, not falsely reported as the later test-only commit; the source difference since that binary is test-only and will be pinned explicitly. Exact-new-cut product acceptance is not claimed.

GitNexus deferred tool search returned no match in this task. Direct reference sweep finds one top-level UXH-1 declaration in `/workspace/scratch/2051-ta-next/tests/e2e/skills-tools.spec.ts`; this change only strengthens that test. Blast radius **Inferred**: this named browser row only; fixture, helpers and production callers remain untouched.

RED-before-GREEN and mutation/failability remain unproven unless this real run is red for the count. The author applies no production mutant; independent CHECK owns mutation. Full suites/CI/UAT remain outside this run.

skills: elicify-test-writing, omnipus-shared-rules, omnipus-design-system

| Claim | Evidence | Certainty |
|---|---|---|
| >41 is independent | SC-101 source read at line250 and dispatcher's12:03Z ruling | Verified oracle |
| Existing checks remain | UXH-1 source read before edit | Verified pre-edit; post-edit check pending |
| Self-check | Reconciled strict > versus >=, GET total versus builtin subset, default fixture versus MCP-added probes, no timeout/product edits and honest old-binary/new-test identity | Verified plan; execution pending |
