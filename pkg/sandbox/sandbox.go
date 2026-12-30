// Package sandbox provides kernel-level and application-level process sandboxing.
//
// It implements SEC-01 (Landlock), SEC-02 (seccomp), and SEC-03 (child process
// inheritance) from the Omnipus BRD. Two backends are provided:
//
//   - LinuxBackend: Landlock + seccomp on Linux 5.13+ (sandbox_linux.go)
//   - FallbackBackend: application-level path checks on all platforms
//
// Backend selection follows a capability cascade: detect platform, detect kernel
// features, select the highest-capability backend, log the active enforcement level.
package sandbox

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Access permission flags for PathRule.
const (
	AccessRead    uint64 = 1 << 0
	AccessWrite   uint64 = 1 << 1
	AccessExecute uint64 = 1 << 2

	// AccessMakeSocketRemoveFile lets the program create Unix sockets, and
	// remove or rename entries that are not folders, beneath the rule's
	// path — nothing else: no reading, listing or writing, and no creating
	// regular files, folders, links, pipes or devices (office-preview spec
	// §3.6 D3). No preview program uses it since #2054 Stage 3; the
	// capability is kept (Chief Architect, 6 Dec 2026). Linux maps it to exactly the
	// Landlock MAKE_SOCK and REMOVE_FILE rights (both ABI v1). The macOS
	// profile renderer refuses a rule carrying it — there is no Seatbelt
	// rendering, so the start fails closed instead of losing the rule
	// silently — and Windows has no file rules. It is never a subset of
	// AccessWrite, which grants every write-class right.
	AccessMakeSocketRemoveFile uint64 = 1 << 3
)

// PathRule describes filesystem access for a single path.
type PathRule struct {
	Path   string
	Access uint64
}

// NetPortRule describes a single TCP port that the policy whitelists for the
// sandboxed process. Landlock ABI v4 expresses bind rules per single port —
// the kernel does not accept ranges — so callers expand any port range into
// one NetPortRule per port. Used by SandboxPolicy.BindPortRules.
type NetPortRule struct {
	Port uint16
}

type UnixSocketRule struct {
	Path    string
	Bind    bool
	Connect bool
}

// SandboxPolicy describes sandbox restrictions to apply.
//
// BindPortRules are honored by the Landlock backend on kernels exposing ABI v4
// (5.19+ for the syscalls, 6.7+ for the net access rights). They are
// leave-empty-for-no-restriction: a nil/empty list means the kernel does NOT
// install handled_access_net at all, so legacy ABI < 4 kernels retain
// unrestricted networking. When non-empty, the kernel denies any bind() to a
// TCP port not enumerated here.
//
// ConnectPortRules — re-introduced by #155 (item 4) — install kernel-
// enforced port-level outbound allow-listing via Landlock NET_CONNECT_TCP on
// ABI v4+. A non-empty list activates connect filtering: connect(2) to any
// destination port not enumerated here returns EACCES from the kernel. The
// list applies process-wide and is inherited by every forked child, so a
// hardened-exec child that issues a raw `socket()+connect()` syscall sequence
// to e.g. 127.0.0.1:1 is denied at the kernel layer rather than at the
// userspace egress-proxy layer (which it would otherwise bypass).
//
// Limitations of the kernel mechanism:
//   - Port-level only. Landlock NET_CONNECT_TCP cannot filter by destination
//     IP/CIDR. A child connecting to https://192.168.1.1/ on port 443 (a
//     port we must allow for legitimate LLM/HTTPS traffic) is permitted.
//     CIDR-level filtering for the same code paths is enforced separately
//     by the Go-side SSRFChecker (cfg.Sandbox.EgressAllowCIDRs and the SSRF
//     allow_internal list); however, the SSRFChecker only applies to HTTP
//     clients we control — a compiled binary spawned via bash (ADR-036
//     merged the former exec/workspace_shell/workspace_shell_bg into bash)
//     bypasses it.
//   - Pre-ABI v4 kernels silently degrade: ConnectPortRules are computed but
//     not enforced. A boot-time WARN documents this.
type SandboxPolicy struct {
	FilesystemRules   []PathRule
	BindPortRules     []NetPortRule
	ConnectPortRules  []NetPortRule
	UnixSocketRules   []UnixSocketRule
	InheritToChildren bool

	// ReadsOpen and ExecOpen carry the FilesystemModel decision down to the
	// backends so neither needs access to the config (spec FR-2.4). When set,
	// reads (resp. process execution) are unrestricted EXCEPT for DeniedPaths.
	//
	// The two travel together in practice and are still separate fields: on
	// Landlock read and execute are independent rights, so a backend that
	// opened execute while leaving read handled would stop every child starting
	// (ADR-062 §6). Keeping them distinct makes that pairing explicit at each
	// use rather than implied by one flag.
	ReadsOpen bool
	ExecOpen  bool

	// DeniedPaths are absolute paths a sandboxed child must never reach,
	// populated from SecretPaths regardless of model (spec FR-9.4 — the hole
	// they close predates the model and must not survive behind it).
	//
	// The two backends consume this differently, and the asymmetry is
	// intentional rather than an omission: macOS renders each entry as an
	// explicit deny, which Seatbelt supports; Landlock has no deny primitive at
	// all, so on Linux the same list is honoured by NEVER GRANTING these paths
	// while granting their siblings. Same list, same outcome, two mechanisms.
	DeniedPaths []string

	// DeniedNodes are absolute DIRECTORY paths a sandboxed child must not
	// WRITE TO AS ENTRIES, while everything beneath them stays reachable.
	// Populated per turn from fspolicy.KernelDeniedNodesFor.
	//
	// This is a different question from DeniedPaths, and conflating the two is
	// what left the hole it closes. DeniedPaths names SUBTREES that must be
	// unreachable; these nodes must stay reachable, because the caller's own
	// work dir lives underneath them ($OMNIPUS_HOME/agents for an
	// agent-home-rooted turn). What must not be permitted is operating on the
	// directory ENTRY itself — above all rename(2):
	//
	//	mv $OMNIPUS_HOME/agents $OMNIPUS_HOME/agents-old
	//
	// moves every agent's home to a path no DeniedPaths entry covers, and the
	// child then reads all of them. That was executed against a real child
	// under /usr/bin/sandbox-exec and SUCCEEDED, with the whole per-sibling
	// deny list in place — the list was correct and the rename walked around
	// it.
	//
	// Consumed asymmetrically, exactly as DeniedPaths is: macOS emits
	// (deny file-write* (literal ...)) per node, which covers the entry and
	// nothing below it. Linux needs no rule — ExpandRulesExcluding never grants
	// a directory that contains a denied descendant, only its children, so the
	// node carries no write right there to begin with (asserted by
	// TestExpandRulesExcluding_NeverGrantsADeniedNode).
	DeniedNodes []string

	// DeniedPathPrefixes are absolute path PREFIXES a sandboxed child must
	// never reach, matching every path that starts with them. Populated from
	// fspolicy.SecretBackupPathPrefixes.
	//
	// DeniedPaths cannot express this. It is a list of paths, discovered by
	// listing $OMNIPUS_HOME when the policy is built, and the files it must
	// cover — `config.json.bak-<timestamp>` and friends — are written by the
	// GATEWAY, mid-turn, after the child is already running under a fixed
	// profile. A real install's config backup carries the gateway CLI token and
	// the user account list, verified on a live install. Measured: with the
	// full enumerated deny list in place, a real child read a backup created
	// after it started.
	//
	// macOS renders each prefix as an anchored (regex #"^…") deny — the only
	// Seatbelt filter that matches a path which does not exist yet, since both
	// subpath and literal name a specific path and `config.json.bak-1` is not
	// under `config.json` in the subpath sense.
	//
	// Linux DOES need a rule, and this field is it. ExpandRulesExcluding grants
	// $OMNIPUS_HOME's existing children individually, and that enumeration runs
	// at SPAWN — later than the policy build that captured the exact deny list.
	// A backup created in between is by then an existing child that no exact
	// path matches, so it was granted the parent's access. The walk now applies
	// these prefixes per entry, which is what makes the field mean the same
	// thing on both platforms.
	//
	// The earlier text here claimed Linux needed no rule because the home itself
	// is never granted. True, and not sufficient: the gap was never the parent
	// grant, it was the per-entry grant handed to a child that appeared after
	// the snapshot.
	DeniedPathPrefixes []string

	// WriteDeniedPaths are absolute subtrees a sandboxed child may READ (and,
	// where granted, execute) but must never WRITE (amendment §2 D3: the
	// read-only allow-list entries — media, the session-scoped upload dirs,
	// published runtime generations and the document prefix). macOS renders
	// each as an explicit write-only deny in the final deny block, so no
	// earlier allow (including $OMNIPUS_HOME's) can re-open writes; Linux
	// needs no rule — the enumeration never grants them a write right, and
	// their own branch rules carry none.
	//
	// Same rendering position as DeniedPaths (denied last, nothing after), so
	// the measured precedence rule covers both lists identically.
	//
	// A path in one of the ClosedFolders is listed only when a writable place
	// there contains it; otherwise that folder's own rule refuses the write.
	WriteDeniedPaths []string

	// ClosedFolders are folders closed as a whole except for the places listed
	// with them, entries that do not exist yet included. macOS renders each as
	// rules with exceptions in the final deny block. Linux needs no rule: it
	// grants only entries that exist, and of these folders only the places the
	// child may use.
	ClosedFolders []ClosedFolder

	// AllowedBranches carries the allowed branch roots of the per-turn home
	// enumeration WITH their exact access classes (amendment §2 D3/D5). It is
	// consumed only by the Linux grant expansion: when an enumerated sibling
	// IS a branch root, it is granted with the branch's own access instead of
	// the parent rule's, which is how a read-only generation under the (RWX)
	// home rule stays read+execute. macOS does not consume this field — its
	// explicit denies already withhold write — and it is rendered by nothing;
	// the branch rules themselves are ordinary FilesystemRules entries.
	AllowedBranches []PathRule

	// NoLinkRoots are the turn's working folder and connected project folders,
	// absolute and cleaned. On Linux a rule for a path below one of them is
	// opened from that folder without following links: a path that is a link,
	// or leads through one, gets no rule. The folders themselves may be reached
	// through links. The list does not depend on what this turn may write.
	// macOS and Windows ignore the field.
	NoLinkRoots []string

	// CallPaths are the paths outside the working folder that were opened for
	// this turn by name (fspolicy.FSPolicy.PathGrants), cleaned. Each also has
	// its rule in FilesystemRules; the list opens nothing. On Linux a rule for
	// a path that does not exist is left out, and for these paths that is
	// logged. macOS and Windows ignore the field.
	CallPaths []string

	// DataFolder is $OMNIPUS_HOME as declared and DataFolderReal the same
	// folder with links resolved, as known at start. On Linux rules inside the
	// data folder are opened from DataFolderReal, so a connected project that
	// contains the data folder, even as a link, does not cut it off. macOS and
	// Windows ignore both.
	DataFolder, DataFolderReal string

	// AsWrittenPaths lists FilesystemRules paths that macOS renders exactly as
	// written, without resolving links (#1979: the project objects folder of
	// an isolated copy). A folder swapped for a link after the check then
	// matches nothing instead of the link's target. Linux does not read it.
	AsWrittenPaths []string

	// DeniedLinkEntries lists DeniedPaths entries that come from listing the
	// project folder of an isolated copy and are links themselves (#1979).
	// macOS denies each in the folder it lies in, with that folder's links
	// resolved, and never at the link's target. Linux does not read it.
	DeniedLinkEntries []string

	// NetworkUnhandled marks a policy that expresses NO network restriction
	// and must not inherit the backend's default net handling (amendment §2
	// D7, God Mode A): on Linux ABI v4+ the ruleset then declares
	// handledAccessNet = 0, so connect(2)/bind(2) stay unrestricted instead of
	// deny-all-by-empty-allow-list; on macOS the profile renders blanket
	// network allows instead of (deny network*) plus a port list. Set only by
	// the God Mode floor derivation.
	NetworkUnhandled bool

	// LookupOnlyPaths are absolute, cleaned DIRECTORY paths a sandboxed child
	// may look up but not open: it may learn that the folder exists and read
	// its attributes (kind, permissions, owner, size, times), and nothing
	// else — no listing, no reading, nothing below it (office-preview spec
	// §3.4 D8d). No preview program sets it since #2054 Stage 3; the field is
	// kept as a capability (Chief Architect, 6 Dec 2026).
	//
	// macOS renders each entry as exactly one
	// (allow file-read-metadata (literal "<folder>")) line among the allows;
	// literal matches that one path only. An entry that is not absolute and
	// cleaned aborts the render, so the spawn does not happen. Entries are not
	// an allow for the "zero allows" refusal.
	//
	// Linux and Windows ignore the field and never turn it into a grant:
	// Landlock cannot restrict stat(2) or chdir(2), so a confined program can
	// already look up any path it can name, and Windows has no file isolation.
	LookupOnlyPaths []string
}

