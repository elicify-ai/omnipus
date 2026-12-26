#!/usr/bin/env bash
#
# run-agent-sharded.sh — compile-once, run-sharded pkg/agent tests.
#
# Used by the agent jobs in .github/workflows/pr.yml (#1487, #1125). The work and
# the options are in run-package-sharded.sh; this file names the package and
# its default timeout, which a --timeout given here overrides.
#
# The agent steps carry no guard-failure carve-out: pkg/agent's TestMain emits
# no GUARD FAILURE token (that is pkg/gateway's hygiene guard).
#
# Usage:
#   scripts/run-agent-sharded.sh --shards 4 --timeout 10m --tags goolm,stdjson
#   scripts/run-agent-sharded.sh --race --shards 4 --part 1/2 --timeout 2700s --tags goolm,stdjson

set -euo pipefail

exec bash "$(dirname "${BASH_SOURCE[0]}")/run-package-sharded.sh" agent --timeout 10m "$@"
