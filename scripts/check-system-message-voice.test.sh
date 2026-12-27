#!/usr/bin/env bash
# check-system-message-voice.test.sh
#
# Proof-of-failure companion for check-system-message-voice.sh: notifications
# spec §13.4, FR-052, SC-005, test plan T-16. The guard must pass the real
# sources and fail on each planted string below, in a chat form (`message`) or
# in the form used outside a chat (`neutral`).
#
# The guard reads its sources under REPO_ROOT (the convention of the repo's
# guards). Each case builds a root whose message catalogue is a private copy
# with one planted string; everything else links back to the real tree.
set -u

here="$(cd "$(dirname "$0")" && pwd)" || exit 2
repo="$(cd "$here/.." && pwd)" || exit 2
guard="$here/check-system-message-voice.sh"
catalogue="contracts/components/schemas/LLMError.yaml"

if [ ! -f "$guard" ]; then
  echo "BLOCKED: the voice guard is not implemented — required by notifications spec §13.4 (FR-052)" >&2
  exit 1
fi
[ -f "$repo/$catalogue" ] || { echo "setup: $catalogue not found" >&2; exit 2; }

work="$(mktemp -d)" || exit 2
failed=0

# make_root <dir>: a source tree whose catalogue is a real, private copy.
make_root() {
  local dir=$1 entry
  mkdir -p "$dir/contracts/components/schemas" || return 1
  for entry in "$repo"/*; do
    [ "$(basename "$entry")" = contracts ] || ln -s "$entry" "$dir/" || return 1
  done
  for entry in "$repo"/contracts/*; do
    [ "$(basename "$entry")" = components ] || ln -s "$entry" "$dir/contracts/" || return 1
  done
  for entry in "$repo"/contracts/components/*; do
    [ "$(basename "$entry")" = schemas ] || ln -s "$entry" "$dir/contracts/components/" || return 1
  done
  for entry in "$repo"/contracts/components/schemas/*; do
    [ "$(basename "$entry")" = LLMError.yaml ] || ln -s "$entry" "$dir/contracts/components/schemas/" || return 1
  done
  cp "$repo/$catalogue" "$dir/$catalogue"
}

# run_guard <root>: the guard's own output is kept for a failing case.
run_guard() {
  REPO_ROOT=$1 bash "$guard" >"$1/guard.log" 2>&1
}

# expect_caught <case> <key> <planted words>
expect_caught() {
  local name=$1 key=$2 words=$3 root="$work/$1"
  make_root "$root" || { echo "setup: $name" >&2; exit 2; }
  sed -i "0,/^    $key: \"/s//    $key: \"$words /" "$root/$catalogue" || exit 2
  grep -qF -- "$words" "$root/$catalogue" || { echo "setup: $name: nothing planted" >&2; exit 2; }
  if run_guard "$root"; then
    echo "FAIL $name: the guard passed a planted string: $words"
    failed=1
  else
    echo "ok   $name"
  fi
}

clean="$work/clean"
make_root "$clean" || { echo "setup: clean" >&2; exit 2; }
if run_guard "$clean"; then
  echo "ok   clean sources"
else
  echo "FAIL clean sources: the guard rejects the real sources"
  cat "$clean/guard.log"
  failed=1
fi

expect_caught first-person-plural-in-chat message "We tried again."
expect_caught first-person-outside-chat neutral "I stopped the task."
expect_caught exclamation-mark message "The reply failed!"
smiley=$'\U1F642' # written as a code point: no emoji in the repository
expect_caught emoji message "The reply failed ${smiley}."
expect_caught apology message "Sorry, the reply failed."
expect_caught oops message "Oops, the reply failed."
expect_caught please-outside-the-approved-sentence message "Please try again."
expect_caught product-as-the-actor message "Omnipus stopped the reply."

exit "$failed"