// FilesystemModel selects how the sandbox treats reads and program execution.
// ADR-062. Writes are confined under both models — the model governs reading
// and running, never writing.
type FilesystemModel string

const (
	// FilesystemModelConfined is the historical model: reads and execution are
	// permitted only on paths the policy enumerates.
	//
	// Its defect is structural rather than a matter of a missing entry: the set
	// of paths a working toolchain reads cannot be enumerated in advance, so
	// every new tool an operator installs is a fresh, silent breakage.
	FilesystemModelConfined FilesystemModel = "confined"

	// FilesystemModelOpen leaves reads and execution unrestricted apart from
	// DeniedPaths, and confines writes exactly as before. This is the model
	// Claude Code and Codex both ship.
	FilesystemModelOpen FilesystemModel = "open"
)

// ParseFilesystemModel normalizes a config value. Unlike ParseMode it does NOT
// accept aliases or fold case: the value is new, has no legacy spellings to
// honour, and a typo that silently resolved to a weaker model is precisely the
// failure this rejects (spec FR-1.1).
//
// Empty resolves to the caller-supplied default rather than erroring, so an
// absent key means "seeded default" and not "invalid" (FR-1.2).
func ParseFilesystemModel(s string, fallback FilesystemModel) (FilesystemModel, error) {
	switch s {
	case "":
		return fallback, nil
	case string(FilesystemModelConfined):
		return FilesystemModelConfined, nil
	case string(FilesystemModelOpen):
		return FilesystemModelOpen, nil
	default:
		return "", fmt.Errorf(
			"sandbox: unknown filesystem_model %q (valid values: %q, %q)",
			s, FilesystemModelConfined, FilesystemModelOpen,
		)
	}
}

// Mode selects how the sandbox enforces policy. Sprint J / BRD SEC-01..03.
// The zero value ("") is treated as ModeEnforce by ParseMode so that partial
// struct literals in tests don't accidentally disable enforcement.
type Mode string

const (
	// ModeEnforce enforces policy at the kernel layer (Landlock+seccomp on
	// Linux 5.13+). Violating syscalls return EACCES (filesystem) or EPERM
	// (seccomp). This is the production default on capable kernels.
	ModeEnforce Mode = "enforce"

	// ModePermissive computes and audit-logs policy without enforcing it.
	// Seccomp uses SECCOMP_RET_LOG rather than SECCOMP_RET_ERRNO.
	// On Linux < 6.12 (no native permissive Landlock), landlock_restrict_self
	// is skipped entirely and the mode effectively degrades to audit-only.
	// Intended for pre-enforcement audit in production rollouts. A prominent
	// stderr banner repeats every 60 seconds while the gateway runs.
	ModePermissive Mode = "permissive"

	// ModeOff disables the sandbox completely. Apply and Install are not
	// called. Intended for local development with debuggers and tracers.
	// When combined with OMNIPUS_ENV=production, a WARN banner repeats every
	// 60 seconds to alert operators.
	ModeOff Mode = "off"
)

