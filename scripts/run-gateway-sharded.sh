#!/usr/bin/env bash
#
# run-gateway-sharded.sh — compile-once, run-sharded pkg/gateway tests.
#
# Used by the gateway jobs in .github/workflows/pr.yml (#1487, #1125). The work and
# the options are in run-package-sharded.sh; this file names the package and
# its default timeout, which a --timeout given here overrides.
#
# Usage:
#   scripts/run-gateway-sharded.sh --shards 4 --timeout 75m --tags goolm,stdjson
#   scripts/run-gateway-sharded.sh --shards 4 --part 1/2 --timeout 3600s --tags goolm,stdjson --race

set -euo pipefail

exec bash "$(dirname "${BASH_SOURCE[0]}")/run-package-sharded.sh" gateway --timeout 75m "$@"
