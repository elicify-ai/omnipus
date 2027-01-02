#!/usr/bin/env bash
# check-system-message-voice.sh
#
# Voice guard for system messages: notifications spec §13.4 (FR-052, SC-005,
# test plan T-16). It reads the message catalogue, the `x-user-messages`
# block of contracts/components/schemas/LLMError.yaml, and fails when a
# sentence breaks one of the rules the code must enforce (§13.1):
#
#   Check                       Applies to          Rule
#   product as actor            in chat and outside \bOmnipus\b, except inside the D48 sentence
#   first person plural         in chat             \b(we|our|us)\b, any case
#   first person outside chat   outside             \b(I|my|me|we|our|us)\b
#   tone                        all                 "!", any emoji, \bsorry\b, \boops\b
#   "please"                    all                 \bplease\b, except inside the D48 sentence
#
# In-chat sentences are `message`, `provider_message` and every `variants`
# entry; outside sentences are `neutral` and every `neutral_variants` entry.
#
# Exceptions (§13.4): the D48 bug-report clause "please report it to the
# Omnipus.ai team", and the two approved W21 sentences of
# tool_assembly_duplicate (approved wording,
# docs/internal/specs/notifications-1857-pending-wording.md), each matched as
# the exact whole sentence. Anything added around them is checked.
# The approved server-connection sentence (spec §11.1 LK-8, FR-034) names
# Omnipus as the thing to check, not as an actor; it is an exception too,
# in both apostrophe forms, matched as the exact whole sentence.
# The two approved sentences of transcript_save_failed for a chat save the
# storage refused (variant storage_refused, chat and neutral; #2487) name
# Omnipus as the thing to restart, and the chat one opens with "Sorry". They
# are exceptions too, each matched as the exact whole sentence.
#
# Sentence length, sentence case and units are self-check items of the
# omnipus-voice skill, not guard checks (VS-6).
#
# The catalogue is read under REPO_ROOT (default: the repository holding
# this script). Proof-of-failure companion: check-system-message-voice.test.sh.
#
# Exit codes: 0 clean, 1 at least one violation, 2 the catalogue could not
# be read or held no sentence (a scan that reads nothing proves nothing).
set -u

here="$(cd "$(dirname "$0")" && pwd)" || exit 2
root="${REPO_ROOT:-$(cd "$here/.." && pwd)}"
catalogue="$root/contracts/components/schemas/LLMError.yaml"

if [ ! -f "$catalogue" ]; then
  echo "check-system-message-voice: catalogue not found: $catalogue" >&2
  exit 2
fi

perl -CSD -Mutf8 -e '
use strict;
use warnings;

my $path = shift @ARGV;
open(my $fh, "<:encoding(UTF-8)", $path) or do { print STDERR "cannot read $path\n"; exit 2 };

my $d48 = "please report it to the Omnipus.ai team";
my %w21 = map { $_ => 1 } (
  "I couldn\x{2019}t get my tools ready because two of them have the same name, so this turn didn\x{2019}t run. We don\x{2019}t know why this happened; if it keeps happening, please report it to the Omnipus.ai team.",
  "I couldn'"'"'t get my tools ready because two of them have the same name, so this turn didn'"'"'t run. We don'"'"'t know why this happened; if it keeps happening, please report it to the Omnipus.ai team.",
  "The agent\x{2019}s tools could not be made ready because two of them have the same name, so the turn didn\x{2019}t run. Why this happened is not known; if it keeps happening, please report it to the Omnipus.ai team.",
  "The agent'"'"'s tools could not be made ready because two of them have the same name, so the turn didn'"'"'t run. Why this happened is not known; if it keeps happening, please report it to the Omnipus.ai team.",
);
my %lk8 = map { $_ => 1 } (
  "Can\x{2019}t reach the server, and this page has stopped trying. Check that Omnipus is running, then try again.",
  "Can'"'"'t reach the server, and this page has stopped trying. Check that Omnipus is running, then try again.",
);
my %refused_save = map { $_ => 1 } (
  "Sorry, I couldn'"'"'t save this chat. Repair the storage and restart Omnipus, then send your message again.",
  "This chat couldn'"'"'t be saved. Repair the storage and restart Omnipus, then try again.",
);
my $emoji = qr/[\x{1F000}-\x{1FAFF}\x{2600}-\x{27BF}\x{2B00}-\x{2BFF}\x{FE0F}\x{200D}]/;

my ($in_block, $code, $map, $lineno, $scanned, $bad) = (0, "", "", 0, 0, 0);
while (my $line = <$fh>) {
  $lineno++;
  chomp $line;
  if (!$in_block) { $in_block = 1 if $line =~ /^x-user-messages:\s*$/; next; }
  last if $line =~ /^\S/;               # next top-level key ends the block
  next if $line =~ /^\s*(#|$)/;
  if ($line =~ /^  ([a-z0-9_]+):\s*$/) { ($code, $map) = ($1, ""); next; }
  my ($key, $value, $surface);
  if ($line =~ /^    (variants|neutral_variants):\s*$/) { $map = $1; next; }
  if ($line =~ /^      ([a-z0-9_]+):\s*(.+)$/ && $map ne "") {
    ($key, $value) = ($map . "." . $1, $2);
    $surface = $map eq "variants" ? "chat" : "outside";
  } elsif ($line =~ /^    ([a-z_]+):\s*(.+)$/) {
    ($key, $value) = ($1, $2);
    $map = "";
    next if $key eq "attribution";
    if ($key eq "message" || $key eq "provider_message") { $surface = "chat"; }
    elsif ($key eq "neutral") { $surface = "outside"; }
    else { next; }
  } else {
    next;
  }
  if ($value =~ /^"(.*)"\s*$/) { $value = $1; $value =~ s/\\"/"/g; $value =~ s/\\\\/\\/g; }
  elsif ($value =~ /^'"'"'(.*)'"'"'\s*$/) { $value = $1; $value =~ s/'"'"''"'"'/'"'"'/g; }
  $scanned++;
  next if $w21{$value};
  next if $lk8{$value};
  next if $refused_save{$value};

  my $text = $value;
  $text =~ s/\Q$d48\E//g;
  my @found;
  push @found, "product as actor (Omnipus)"         if $text =~ /\bOmnipus\b/;
  push @found, "first person plural in a chat"      if $surface eq "chat"    && $text =~ /\b(we|our|us)\b/i;
  push @found, "first person outside a chat"        if $surface eq "outside" && ($text =~ /\bI\b/ || $text =~ /\b(my|me|we|our|us)\b/i);
  push @found, "exclamation mark"                   if $text =~ /!/;
  push @found, "emoji"                              if $text =~ $emoji;
  push @found, "sorry"                              if $text =~ /\bsorry\b/i;
  push @found, "oops"                               if $text =~ /\boops\b/i;
  push @found, "please outside the D48 sentence"    if $text =~ /\bplease\b/i;
  for my $rule (@found) {
    print "$path:$lineno: $code.$key ($surface): $rule: $value\n";
    $bad++;
  }
}
close $fh;
if (!$in_block || $scanned == 0) { print STDERR "check-system-message-voice: no x-user-messages sentence read from $path\n"; exit 2; }
print "check-system-message-voice: $scanned sentences read, $bad violation(s)\n";
exit($bad ? 1 : 0);
' "$catalogue"