// ParseMode normalizes a string to a Mode value. Empty string and the legacy
// "enabled"/"disabled" aliases are accepted for backwards compatibility.
// Returns an error for any other unrecognized value so CLI parsing can reject
// typos with an explicit "usage error" exit (code 2).
func ParseMode(s string) (Mode, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "enforce", "enabled":
		return ModeEnforce, nil
	case "permissive", "audit":
		return ModePermissive, nil
	case "off", "disabled", "false", "none":
		return ModeOff, nil
	}
	return "", fmt.Errorf("invalid sandbox mode %q; must be one of: enforce, permissive, off", s)
}

// SystemRestrictedPaths is the canonical list of path prefixes that user
// AllowedPaths entries may NOT grant write access to. When a user rule
// overlaps any of these, DefaultPolicy strips the Write bit and keeps only
// Read. Keeping this list narrow prevents sandboxed code from modifying the
// system (SSH keys, init scripts, kernel modules, etc) even if an operator
// mistakenly whitelists them for read access.
//
// Order-independent. Each entry matches itself and any child path (prefix
// match on the directory boundary).
//
// The list is DECLARED in Linux/POSIX terms. Platform aliases are NOT listed
// here — isSystemRestricted derives them by resolving each entry against the
// running filesystem, which is what makes "/etc" also cover macOS's real
// /private/etc without hard-coding a second, drift-prone table. In particular
// "/private/var" is deliberately absent: /var is not restricted on any
// platform, and listing its macOS alias would sweep in $TMPDIR
// (/private/var/folders/…) and turn the per-user temp directory read-only.
var SystemRestrictedPaths = []string{
	"/etc",
	"/proc",
	"/sys",
	"/dev",
	"/boot",
	"/root",
}

// isSystemRestricted returns true if path equals or lies under any entry in
// SystemRestrictedPaths. The path is cleaned first so that traversal sequences
// like "../../../etc" resolve to /etc before the check.
//
// Both the candidate and each restricted entry are compared in every form the
// kernel could reach them by — cleaned-as-declared and symlink-resolved — and
// case-insensitively (comparisonForms / pathCoversFold in exec_paths.go carry
// the full rationale). Without that, three macOS spellings of one directory
// slipped past a literal compare: "/private/etc" (the real location; /etc is a
// symlink to it), "/ETC" (case-insensitive APFS), and "/Private/Etc" (same,
// with the real /private component keeping its typed case through
// EvalSymlinks). Each rendered as (allow file-write* (subpath "/private/etc")),
// leaving only Unix file ownership between a root-run gateway and /etc.
//
// This intentionally does NOT treat an ANCESTOR of a restricted path as
// restricted: allowed_paths "/" or "/private" still get the write bit, exactly
// as before. Widening that is a separate policy change, not part of closing
// the alias gap.
func isSystemRestricted(path string) bool {
	for _, candidate := range comparisonForms(path) {
		for _, restricted := range SystemRestrictedPaths {
			for _, r := range comparisonForms(restricted) {
				if pathCoversFold(r, candidate) {
					return true
				}
			}
		}
	}
	return false
}

// DefaultConnectPorts is the baseline outbound TCP port allow-list installed
// by DefaultPolicy via the Landlock NET_CONNECT_TCP rule type (kernel ABI v4+).
// Any connect(2) to a destination port not in this list is denied with EACCES
// at the kernel layer for the gateway and every forked child.
//
// The set is intentionally minimal:
//   - 53  — DNS over TCP (resolver fallback when UDP is truncated).
//   - 80  — plain HTTP (egress-proxy upstreams, package registries).
//   - 443 — HTTPS (LLM provider calls, all production HTTP traffic).
//
// Operators who need additional outbound ports (e.g. SMTP, custom registries)
// extend this set via the gateway's connect-port computation in
// pkg/gateway/sandbox_apply.go — DevServerPortRange entries are appended so
// children can reach loopback dev servers and the egress proxy.
//
// Threat note: this allow-list is port-level only. Landlock NET_CONNECT_TCP
// cannot filter by destination IP, so a child can still reach 192.168.1.1:443
// or 127.0.0.1:80. CIDR-level filtering for code paths the gateway controls
// is layered on top via pkg/security/SSRFChecker.
var DefaultConnectPorts = []uint16{53, 80, 443}

// DefaultChildPolicy is the narrowed policy DESIGN for tool-exec children.
// It returns the same shape as DefaultPolicy but with the
// SecretFilesRelative carve-out applied to $OMNIPUS_HOME — the home root
// is NOT granted as a single tree; instead each existing subdirectory is
// granted RWX individually, and top-level files matching
// SecretFilesRelative are skipped. This relies on Landlock's hierarchical
// allow-tree semantics: a file not under any granted tree is unreachable.
//
// **Production wiring is NOT yet active.** Built by #155 (item 8) but never
// wired, this function is exercised only by the redteam tests and unit tests, which
// apply it directly to a re-execed test child. The production sandbox-
// apply path (pkg/gateway/sandbox_apply.go) calls DefaultPolicy at gateway
// boot, and children started without a policy of their own get that policy
// from Run or StartLocked. The kernel-level path-guard against C1/C2
// therefore depends on:
//   - The shell-guard regex in pkg/tools/shell.go (blocks `master.key` and
//     `credentials.json` literal tokens in commands)
//   - HardenGatewaySelf (pkg/sandbox/self_hardening_linux.go) preventing
//     same-uid /proc/<gateway>/environ reads
//   - The kernel sandbox itself (Landlock + seccomp) blocking arbitrary
//     filesystem traversal via syscalls outside DefaultPolicy
//
// Wiring DefaultChildPolicy into production via per-thread Landlock
// re-restriction is tracked as #884 (architectural follow-up re-homed from
// closed #156). The pattern is described in `RestrictCurrentThread`'s contract.
// Until that lands, this function exists for testing and to document the
// intended structure.
//
// Documents (does not close at the kernel layer): pentest items C1, C2.
func DefaultChildPolicy(
	homePath string,
	allowedPaths []string,
	allowedExecPaths []string,
	warnFn func(msg string, path string),
	bindPorts []uint16,
) SandboxPolicy {
	policy := DefaultPolicy(homePath, allowedPaths, allowedExecPaths, warnFn, bindPorts)
	if homePath == "" {
		return policy
	}
	cleanHome := filepath.Clean(homePath)

	// Strip the original $OMNIPUS_HOME RWX rule.
	filtered := policy.FilesystemRules[:0]
	for _, r := range policy.FilesystemRules {
		if filepath.Clean(r.Path) == cleanHome {
			continue
		}
		filtered = append(filtered, r)
	}
	policy.FilesystemRules = filtered

	entries, err := os.ReadDir(cleanHome)
	if err != nil {
		if warnFn != nil {
			warnFn("DefaultChildPolicy: cannot enumerate $OMNIPUS_HOME for carve-out", cleanHome)
		}
		return policy
	}

	// The BOOT set, not the combined one. DefaultChildPolicy runs without a
	// work dir, and the combined list includes the coarse `agents/` and
	// `workspaces/` roots whose exclusion is only meaningful relative to one.
	// Iterating the combined list here strips every agent's own home.
	secretSet := make(map[string]struct{}, len(SecretEntriesAlwaysRelative))
	for _, name := range SecretEntriesAlwaysRelative {
		secretSet[name] = struct{}{}
	}

	for _, e := range entries {
		name := e.Name()
		if _, isSecret := secretSet[name]; isSecret {
			continue
		}
		path := filepath.Join(cleanHome, name)
		if e.IsDir() {
			policy.FilesystemRules = append(policy.FilesystemRules, PathRule{
				Path:   path,
				Access: AccessRead | AccessWrite | AccessExecute,
			})
			continue
		}
		policy.FilesystemRules = append(policy.FilesystemRules, PathRule{
			Path:   path,
			Access: AccessRead | AccessWrite,
		})
	}
	return policy
}

