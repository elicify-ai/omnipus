#!/usr/bin/env bash
# Run scripts/ci-memory-watch.py until the end of a CI step.
#
# Sourced by the race steps of pr.yml; running it directly does nothing. Call
# start_memory_watch outside any $(...) capture. It sets the EXIT trap of the
# step; the step keeps its own exit code.
#
# Not under `timeout -k 10 0`: with the limit 0, timeout of uutils coreutils
# 0.10.0 (Ubuntu 26.04) does not pass SIGTERM on (uutils issue 10234, fixed
# after 0.10.0), so the step waited for the watch forever.
start_memory_watch() {
	python3 scripts/ci-memory-watch.py &
	memory_watch=$!
	trap end_memory_watch EXIT
}

end_memory_watch() {
	local deadline=$((SECONDS + 10))
	kill "$memory_watch" || echo "::warning::the memory watch stopped early"
	while kill -0 "$memory_watch" 2>/dev/null && [ "$SECONDS" -lt "$deadline" ]; do sleep 0.1; done
	kill -KILL "$memory_watch" 2>/dev/null
	wait "$memory_watch"
}
