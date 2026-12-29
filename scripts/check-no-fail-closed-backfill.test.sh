#!/usr/bin/env bash
# check-no-fail-closed-backfill.test.sh — proof that check-no-fail-closed-backfill.sh
# goes red. Each case plants Go files in a scratch tree, runs the guard against it
# with REPO_ROOT, and checks the exit code: 0 clean, 1 offender, 2 cannot run.
#
# Covered: the retired backfill symbols (call and definition); a call, definition
# or function-value alias of the policy default layer,
# tools.RegisterPolicyDefaults, or its test hook SetPolicyDefaultsForTest, outside
# a _test.go file anywhere in the tree (cmd/, pkg/, internal/);
# tools.SetToolSourceNames outside pkg/agent and pkg/tools; and what stays
# allowed: those calls in tests, comments that name them, and their definitions
# and RegisterPolicyDefaults' panic messages in pkg/tools/policy_defaults.go, while
# a call planted elsewhere in that file is still caught.

set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
GUARD="${SCRIPT_DIR}/check-no-fail-closed-backfill.sh"

PASS=0
FAIL=0
TMP_DIR=$(mktemp -d "${TMPDIR:-/tmp}/fail-closed-backfill-test.XXXXXX")
trap 'rm -rf "$TMP_DIR"' EXIT