// DefaultPolicy builds the workspace SandboxPolicy from the Omnipus home
// directory and an optional list of user-declared additional allowed paths.
// Implements FR-J-003 and FR-J-013 (user read wins, write unconditionally
// stripped on system-restricted paths).
//
// The returned policy grants:
//   - RWX on $OMNIPUS_HOME and /tmp (workspace + scratch)
//   - R on common system library and CA cert directories (/proc/self,
//     /lib, /lib64, /usr/lib, /usr/lib64, /usr/bin, /etc/ssl, /etc/ca-certificates,
//     /sys/devices/system/cpu) — gateway needs to read shared objects, DNS
//     resolver config, and TLS trust store at runtime.
//   - R-only on any user-declared path that overlaps SystemRestrictedPaths
//     (Write bit silently stripped, WARN logged via the provided warnFn).
//   - RW on any user-declared path that does NOT overlap system-restricted
//     paths.
//
// warnFn may be nil; when set, it is invoked once per stripped rule with a
// human-readable message. The gateway passes slog.Warn here so the message
// lands in the structured log alongside the sandbox.applied event.
//
// Duplicate paths are NOT deduplicated — Landlock silently accepts duplicates
// and takes the union of access rights per path.
//
// bindPorts populates SandboxPolicy.BindPortRules. Each uint16 entry becomes
// one NetPortRule. Pass nil (the historical caller default) to leave bind
// rules empty, which preserves pre-ABI-v4 behavior of unrestricted bind. The
// gateway expands cfg.Sandbox.DevServerPortRange into bindPorts so dev
// servers can bind their assigned port.
//
// ConnectPortRules are populated unconditionally with DefaultConnectPorts
// (#155 item 4 — default-deny outbound). On Landlock ABI v4+ this
// activates kernel-level enforcement: connect(2) to any port outside the
// allow-list returns EACCES. On older kernels the field is computed but not
// enforced (a boot-time WARN documents the degradation). Callers that need
// to extend or replace the connect-port set should call DefaultPolicy first
// and then mutate the returned policy's ConnectPortRules slice.
func DefaultPolicy(
	homePath string,
	allowedPaths []string,
	allowedExecPaths []string,
	warnFn func(msg string, path string),
	bindPorts []uint16,
) SandboxPolicy {
	return DefaultPolicyForModel(FilesystemModelConfined, homePath, allowedPaths, allowedExecPaths, warnFn, bindPorts)
}

// DefaultPolicyForModel is DefaultPolicy with the ADR-062 filesystem model
// selected explicitly. DefaultPolicy delegates here with FilesystemModelConfined,
// so the confined output is byte-identical to the pre-ADR-062 policy BY
// CONSTRUCTION rather than by a test that has to be remembered (spec FR-2.5).
// That structural guarantee is the safety net the whole change rests on: if
// confined can drift, nothing else in ADR-062 is safe to land.
//
// Under FilesystemModelOpen two rule groups are omitted entirely:
//
//   - readOnlySystem, because enumerating readable system paths is the defect
//     being removed. Both its bits go: dropping read while keeping execute
//     stops every child starting, since a binary cannot be mmap'd unreadable.
//   - allowedExecPaths, because execution is open and the operator no longer
//     has to predict where their toolchain lives. The config key stays valid
//     and simply stops mattering, so an operator who set it is not punished
//     for having done so.
//
// Everything else is unchanged: $OMNIPUS_HOME, /tmp, $TMPDIR, allowed_paths,
// /dev/null and /dev/shm keep exactly the access they had. Writes are confined
// under both models.
//
// This is the BOOT set. On Linux under the confined model it also carries
// confinedBootExtraReads (founder Q1 B), so there confined is the pre-ADR-062
// policy plus those three reads; DefaultPolicy still delegates here, so it and
// the confined model stay identical by construction. The per-turn policy
// built by DeriveKernelPolicy starts from basePolicyForModel and does not
// carry them.
func DefaultPolicyForModel(
	model FilesystemModel,
	homePath string,
	allowedPaths []string,
	allowedExecPaths []string,
	warnFn func(msg string, path string),
	bindPorts []uint16,
) SandboxPolicy {
	return DefaultBootPolicyForModel(model, homePath, allowedPaths, allowedExecPaths, warnFn, bindPorts, nil)
}

// DefaultBootPolicyForModel is DefaultPolicyForModel plus the Office preview
// startup grants (office-preview spec §3.8 BR-2.2, founder Q100 A). Only the
// gateway startup calls it with grants; DefaultPolicyForModel delegates here
// with startupGrants = nil, so no other caller can receive them, and
// basePolicyForModel (and with it DeriveKernelPolicy and every per-turn or
// tool policy) never sees them (BR-2.4).
//
// On Linux under the confined model each accepted grant becomes one
// read+execute rule, appended after every other rule in the order given; a
// path listed twice is granted once. Refusals reuse buildExecPathRules's
// rules (BR-2.3, see ClassifyStartupGrant): a refused entry gets no rule and
// one warning. The open model, macOS and Windows ignore startupGrants, so
// their result is identical to the result without it.
func DefaultBootPolicyForModel(
	model FilesystemModel,
	homePath string,
	allowedPaths []string,
	allowedExecPaths []string,
	warnFn func(msg string, path string),
	bindPorts []uint16,
	startupGrants []string,
) SandboxPolicy {
	policy := basePolicyForModel(model, homePath, allowedPaths, allowedExecPaths, warnFn, bindPorts)
	if model != FilesystemModelOpen && runtime.GOOS == "linux" {
		policy.FilesystemRules = append(policy.FilesystemRules, confinedBootExtraReads...)
		policy.FilesystemRules = append(policy.FilesystemRules,
			buildStartupGrantRules(startupGrants, WritableRoots(policy), warnFn)...)
	}
	return policy
}

// confinedBootExtraReads are the reads the Linux confined BOOT set adds
// (issue #1713, founder decision "Q1 B", 2026-11-18). Landlock domains stack,
// so a program started from a thread that carries the gateway's boot layer is
// refused anything the boot set lacks, whatever its own rules grant. They were
// measured (kernel 6.12, Landlock ABI 6) for the Office preview program that
// #2054 Stage 3 removed. They are kept unchanged: the built-in Chrome that
// draws Office page pictures also starts under this boot layer, and it has
// not been measured without them.
//
//   - /etc/passwd (read-file): user lookup by name.
//   - /usr/share/fonts (read-file + read-dir; a folder rule covers the tree):
//     refused, system fonts vanish: CJK lines render blank and named fonts are
//     substituted.
//   - /usr/local/share/fonts (the same, only where it exists): fonts installed
//     there are lost. A missing path is skipped at Apply like any other
//     missing system path (ENOENT).
//
// AccessRead only, never AccessExecute: these are data, and nothing here is
// loaded as code. The Linux backend drops the folder-only rights on the
// /etc/passwd file rule, so its effective grant is read-file.
//
// Measured as NOT needed, and deliberately left out: /etc/fonts (fontconfig's
// built-in defaults still find both font folders) and /etc/ld.so.cache (the
// loader falls back to its default library folders).
//
// One slice, consumed only by DefaultPolicyForModel: sec3 (per-thread boot
// coverage) treats the Q1 B reads as this single parameter. macOS and Windows
// do not use it, and the open model already reads everything.
var confinedBootExtraReads = []PathRule{
	{Path: "/etc/passwd", Access: AccessRead},
	{Path: "/usr/share/fonts", Access: AccessRead},
	{Path: "/usr/local/share/fonts", Access: AccessRead},
}

