# pkg/gitevidence — workspace Git evidence

What it owns: Scoped boundary commits, per-attempt diffs, integrity checks and in-process restoration of a commit into a folder.
What it does not own: Shell access restrictions on `.git` or plan-state persistence.

## Run its tests

`CGO_ENABLED=0 go test -tags goolm,stdjson -run '^TestGitEvidence_Isolation_RestoreAtCommit_TreeMatchesRecordedCommit$' -v -p 1 ./pkg/gitevidence/`

## Pitfalls here

- Restoring a commit does not call Git. Tests with a stand-in `git` check this at run time: `restore_commit_test.go::TestRestoreCommit_FirstCommit`, `::TestRestoreCommit_RestoreRemoveRestore`, `::TestRestoreCommit_RemoveOnly`, and `pkg/agent/plan_resume_restore_test.go::TestPlanResumeRestore_RepeatedPlay`, `::TestPlanResumeRestore_ReplaceAndRemove`. They skip on Windows.

## Never bring back

— none known

## Where decisions live

`docs/internal/architecture/ADR-053-unified-goal-plan-subagent.md` (workspace evidence and isolation).
