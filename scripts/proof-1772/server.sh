#!/usr/bin/env bash
# Stands in for the server program and notes how it ended. If a test kills this
# script, the server goes with it (pdeathsig) and no "exit" line is written.
dir=/tmp/proof-servers
mkdir -p "$dir"
note="$dir/$(date -u +%H%M%S.%N)"
echo "started $(date -u +%T), killed by the test unless an exit follows" > "$note.end"
setpriv --pdeathsig KILL /tmp/omnipus-ci "$@" > >(tee -a "$note.log") 2> >(tee -a "$note.log" >&2) &
pid=$!
trap 'kill -TERM "$pid" 2>/dev/null' TERM INT
tail -n +1 -qF --pid="$pid" "${OMNIPUS_HOME:-/nonexistent}"/logs/gateway{,_panic}.log >> "$note.log" 2>/dev/null &
while :; do
  wait "$pid"
  code=$?
  kill -0 "$pid" 2>/dev/null || break
done
echo "exit=$code at $(date -u +%T) (above 128: signal $((code > 128 ? code - 128 : 0)))" >> "$note.end"
exit "$code"