// basePolicyForModel builds the rules DefaultPolicyForModel and
// DeriveKernelPolicy share: everything described on DefaultPolicyForModel
// except confinedBootExtraReads, which belong to the boot set only.
func basePolicyForModel(
	model FilesystemModel,
	homePath string,
	allowedPaths []string,
	allowedExecPaths []string,
	warnFn func(msg string, path string),
	bindPorts []uint16,
) SandboxPolicy {
	open := model == FilesystemModelOpen
	rules := make([]PathRule, 0, max(16, len(allowedPaths)))

	// Agent home: full RWX on $OMNIPUS_HOME. This is where agents write
	// sessions, credentials, config, skills, and state.
	//
	// Worded "Agent home" rather than the older heading so it no longer trips
	// pkg/config's rename guard, which flags the retired agent-config
	// identifier that ADR renamed to .Home. That guard is keyed by file:line,
	// so the alternative was an allow-list entry going stale every time a line
	// above this one moves — it broke twice on this branch alone. Removing the
	// trigger is durable; maintaining a line number is not.
	if homePath != "" {
		rules = append(rules, PathRule{
			Path:   filepath.Clean(homePath),
			Access: AccessRead | AccessWrite | AccessExecute,
		})
	}

	// Scratch: /tmp is the POSIX convention for transient files. Agents,
	// exec tools, and temp-file helpers all write here.
	rules = append(rules, PathRule{
		Path:   "/tmp",
		Access: AccessRead | AccessWrite | AccessExecute,
	})

	// The PER-USER temp directory, which on macOS is NOT /tmp.
	//
	// os.TempDir() honours $TMPDIR, and on macOS that is a per-user directory
	// under /var/folders/<x>/<y>/T/. hardened_exec forwards TMPDIR to every
	// child (allowedChildEnvKeys), so without this rule a child is handed a
	// temp directory the policy denies: mktemp, npm, pip, git and `go build`
	// all fail with a bare "operation not permitted" that never mentions the
	// sandbox. Granting /tmp alone looks correct and fixes none of it.
	if tmpDir := filepath.Clean(os.TempDir()); tmpDir != "" && tmpDir != "/tmp" && filepath.IsAbs(tmpDir) {
		rules = append(rules, PathRule{
			Path:   tmpDir,
			Access: AccessRead | AccessWrite | AccessExecute,
		})
	}

	// Read-only system dependencies required by the gateway at runtime.
	// Missing paths (e.g. /lib64 on ARM64) are silently skipped by
	// Apply() with a warning log; the remaining rules still succeed.
	//
	// Every entry here is granted read AND execute and reaches the per-turn
	// policy too. The Q1 B reads (/etc/passwd and the font
	// folders) are deliberately NOT here: they are read-only, Linux-only and
	// boot-only — see confinedBootExtraReads.
	readOnlySystem := []string{
		"/proc", // Chromium needs /proc/sys/fs/inotify/* and /proc/<pid>/* across processes.
		"/proc/self",
		"/lib",
		"/lib64",
		"/usr/lib",
		"/usr/lib64",
		"/usr/bin",
		"/opt",              // Chromium and other vendor binaries (e.g. /opt/google/chrome) live here.
		"/etc/alternatives", // /usr/bin/google-chrome resolves through /etc/alternatives.
		"/etc/ssl",
		"/etc/ca-certificates",
		"/etc/resolv.conf",
		"/etc/hosts",
		"/etc/nsswitch.conf",
		"/sys/devices/system/cpu",
		"/dev/urandom", // RNG source used by libc, OpenSSL, Chromium, etc.
		"/dev/random",
	}
	if !open {
		for _, p := range readOnlySystem {
			rules = append(rules, PathRule{
				Path:   p,
				Access: AccessRead | AccessExecute, // exec bit lets dynamic loader mmap .so files
			})
		}
	}

	// Universally writable device files required by Chromium/headless tools
	// and any process that redirects stdio. /dev/null and /dev/shm are safe
	// to expose RW because they are well-known sinks/scratch areas, not real
	// hardware. Without these, browser.* tools fail with
	// "open /dev/null: permission denied" under the workspace+net profile.
	rules = append(rules,
		PathRule{Path: "/dev/null", Access: AccessRead | AccessWrite},
		PathRule{Path: "/dev/shm", Access: AccessRead | AccessWrite},
	)

	// User-declared additional paths (FR-J-013).
	for _, raw := range allowedPaths {
		if raw == "" {
			continue
		}
		// Expand ~ before anything else. The REST validator accepts "~/work"
		// and persists it, but this loop used to only Clean() it — leaving a
		// relative path in the policy. Landlock skipped it with a warning;
		// the Seatbelt renderer rejects a relative path outright, which fails
		// the render, fails Apply, and aborts boot with exit 78. An operator
		// whose config the product itself validated could not start.
		clean, expanded := expandUserPath(raw)
		if !expanded {
			if warnFn != nil {
				warnFn("Sandbox allowed path is not absolute and could not be expanded; skipping.", raw)
			}
			continue
		}
		if isSystemRestricted(clean) {
			// Strip Write bit — user intent (read) is preserved, but
			// write access to /etc, /proc, /sys, /dev, /boot, /root and
			// their children is unconditionally denied.
			if warnFn != nil {
				warnFn(
					"User sandbox policy allows read on restricted system path; write access is still denied.",
					clean,
				)
			}
			rules = append(rules, PathRule{
				Path:   clean,
				Access: AccessRead,
			})
			continue
		}
		rules = append(rules, PathRule{
			Path:   clean,
			Access: AccessRead | AccessWrite,
		})
	}

	// Execute-capable toolchain paths (config: sandbox.allowed_exec_paths).
	//
	// These pair read with execute and deliberately withhold write. (The
	// readOnlySystem loop above also grants read+exec; what is unique here is
	// that these paths are operator-configurable.) Without them an agent
	// cannot run anything
	// installed outside the system binary directories — Homebrew, fnm/nvm,
	// cargo, pyenv — which on a developer machine is nearly every tool it needs.
	//
	// The read+exec-without-write shape is what makes this safe: the kernel
	// denies writes to these directories regardless of Unix ownership, so the
	// agent cannot drop a binary into one and execute it. buildExecPathRule
	// hard-codes the access bits so a future edit cannot widen them by
	// extending a shared loop.
	//
	// The writable set is derived from the rules ACTUALLY granted above, not
	// from allowedPaths alone. $OMNIPUS_HOME, /tmp and $TMPDIR are granted RWX
	// unconditionally, so checking only the operator's list let an exec grant
	// on (say) /tmp/toolchain through — producing exactly the writable AND
	// executable directory this guard exists to prevent.
	writableRoots := make([]string, 0, len(rules))
	for _, r := range rules {
		if r.Access&AccessWrite != 0 {
			writableRoots = append(writableRoots, r.Path)
		}
	}
	if !open {
		rules = append(rules, buildExecPathRules(allowedExecPaths, writableRoots, warnFn)...)
	}

	var bindRules []NetPortRule
	if len(bindPorts) > 0 {
		bindRules = make([]NetPortRule, 0, len(bindPorts))
		for _, p := range bindPorts {
			bindRules = append(bindRules, NetPortRule{Port: p})
		}
	}

	// #155 (item 4): default-deny outbound TCP via Landlock
	// NET_CONNECT_TCP. The kernel installs the allow-list once and inherits
	// it to every child forked from the restricted thread, so a hardened-
	// exec child issuing raw socket()+connect() to e.g. 127.0.0.1:1 is
	// denied at the kernel layer rather than reaching the network stack.
	// We allocate a fresh slice (not aliased to DefaultConnectPorts) so a
	// caller mutating policy.ConnectPortRules cannot pollute the package-
	// level baseline used by future DefaultPolicy() invocations.
	connectRules := make([]NetPortRule, 0, len(DefaultConnectPorts))
	for _, p := range DefaultConnectPorts {
		connectRules = append(connectRules, NetPortRule{Port: p})
	}

	return SandboxPolicy{
		FilesystemRules:   rules,
		BindPortRules:     bindRules,
		ConnectPortRules:  connectRules,
		InheritToChildren: true,
		ReadsOpen:         open,
		ExecOpen:          open,

		// Populated under BOTH models. The exposure these close — a child
		// reading the live bearer token, or writing config.json to turn the
		// sandbox off on the next boot — exists in shipped code today and is
		// not introduced by the open model. Gating the fix on the model would
		// leave it alive behind confined, which is where an operator would
		// least expect it (spec FR-9.4).
		DeniedPaths: SecretPaths(homePath),

		// Backup copies, as PREFIXES. Set HERE rather than only in
		// DeriveKernelPolicy so the BOOT profile carries it too: a child that
		// runs without a registered per-turn policy falls back to this one, and
		// the gateway writes config.json.bak-<ts> whenever a migration rewrites
		// the config — which is a boot-time event as much as a turn-time one.
		// SecretPaths above can only name the backups that already exist.
		DeniedPathPrefixes: SecretBackupPathPrefixes(homePath),
	}
}