skeleton() {
  rm -rf "${TMP_DIR:?}"/*
  mkdir -p "$TMP_DIR"/pkg/tools "$TMP_DIR"/cmd/omnipus "$TMP_DIR"/internal/tool
  cat > "$TMP_DIR"/pkg/tools/policy_defaults.go <<'GO'
package tools

// RegisterPolicyDefaults installs the layer.
func RegisterPolicyDefaults(layer PolicyDefaults) {
	if layer == nil {
		panic("tools: RegisterPolicyDefaults called with a nil layer")
	}
	panic("tools: RegisterPolicyDefaults called twice")
}

// SetPolicyDefaultsForTest installs a layer for tests.
func SetPolicyDefaultsForTest(layer PolicyDefaults) (restore func()) { return func() {} }
GO
  # The guard uses git ls-files, so the scratch tree needs a repository with
  # every planted file tracked.
  git -C "$TMP_DIR" init -q
  git -C "$TMP_DIR" add -A
  git -C "$TMP_DIR" -c user.name=test -c user.email=test@test commit -qm init
}

# plant adds a file and stages it so git ls-files sees it.
plant() { # $1 path relative to the scratch tree, $2 Go body line
  mkdir -p "$(dirname "$TMP_DIR/$1")"
  printf 'package x\n\nfunc f() {\n\t%s\n}\n' "$2" > "$TMP_DIR/$1"
  git -C "$TMP_DIR" add "$1"
}

expect() { # $1 name, $2 expected exit
  REPO_ROOT="$TMP_DIR" bash "$GUARD" > "$TMP_DIR.out" 2>&1
  local got=$?
  if [ "$got" = "$2" ]; then
    echo "  PASS [$1]: exit $got (expected $2)"; PASS=$((PASS + 1))
  else
    echo "  FAIL [$1]: exit $got (expected $2)"; sed 's/^/    /' "$TMP_DIR.out"; FAIL=$((FAIL + 1))
  fi
}

# --- Retired backfill symbols ---
skeleton; expect "clean tree, definitions only" 0
skeleton; plant pkg/config/repair.go 'RepairIncompleteToolPolicyCoverage(cfg)'; expect "retired backfill call" 1
skeleton; plant pkg/config/repair.go 'func RepairIncompleteToolPolicyCoverage(cfg *Config) {}'; expect "retired backfill definition" 1
skeleton; plant pkg/gateway/boot.go 'config.ValidateAgentOwnToolPolicyCoverage(cfg)'; expect "retired own-coverage call" 1

# --- RegisterPolicyDefaults / SetPolicyDefaultsForTest ---
skeleton; plant cmd/omnipus/main.go 'tools.RegisterPolicyDefaults(layer)'; expect "default layer registered in cmd/" 1
skeleton; plant pkg/agent/boot.go 'tools.RegisterPolicyDefaults(layer)'; expect "default layer registered in pkg/" 1
skeleton; plant internal/tool/main.go 'tools.RegisterPolicyDefaults(layer)'; expect "default layer registered in internal/" 1
skeleton; plant pkg/agent/boot.go 'defer tools.SetPolicyDefaultsForTest(layer)()'; expect "test hook called outside a test" 1
skeleton; plant pkg/agent/boot_test.go 'defer tools.SetPolicyDefaultsForTest(layer)()'; expect "test hook in a test" 0
skeleton; plant pkg/agent/boot_test.go 'tools.RegisterPolicyDefaults(layer)'; expect "register in a test" 0
skeleton; plant pkg/agent/doc.go '// RegisterPolicyDefaults(layer) is for a build, not the engine.'; expect "comment naming it" 0
skeleton
printf '\nfunc init() {\n\tRegisterPolicyDefaults(nil)\n}\n' >> "$TMP_DIR/pkg/tools/policy_defaults.go"
git -C "$TMP_DIR" add pkg/tools/policy_defaults.go
expect "call inside policy_defaults.go itself" 1

# --- Function-value alias ---
skeleton; plant cmd/omnipus/main.go 'reg := tools.RegisterPolicyDefaults'; expect "function-value alias in cmd/" 1
skeleton; plant pkg/agent/boot.go 'fn := tools.SetPolicyDefaultsForTest'; expect "function-value alias of test hook" 1

# --- SetToolSourceNames caller restriction ---
skeleton; plant pkg/agent/tool_source.go 'tools.SetToolSourceNames(names)'; expect "SetToolSourceNames in pkg/agent (allowed)" 0
skeleton; plant pkg/tools/policy_defaults.go 'func SetToolSourceNames(names []string) {}'; expect "SetToolSourceNames definition in pkg/tools (allowed)" 0
skeleton; plant cmd/omnipus/main.go 'tools.SetToolSourceNames(nil)'; expect "SetToolSourceNames in cmd/ (rejected)" 1
skeleton; plant internal/tool/main.go 'tools.SetToolSourceNames(nil)'; expect "SetToolSourceNames in internal/ (rejected)" 1
skeleton; plant pkg/gateway/boot.go 'tools.SetToolSourceNames(nil)'; expect "SetToolSourceNames in pkg/gateway (rejected)" 1

# --- Structural: tracked path absent on disk ---
# Add an index entry without creating its working-tree file.
skeleton
blob=$(git -C "$TMP_DIR" rev-parse :pkg/tools/policy_defaults.go) || exit 2
git -C "$TMP_DIR" update-index --add --cacheinfo "100644,$blob,cmd/omnipus/missing.go" || exit 2
expect "a tracked Go file is missing" 2

# --- Worktree under .worktrees/ not scanned ---
skeleton
# Plant an offender only inside a linked worktree subdirectory. The guard
# scans git ls-files, which lists only tracked files, so it does not see
# the worktree's files. If the guard fell back to grepping ".", the worktree's
# definitions would appear as offenders.
mkdir -p "$TMP_DIR/.worktrees/stale/pkg/tools"
cp "$TMP_DIR/pkg/tools/policy_defaults.go" "$TMP_DIR/.worktrees/stale/pkg/tools/"
# Plant an actual offender under .worktrees/ — it must NOT be found.
mkdir -p "$TMP_DIR/.worktrees/stale/cmd/omnipus"
printf 'package main\n\nfunc main() {\n\ttools.RegisterPolicyDefaults(layer)\n}\n' \
  > "$TMP_DIR/.worktrees/stale/cmd/omnipus/main.go"
expect "worktree offender not scanned" 0

# --- Structural: missing directories ---
skeleton; rm -rf "$TMP_DIR"/cmd; expect "no cmd/ directory" 2

rm -f "$TMP_DIR.out"
echo "Results: $PASS passed, $FAIL failed"
[ "$FAIL" = 0 ]