// SandboxBackend is the interface for platform-specific sandbox enforcement.
type SandboxBackend interface {
	Name() string
	Available() bool
	Apply(policy SandboxPolicy) error
	ApplyToCmd(cmd *exec.Cmd, policy SandboxPolicy) error
}

// ABIResult describes Landlock ABI detection results.
type ABIResult struct {
	Available bool
	Version   int
	Features  []string
}

// DetectLandlockABI returns ABI information based on a probed or mocked ABI version.
// Pass 0 for unavailable, 1-N for specific ABI versions.
//
// Each per-ABI gate matches the kernel header (include/uapi/linux/landlock.h
// at v6.10) — REFER is ABI v2 (kernel 5.19), TRUNCATE is ABI v3 (kernel 6.2),
// NET_BIND_TCP / NET_CONNECT_TCP are ABI v4 (kernel 6.7), IOCTL_DEV is ABI v5
// (kernel 6.10) — matching the same per-ABI gates
// landlock_abi_rights.go::landlockRightsForABI uses for the ruleset attr, so the
// status endpoint's feature list never claims a capability the ruleset
// does not also request.
func DetectLandlockABI(abiVersion int) ABIResult {
	if abiVersion <= 0 {
		return ABIResult{Available: false, Version: 0}
	}

	features := []string{
		"EXECUTE", "WRITE_FILE", "READ_FILE", "READ_DIR",
		"REMOVE_DIR", "REMOVE_FILE", "MAKE_CHAR", "MAKE_DIR",
		"MAKE_REG", "MAKE_SOCK", "MAKE_FIFO", "MAKE_BLOCK",
		"MAKE_SYM",
	}
	if abiVersion >= 2 {
		features = append(features, "REFER")
	}
	if abiVersion >= 3 {
		features = append(features, "TRUNCATE")
	}
	if abiVersion >= 4 {
		features = append(features, "NET_BIND_TCP", "NET_CONNECT_TCP")
	}
	if abiVersion >= 5 {
		features = append(features, "IOCTL_DEV")
	}

	return ABIResult{
		Available: true,
		Version:   abiVersion,
		Features:  features,
	}
}

// BlockedSyscall pairs a syscall name with its Linux syscall number.
// This is the single source of truth for blocked syscalls — both name-based
// queries and numeric BPF filters derive from this list.
type BlockedSyscall struct {
	Name string
	Nr   uint32 // Linux amd64 syscall number; 0 on non-Linux (populated by seccomp_linux.go)
}

// blockedSyscallNames is the canonical list of blocked syscall names.
// Platform-specific code (seccomp_linux.go) populates Nr values.
var blockedSyscallNames = []string{
	"ptrace",
	"mount",
	"umount2",
	"init_module",
	"finit_module",
	"create_module",
	"delete_module",
	"reboot",
	"swapon",
	"swapoff",
	"pivot_root",
	"kexec_load",
	"kexec_file_load",
	"bpf",
	"perf_event_open",
}

// SeccompProgram represents an assembled seccomp BPF filter program.
type SeccompProgram struct {
	syscalls []BlockedSyscall
	useTSync bool
	// mode controls the BPF return action for blocked syscalls. In
	// ModeEnforce, the filter returns SECCOMP_RET_ERRNO(EPERM) — the
	// syscall fails with EPERM and the process continues. In
	// ModePermissive, the filter returns SECCOMP_RET_LOG — the syscall
	// proceeds to the kernel but an entry is written to the audit log.
	// RET_LOG has been in the kernel since 4.14 so it is always available
	// on our 5.13+ support floor.
	mode Mode
}

// BuildSeccompProgram assembles the seccomp BPF program with all blocked syscalls.
// The program blocks privilege-escalation syscalls with EPERM (not SIGKILL).
func BuildSeccompProgram() *SeccompProgram {
	return BuildSeccompProgramWithMode(ModeEnforce)
}

// BuildSeccompProgramWithMode is the mode-aware variant. ModeEnforce produces
// the same program as BuildSeccompProgram. ModePermissive produces a program
// that logs denied syscalls via SECCOMP_RET_LOG but lets them proceed.
// ModeOff is rejected — callers must not install any seccomp program when
// the sandbox is off.
func BuildSeccompProgramWithMode(mode Mode) *SeccompProgram {
	syscalls := make([]BlockedSyscall, len(blockedSyscallNames))
	for i, name := range blockedSyscallNames {
		syscalls[i] = BlockedSyscall{Name: name}
	}
	return &SeccompProgram{syscalls: syscalls, useTSync: true, mode: mode}
}

// Mode returns the effective mode of the program. ModeEnforce when the
// program was built without an explicit mode.
func (sp *SeccompProgram) Mode() Mode {
	if sp == nil || sp.mode == "" {
		return ModeEnforce
	}
	return sp.mode
}

// BlockedSyscalls returns the list of blocked syscalls.
func (sp *SeccompProgram) BlockedSyscalls() []BlockedSyscall {
	return sp.syscalls
}

// allowedEntry pairs a path with its permitted access flags.
type allowedEntry struct {
	path   string
	access uint64
}

// FallbackBackend provides application-level path checking when kernel
// sandboxing is unavailable.
type FallbackBackend struct {
	entries []allowedEntry
}

// NewFallbackBackend creates a FallbackBackend.
func NewFallbackBackend() *FallbackBackend {
	return &FallbackBackend{}
}

func (f *FallbackBackend) Name() string    { return "fallback" }
func (f *FallbackBackend) Available() bool { return true }

// Apply records allowed paths and their access flags for application-level enforcement.
// Each path is canonicalized via canonicalizePath (which resolves symlinks with
// filepath.EvalSymlinks) so that macOS /var → /private/var symlinks and similar
// platform conventions are normalized before storage. This keeps CheckPath
// comparisons correct when the OS returns a different representation of the same path.
func (f *FallbackBackend) Apply(policy SandboxPolicy) error {
	f.entries = nil
	for _, rule := range policy.FilesystemRules {
		canonical, err := canonicalizePath(rule.Path)
		if err != nil {
			return fmt.Errorf("sandbox fallback: cannot resolve path %q: %w", rule.Path, err)
		}
		f.entries = append(f.entries, allowedEntry{path: canonical, access: rule.Access})
	}
	return nil
}

// ApplyToCmd injects sandbox policy as environment variables on the child
// process. This is the application-level counterpart to Landlock/seccomp: when
// kernel sandboxing is unavailable (non-Linux platforms, Linux < 5.13, Termux,
// etc.), cooperative child processes (such as Omnipus helper scripts) can read
// OMNIPUS_SANDBOX_PATHS and self-enforce path restrictions.
//
// Threat model: this mechanism ONLY covers cooperative processes. Arbitrary
// uncooperative binaries are NOT contained — that requires kernel enforcement
// (SEC-01 Landlock). This fulfills ADR W-1 by replacing the previous no-op
// with a real mechanism, while documenting the gap that Landlock closes on
// supported kernels.
//
// The filesystem rules are resolved to absolute paths before being passed to
// the child so that relative workspace paths remain meaningful across cwd
// changes inside the child process.
func (f *FallbackBackend) ApplyToCmd(cmd *exec.Cmd, pol SandboxPolicy) error {
	if cmd == nil {
		return fmt.Errorf("sandbox fallback: nil cmd")
	}
	if len(pol.FilesystemRules) == 0 {
		return nil
	}
	paths := make([]string, 0, len(pol.FilesystemRules))
	for _, rule := range pol.FilesystemRules {
		abs, err := filepath.Abs(rule.Path)
		if err != nil {
			return fmt.Errorf("sandbox fallback: cannot resolve path %q: %w", rule.Path, err)
		}
		paths = append(paths, abs)
	}
	// Inherit existing env if the caller has not populated it yet. This matches
	// the stdlib convention where a nil Env means "use os.Environ()".
	if cmd.Env == nil {
		cmd.Env = os.Environ()
	}
	cmd.Env = append(cmd.Env,
		"OMNIPUS_SANDBOX_MODE=fallback",
		"OMNIPUS_SANDBOX_PATHS="+strings.Join(paths, string(os.PathListSeparator)),
	)
	return nil
}

// CheckPath verifies that path is under one of the allowed paths (ignoring access flags).
func (f *FallbackBackend) CheckPath(path string) error {
	resolved, err := canonicalizePath(path)
	if err != nil {
		return fmt.Errorf("sandbox fallback: cannot resolve path %q: %w", path, err)
	}
	for _, entry := range f.entries {
		if pathIsUnder(resolved, entry.path) {
			return nil
		}
	}
	return fmt.Errorf("sandbox fallback: path %q is outside allowed paths", path)
}

// CheckPathAccess verifies that path is under an allowed path with the requested access flags.
func (f *FallbackBackend) CheckPathAccess(path string, access uint64) error {
	resolved, err := canonicalizePath(path)
	if err != nil {
		return fmt.Errorf("sandbox fallback: cannot resolve path %q: %w", path, err)
	}
	for _, entry := range f.entries {
		if pathIsUnder(resolved, entry.path) && (entry.access&access) == access {
			return nil
		}
	}
	return fmt.Errorf("sandbox fallback: path %q is outside allowed paths or lacks required access", path)
}

// canonicalizePath resolves a path to its absolute, symlink-free form.
// This is necessary on macOS where t.TempDir() returns /var/folders/... but
// /var is a symlink to /private/var. Without canonicalization, an allowlist
// entry stored as /var/folders/... would not match the resolved path
// /private/var/folders/... returned by EvalSymlinks on the input.
//
// When the path does not yet exist (e.g. a file being created), EvalSymlinks
// fails. In that case the nearest existing ancestor is resolved and the
// remaining path components are appended. This preserves correctness for
// pre-creation checks while still normalizing the ancestor portion.
func canonicalizePath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err == nil {
		return resolved, nil
	}
	// Path does not fully exist yet (file being created, or deep missing tree).
	// Walk up the ancestor chain until we find an existing component, resolve
	// symlinks on that ancestor, then rejoin the remaining tail path segments.
	// This ensures that /var/folders/x/y/z correctly resolves to
	// /private/var/folders/x/y/z on macOS even when x/y/z don't exist yet.
	tail := []string{}
	current := abs
	for {
		parent := filepath.Dir(current)
		if parent == current {
			// Hit the filesystem root without finding any existing ancestor.
			return "", fmt.Errorf("canonicalizePath: no existing ancestor found for %q", abs)
		}
		tail = append([]string{filepath.Base(current)}, tail...)
		current = parent
		resolvedParent, parentErr := filepath.EvalSymlinks(current)
		if parentErr == nil {
			// Found the deepest existing ancestor; rejoin the tail.
			result := resolvedParent
			for _, seg := range tail {
				result = filepath.Join(result, seg)
			}
			return result, nil
		}
	}
}

// pathIsUnder checks if child is under or equal to parent directory. It is
// robust to trailing separators on EITHER argument: a future caller that
// forgets to filepath.Clean must not trip the equality check (all current
// callers Clean their inputs, so this is latent — kept correct anyway).
func pathIsUnder(child, parent string) bool {
	// Tolerate trailing separators without a full filepath.Clean — cheap:
	// TrimSuffix does not allocate when there is nothing to trim, and this
	// keeps the hot path (callers already pass Clean paths) branch-free.
	child = strings.TrimSuffix(child, string(filepath.Separator))
	parent = strings.TrimSuffix(parent, string(filepath.Separator))
	if child == parent {
		return true
	}
	return strings.HasPrefix(child, parent+string(filepath.Separator))
}

// Status describes the active sandbox configuration for operator reporting.
//
// Important distinction between "capability" and "enforcement":
//   - Capable means the backend CAN provide kernel-level enforcement if
//     Apply() is called and seccomp is installed.
//   - Enforcing means Apply() has actually run successfully on the current
//     process and seccomp has been installed.
//
// The fields split the state so the UI cannot mistake capability for runtime
// enforcement. This matters: an earlier version of this type conflated the
// two and would report "Seccomp enabled" whenever Landlock was capable, even
// though neither had ever been installed on the Omnipus process.
type Status struct {
	Backend          string   `json:"backend"`
	Available        bool     `json:"available"`
	KernelLevel      bool     `json:"kernel_level"`
	ABIVersion       int      `json:"abi_version,omitempty"`
	BlockedSyscalls  []string `json:"blocked_syscalls,omitempty"`
	SeccompEnabled   bool     `json:"seccomp_enabled"`
	LandlockFeatures []string `json:"landlock_features,omitempty"`
	// PolicyApplied reports whether Apply() has successfully run on the
	// current process. When false, the Landlock/seccomp capability is
	// available but not actively enforcing — see the package comment for
	// the wiring status.
	PolicyApplied bool `json:"policy_applied"`
	// FilesystemModel reports which ADR-062 model is active ("confined" or
	// "open"). Surfaced because the two are indistinguishable from outside:
	// a successful read tells an operator nothing about whether the model is
	// open or the path merely happened to be on the enumerated list.
	FilesystemModel FilesystemModel `json:"filesystem_model,omitempty"`
	// Mode is the effective sandbox mode ("enforce", "permissive", "off").
	// Empty string means the caller has not set the mode (e.g. describe was
	// called before Apply wiring was done).
	Mode Mode `json:"mode,omitempty"`
	// DisabledBy is populated when Mode == ModeOff to explain why the
	// sandbox was disabled: "cli_flag" (--sandbox=off), "config"
	// (gateway.sandbox.mode = "off"), or "kernel_unsupported" (no fallback
	// path, kernel too old). Empty when the sandbox is active.
	DisabledBy string `json:"disabled_by,omitempty"`
	// LandlockEnforced and SeccompEnforced are distinct from PolicyApplied
	// to make permissive-mode state readable: in permissive mode on a pre-
	// 6.12 kernel, policy is computed and logged but nothing is actually
	// enforced by the kernel. Clients that need to know "is this process
	// actually locked down" should check both.
	LandlockEnforced bool `json:"landlock_enforced,omitempty"`
	SeccompEnforced  bool `json:"seccomp_enforced,omitempty"`
	// AuditOnly is true when the sandbox is installed in audit/log-only mode
	// (permissive on a kernel without native permissive-Landlock support).
	AuditOnly bool `json:"audit_only,omitempty"`
	// Notes carries operator-facing explanations of the current state, such
	// as "sandbox not applied at startup" or "kernel older than 5.13". It
	// is empty when everything is healthy.
	Notes []string `json:"notes,omitempty"`
}

// abiReporter is implemented by backends that expose a Landlock ABI version
// (i.e. LinuxBackend). Declared at package scope so DescribeBackend and tests
// can share the interface.
type abiReporter interface {
	ABIVersion() int
}

// policyApplyReporter is implemented by backends that track whether their
// Apply() method has been called successfully. Used by DescribeBackend to
// distinguish capability from runtime enforcement.
type policyApplyReporter interface {
	PolicyApplied() bool
}

// ApplyState captures the gateway's Sprint-J boot-time decisions about the
// sandbox so the status endpoint can reflect them: which mode is effective,
// whether Apply/Install actually ran (not just whether they would have
// succeeded), whether the kernel degraded permissive to audit-only, and why
// the sandbox was disabled. Populated by the gateway's sandbox-apply step
// and read by DescribeBackendWithState.
type ApplyState struct {
	// Mode is the resolved sandbox mode for this process lifetime.
	Mode Mode
	// DisabledBy is set when Mode == ModeOff: "cli_flag", "config", or
	// "kernel_unsupported". Empty otherwise.
	DisabledBy string
	// LandlockEnforced is true when Apply() was invoked in enforce mode on
	// a kernel that actually enforces restrictions. False in permissive
	// mode (on current kernels that lack native permissive Landlock) and
	// when the sandbox is disabled.
	LandlockEnforced bool
	// SeccompEnforced is true when Install() was invoked with
	// SECCOMP_RET_ERRNO. False when mode=permissive (RET_LOG) or disabled.
	SeccompEnforced bool
	// AuditOnly captures the permissive-on-old-kernel degradation (policy
	// is computed and logged, but not enforced by the kernel).
	AuditOnly bool
	// ExtraNotes carries gateway-level notes that don't originate from the
	// backend itself (e.g. "permissive mode degraded to audit-only on
	// kernel 6.8").
	ExtraNotes []string
	// FilesystemModel is the resolved ADR-062 model for this process
	// lifetime. It is gateway-level state for the same reason Mode is: the
	// backend renders the model but does not choose it.
	FilesystemModel FilesystemModel
}

// DescribeBackend returns the operator-facing status of the given backend.
// It uses type assertions against narrow interfaces (abiReporter,
// policyApplyReporter) so this function stays build-tag free and forward-
// compatible with future kernel backends (Windows Job Objects, BSD pledge).
//
// The returned Status distinguishes capability from enforcement:
//   - KernelLevel=true means the backend CAN apply kernel policy.
//   - PolicyApplied=true means Apply() has actually run on this process.
//
// When the backend is capable but Apply has not been called, PolicyApplied
// is false and a note is added to Notes to surface the gap to operators.
//
// Callers who have also invoked Install() and know the effective Mode
// should prefer DescribeBackendWithState, which reflects mode and
// DisabledBy in the response.
func DescribeBackend(backend SandboxBackend) Status {
	return DescribeBackendWithState(backend, ApplyState{})
}

// DescribeBackendWithState is DescribeBackend extended with gateway-level
// state (mode, disabled_by, landlock_enforced, seccomp_enforced, audit_only,
// extra notes). The gateway owns this state because it orchestrates Apply()
// and Install() and knows whether the operator asked for enforce/permissive/off.
//
// When state.Mode is empty (zero value), the function degrades to the
// legacy DescribeBackend output for backward compatibility.
func DescribeBackendWithState(backend SandboxBackend, state ApplyState) Status {
	if backend == nil {
		return Status{Backend: "none", Available: false}
	}
	status := Status{
		Backend:         backend.Name(),
		Available:       backend.Available(),
		Mode:            state.Mode,
		DisabledBy:      state.DisabledBy,
		AuditOnly:       state.AuditOnly,
		FilesystemModel: state.FilesystemModel,
	}

	rep, ok := backend.(abiReporter)
	if !ok {
		// No Landlock ABI to report. That is NOT the same as "no kernel
		// enforcement": the macOS Seatbelt backend confines every child in the
		// kernel and simply has no versioned ABI to expose. Reporting it here
		// as a non-kernel backend told operators `kernel_level: false,
		// policy_applied: false` while their children were in fact confined —
		// the inverse of the truth, and exactly as misleading as the opposite
		// error would be.
		if confiner, isConfiner := backend.(KernelChildConfiner); isConfiner && confiner.ConfinesChildren() {
			status.KernelLevel = true
			status.PolicyApplied = confiner.PolicyApplied()
			// ABIVersion stays 0 and LandlockFeatures/BlockedSyscalls stay
			// empty: those are Landlock-specific and have no Seatbelt analogue.
			// A consumer must not read ABIVersion == 0 as "not kernel-level".
			//
			// The same "why isn't it applied" explanation the Landlock path
			// gives. This branch returns early, so before it shared the helper
			// an operator on macOS with the sandbox off saw a kernel-capable
			// backend reporting policy_applied=false and NO reason for it —
			// while the identical state on Linux said "operator choice". Same
			// question, same answer, regardless of platform.
			if !status.PolicyApplied {
				status.Notes = append(status.Notes, notAppliedNote(state.DisabledBy))
			}
			if len(state.ExtraNotes) > 0 {
				status.Notes = append(status.Notes, state.ExtraNotes...)
			}
			return status
		}

		// Genuinely non-kernel backend (e.g. FallbackBackend). KernelLevel
		// stays false. Preserve any gateway-level notes (e.g. "kernel too old").
		if len(state.ExtraNotes) > 0 {
			status.Notes = append(status.Notes, state.ExtraNotes...)
		}
		return status
	}

	// Capable of kernel-level enforcement.
	status.KernelLevel = true
	status.ABIVersion = rep.ABIVersion()
	status.LandlockFeatures = DetectLandlockABI(status.ABIVersion).Features
	status.BlockedSyscalls = append([]string(nil), blockedSyscallNames...)

	// Distinguish capability from enforcement. A backend that tracks its
	// own applied state wins; otherwise conservatively assume not applied.
	applied, hasApplied := backend.(policyApplyReporter)
	if hasApplied && applied.PolicyApplied() {
		status.PolicyApplied = true
		switch state.Mode {
		case ModeEnforce:
			// Kernel-enforced on both axes.
			status.SeccompEnabled = true
			status.LandlockEnforced = true
			status.SeccompEnforced = true
		case ModePermissive:
			// Policy computed and logged, not enforced. Operators
			// care about the distinction when checking
			// /api/v1/security/sandbox-status.
			status.SeccompEnabled = true // seccomp filter is installed (RET_LOG)
			status.LandlockEnforced = state.LandlockEnforced
			status.SeccompEnforced = state.SeccompEnforced
		case "":
			// Legacy caller (DescribeBackend without state).
			// Preserve the pre-Sprint-J contract: when the backend
			// reports PolicyApplied, seccomp is reported enabled
			// because historically Apply and Install ran together.
			status.SeccompEnabled = true
			status.LandlockEnforced = true
			status.SeccompEnforced = true
		default:
			// Explicit mode other than enforce/permissive with
			// PolicyApplied=true is surprising but should not crash.
			status.SeccompEnabled = state.SeccompEnforced
			status.LandlockEnforced = state.LandlockEnforced
			status.SeccompEnforced = state.SeccompEnforced
		}
	} else {
		status.PolicyApplied = false
		status.SeccompEnabled = false
		// Phrase the note differently depending on WHY the kernel sandbox
		// isn't active. An operator who passed --sandbox=off is deliberately
		// disabling enforcement; surfacing the scary "Apply has not been
		// called" warning in that case implies the gateway is misconfigured
		// when the operator explicitly chose this state. Reserve the gap
		// warning for the unexpected-disabled case (DisabledBy empty), which
		// really does mean Apply failed or wasn't wired.
		status.Notes = append(status.Notes, notAppliedNote(state.DisabledBy))
	}

	if len(state.ExtraNotes) > 0 {
		status.Notes = append(status.Notes, state.ExtraNotes...)
	}
	return status
}

// SelectBackend detects platform capabilities and returns the highest-capability
// sandbox backend available, along with its name.
func SelectBackend() (SandboxBackend, string) {
	return selectBackendPlatform()
}

// ProbeLandlockABI probes the actual kernel for Landlock ABI version.
// Returns 0 if unavailable. Platform-specific implementation in sandbox_linux.go.
func ProbeLandlockABI() int {
	return probeLandlockABIPlatform()
}

// notAppliedNote explains, in operator terms, why a kernel-CAPABLE backend is
// not currently enforcing. Shared by the Landlock and Seatbelt paths so the two
// cannot answer the same question differently.
//
// The phrasing turns on WHY. An operator who passed --sandbox=off chose this
// state, and showing them the alarming "Apply() has not been called" implies a
// misconfiguration they did not make. That warning is reserved for the case with
// no DisabledBy marker, which really does mean Apply failed or was never wired.
func notAppliedNote(disabledBy string) string {
	switch disabledBy {
	case "cli_flag":
		return "Sandbox disabled via --sandbox CLI flag (operator choice). Pass --sandbox=enforce or set gateway.sandbox.mode to re-enable."
	case "config":
		return "Sandbox disabled via gateway.sandbox.mode=off in config.json (operator choice)."
	default:
		return "sandbox backend is capable of kernel-level enforcement but Apply() has not been called on the Omnipus process; child processes are not currently restricted"
	}
}
