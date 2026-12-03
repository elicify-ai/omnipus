package omnpkg

// Connector (MCP server) cleaning for bundles (#1094 slice B4; spec
// /workspace/logs/1094/spec-b4-connectors.md "Connector field table",
// Rule T, "Flagged argument names", "Placeholder", B4C-03..05, B4C-14).
// Pure code: it reads one config.MCPServerConfig value and never opens a
// file, the credential store or the env_file.
//
// What is guaranteed and what is only heuristic (grill finding B4-G11):
//   - Guaranteed: env and header values (literal or by reference), the
//     reference strings themselves, the env_file path, URL user-info, URL
//     query values and the URL fragment never reach the record, nor does a
//     field the server's transport does not use (B4C-27).
//   - Heuristic, disclosed: URL host and path segments, the start command
//     and its arguments are cleaned by pattern (Rule T and the flagged-name
//     rule); short, letters-only, digits-only or host-label secrets can
//     survive. Percent-encoded text is checked as written, never decoded.
//
// The record is a separate type with explicit fields, so a field added to
// config.MCPServerConfig never travels until someone adds it here; the
// field table and its coverage test make that a decision.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// ConnectorRecordSchema is the connector.json schema this build writes.
const ConnectorRecordSchema = 1

// RemovedPlaceholder replaces a removed value: never a hash, prefix or
// length of the value.
const RemovedPlaceholder = "REMOVED"

// ConnectorLeftOutNotCarried is the left_out reason of a connector that does
// not travel at all: no usable transport (B4C-27) or an address the reader
// would refuse. (The start command never leaves a connector out: CA ruling
// 17, founder Q3, 2026-12-03.)
const ConnectorLeftOutNotCarried = "not_carried"

// Transports the manager runs (pkg/mcp/manager.go).
const (
	ConnectorTypeStdio = "stdio"
	ConnectorTypeSSE   = "sse"
	ConnectorTypeHTTP  = "http"
)

// ConnectorRecord is connector.json inside a bundle.
type ConnectorRecord struct { // not-wire-format: bundle payload read only by the engine, like agent.json
	Schema          int      `json:"schema"`
	Name            string   `json:"name"`
	Type            string   `json:"type"`
	Deferred        *bool    `json:"deferred,omitempty"`
	EnabledAtSource bool     `json:"enabled_at_source"`
	Command         string   `json:"command,omitempty"`
	Args            []string `json:"args,omitempty"`
	URL             string   `json:"url,omitempty"`
	EnvNames        []string `json:"env_names"`
	HeaderNames     []string `json:"header_names"`
}

// ConnectorURLCleaning reports what CleanConnectorURL removed.
type ConnectorURLCleaning struct {
	UserinfoRemoved     bool     `json:"userinfo_removed,omitempty"`
	QueryNamesRemoved   []string `json:"query_names_removed,omitempty"` // names whose values became REMOVED
	FragmentRemoved     bool     `json:"fragment_removed,omitempty"`
	PathSegmentsRemoved int      `json:"path_segments_removed,omitempty"` // token-looking path segments and bare query parts
	HasPath             bool     `json:"has_path,omitempty"`              // a path other than "/" (address-check disclosure)
}

// ConnectorCleaning reports what CleanConnector removed or refused; the
// connector kind turns it into left_out rows and the disclosure.
type ConnectorCleaning struct {
	LeftOut        bool                 `json:"left_out,omitempty"`
	LeftOutReason  string               `json:"left_out_reason,omitempty"` // ConnectorLeftOut*
	LeftOutDetail  string               `json:"left_out_detail,omitempty"` // which part: url, transport
	URL            ConnectorURLCleaning `json:"url"`
	ArgsRemoved    int                  `json:"args_removed,omitempty"`
	CommandRemoved int                  `json:"command_removed,omitempty"` // words of the command replaced (CA ruling 18.2)
	EnvFileDropped bool                 `json:"env_file_dropped,omitempty"`
	AddressCheck   bool                 `json:"address_check,omitempty"` // URL (host included), command or arguments present (B4C-06)
	RemovedKeys    []string             `json:"removed_keys,omitempty"`  // where REMOVED was written (ConnectorRemovedKeys)
}

// ConnectorField is one row of the connector field table.
type ConnectorField struct {
	Field      string // config.MCPServerConfig field name
	Secret     bool   // its values never travel
	Guaranteed bool   // the export rule is a guarantee, not a pattern
	Rule       string
}

// ConnectorFieldTable is the spec's field table, one row per
// config.MCPServerConfig field (B4C-03).
var ConnectorFieldTable = []ConnectorField{
	{Field: "Enabled", Rule: "travels as enabled_at_source; import always writes false"},
	{Field: "Deferred", Rule: "travels; null stays absent"},
	{Field: "Command", Rule: "stdio only; travels as its program name (base name), its words cleaned by the argument rule"},
	{Field: "Args", Rule: "stdio only; flagged-name values and token-looking values become REMOVED"},
	{Field: "Env", Secret: true, Guaranteed: true, Rule: "stdio only; names only (env_names)"},
	{Field: "EnvRefs", Secret: true, Guaranteed: true, Rule: "stdio only; names only (env_names); ref strings never travel"},
	{Field: "EnvFile", Secret: true, Guaranteed: true, Rule: "dropped; left_out host_path"},
	{Field: "Type", Rule: "written explicitly; empty derived as the MCP manager does; neither URL nor command: not carried"},
	{Field: "URL", Rule: "sse/http only; user-info, query values and fragment removed (guaranteed); token-looking path segments REMOVED"},
	{Field: "Headers", Secret: true, Guaranteed: true, Rule: "sse/http only; names only (header_names)"},
	{Field: "HeaderRefs", Secret: true, Guaranteed: true, Rule: "sse/http only; names only (header_names); ref strings never travel"},
}

// connectorFieldCoverage compares the fields of t with the table: missing are
// struct fields without a row, unknown are rows naming no field.
func connectorFieldCoverage(t reflect.Type) (missing, unknown []string) {
	rows := map[string]bool{}
	for _, r := range ConnectorFieldTable {
		rows[r.Field] = true
	}
	fields := map[string]bool{}
	for i := 0; i < t.NumField(); i++ {
		name := t.Field(i).Name
		fields[name] = true
		if !rows[name] {
			missing = append(missing, name)
		}
	}
	for _, r := range ConnectorFieldTable {
		if !fields[r.Field] {
			unknown = append(unknown, r.Field)
		}
	}
	return missing, unknown
}

// LooksLikeToken is Rule T: only A-Z a-z 0-9 - _, and (a) at least 16
// characters with a letter and a digit, or (b) at least 8 characters with a
// letter and a digit and no - or _, or (c) at least 32 hex digits.
func LooksLikeToken(s string) bool {
	var letter, digit, sep, hexOnly = false, false, false, true
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digit = true
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			letter = true
			if (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
				hexOnly = false
			}
		case r == '-' || r == '_':
			sep = true
			hexOnly = false
		default:
			return false
		}
	}
	n := len(s)
	switch {
	case n >= 16 && letter && digit:
		return true
	case n >= 8 && letter && digit && !sep:
		return true
	case n >= 32 && hexOnly:
		return true
	}
	return false
}

// LooksLikePathToken is the rule for URL path segments and bare query parts
// (spec r4, CA point 18 Q-CA-1 A: the ADR D-E4 rule, literally): only
// A-Z a-z 0-9 - _, and at least 16 characters (any mix, letters only
// included), or at least 8 characters with a letter and a digit (separators
// allowed). Nothing is decoded. Argument values use LooksLikeToken instead.
func LooksLikePathToken(s string) bool {
	var letter, digit bool
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digit = true
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			letter = true
		case r == '-' || r == '_':
		default:
			return false
		}
	}
	return len(s) >= 16 || (len(s) >= 8 && letter && digit)
}

var flaggedArgWords = map[string]bool{
	"token": true, "key": true, "secret": true, "password": true, "passwd": true, "pass": true,
	"auth": true, "bearer": true, "credential": true, "credentials": true, "apikey": true, "pat": true,
}

// flaggedArgName reports whether an option's name (leading dashes removed,
// cut at the first '=') has a flagged word as a whole part, split on - and _.
func flaggedArgName(arg string) bool {
	name := strings.TrimLeft(arg, "-")
	if i := strings.IndexByte(name, '='); i >= 0 {
		name = name[:i]
	}
	for _, part := range strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' }) {
		if flaggedArgWords[strings.ToLower(part)] {
			return true
		}
	}
	return false
}

// CleanConnectorArgs applies the argument rule and returns a new slice and
// the number of values replaced. A flagged option's value (after '=', or the
// next argument unless it starts with '-') becomes REMOVED; a token-looking
// positional argument, or token-looking value after '=' of any option,
// becomes REMOVED; the sign-in part of an argument (or option value) that is
// a web address becomes REMOVED (scheme://user:pw@host -> scheme://REMOVED@host,
// spec D-B4-1 row 33). The result has one element per input element.
func CleanConnectorArgs(args []string) ([]string, int) {
	if len(args) == 0 {
		return nil, 0
	}
	out := make([]string, 0, len(args))
	removed := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			if LooksLikeToken(a) {
				out = append(out, RemovedPlaceholder)
				removed++
				continue
			}
			if cleaned, ok := removeSignIn(a); ok {
				out = append(out, cleaned)
				removed++
				continue
			}
			out = append(out, a)
			continue
		}
		eq := strings.IndexByte(a, '=')
		if flaggedArgName(a) {
			if eq >= 0 {
				out = append(out, a[:eq+1]+RemovedPlaceholder)
				removed++
				continue
			}
			out = append(out, a)
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				out = append(out, RemovedPlaceholder)
				removed++
				i++
			}
			continue
		}
		if eq >= 0 && LooksLikeToken(a[eq+1:]) {
			out = append(out, a[:eq+1]+RemovedPlaceholder)
			removed++
			continue
		}
		if eq >= 0 {
			if cleaned, ok := removeSignIn(a[eq+1:]); ok {
				out = append(out, a[:eq+1]+cleaned)
				removed++
				continue
			}
		}
		out = append(out, a)
	}
	return out, removed
}

// signInPlaceholder is what removeSignIn leaves in place of a sign-in part.
const signInPlaceholder = "://" + RemovedPlaceholder + "@"

// removeSignIn replaces the sign-in part of a web address written as
// scheme://user[:pw]@host... with REMOVED, keeping every other byte as
// written. ok is false when s has no scheme://...@ before the first '/', '?'
// or '#' of its address part, or when the sign-in part is REMOVED already.
func removeSignIn(s string) (string, bool) {
	i := strings.Index(s, "://")
	if i <= 0 {
		return s, false
	}
	rest := s[i+3:]
	authority := rest
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		authority = rest[:end]
	}
	at := strings.LastIndexByte(authority, '@')
	if at < 0 || authority[:at] == RemovedPlaceholder {
		return s, false
	}
	return s[:i] + signInPlaceholder + rest[at+1:], true
}

// CleanConnectorCommandWords runs the argument rule over the words of a
// program name (CA ruling 18.2: a legacy entry may hold options inside the
// command string). Words are split on whitespace and replaced in place, so
// the spacing is kept. It returns the cleaned name and the count replaced.
func CleanConnectorCommandWords(name string) (string, int) {
	spans := commandWord.FindAllStringIndex(name, -1)
	words := make([]string, len(spans))
	for i, sp := range spans {
		words[i] = name[sp[0]:sp[1]]
	}
	cleaned, n := CleanConnectorArgs(words)
	if n == 0 {
		return name, 0
	}
	var b strings.Builder
	last := 0
	for i, sp := range spans {
		b.WriteString(name[last:sp[0]])
		b.WriteString(cleaned[i])
		last = sp[1]
	}
	b.WriteString(name[last:])
	return b.String(), n
}

var commandWord = regexp.MustCompile(`\S+`)

// CleanConnectorCommand returns the program name of a start command: the
// part after the last '/' or '\'. The command is a program path, started
// without a shell (exec.Command), so spaces and '=' are part of the name and
// it always travels (CA ruling 17, founder Q3, 2026-12-03). ok is false only
// when nothing is left of it (a path ending in a separator).
func CleanConnectorCommand(cmd string) (string, bool) {
	if i := strings.LastIndexAny(cmd, `/\`); i >= 0 {
		cmd = cmd[i+1:]
	}
	return cmd, cmd != ""
}

// CleanConnectorURL removes user-info, every query value and the fragment,
// and replaces path segments (and query parts without '=') that
// LooksLikePathToken flags with REMOVED. Segments are checked as written: a
// percent-encoded segment is never decoded, so it is kept (spec D-B4-1). ok
// is false when the address is not an absolute scheme://host URL that can be
// taken apart reliably.
func CleanConnectorURL(raw string) (string, ConnectorURLCleaning, bool) {
	var info ConnectorURLCleaning
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.Scheme == "" || u.Host == "" {
		return "", ConnectorURLCleaning{}, false
	}
	info.UserinfoRemoved = u.User != nil
	info.FragmentRemoved = u.Fragment != "" || u.RawFragment != "" || strings.Contains(raw, "#")

	ep := u.EscapedPath()
	info.HasPath = ep != "" && ep != "/"
	segs := strings.Split(ep, "/")
	for i, seg := range segs {
		if LooksLikePathToken(seg) {
			segs[i] = RemovedPlaceholder
			info.PathSegmentsRemoved++
		}
	}
	out := u.Scheme + "://" + u.Host + strings.Join(segs, "/")

	var parts []string
	seen := map[string]bool{}
	for _, part := range strings.Split(u.RawQuery, "&") {
		if part == "" {
			continue
		}
		if i := strings.IndexByte(part, '='); i >= 0 {
			name := part[:i]
			parts = append(parts, name+"="+RemovedPlaceholder)
			if !seen[name] {
				seen[name] = true
				info.QueryNamesRemoved = append(info.QueryNamesRemoved, name)
			}
			continue
		}
		if LooksLikePathToken(part) {
			parts = append(parts, RemovedPlaceholder)
			info.PathSegmentsRemoved++
			continue
		}
		parts = append(parts, part)
	}
	if len(parts) > 0 {
		out += "?" + strings.Join(parts, "&")
	}
	return out, info, true
}

// MCPURLSchemeValid is the MCP server address rule (F18): https always, http
// only to a loopback host (localhost, 127.x.x.x, ::1). It states the same
// rule as the gateway's rest_mcp.go::mcpURLSchemeValid; the bundle reader
// refuses a connector whose address fails it (B4C-11 bad_url).
func MCPURLSchemeValid(rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	switch parsed.Scheme {
	case "https":
		return true
	case "http":
		host := strings.ToLower(parsed.Hostname())
		return host == "localhost" || strings.HasPrefix(host, "127.") || host == "::1" || host == "[::1]"
	default:
		return false
	}
}

func sortedNames(a, b map[string]string) []string {
	set := map[string]bool{}
	for k := range a {
		set[k] = true
	}
	for k := range b {
		set[k] = true
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ConnectorTransport is the transport the MCP manager runs a server with
// (pkg/mcp/manager.go): the stored type, or when empty URL first, then
// command. "" when neither is set.
func ConnectorTransport(c config.MCPServerConfig) string {
	if c.Type != "" {
		return c.Type
	}
	switch {
	case c.URL != "":
		return ConnectorTypeSSE
	case c.Command != "":
		return ConnectorTypeStdio
	}
	return ""
}

// CleanConnector builds the bundle record of MCP server name (field table,
// B4C-27): only the fields its transport uses are carried. When the
// connector cannot travel (LeftOut), the record is empty.
func CleanConnector(name string, c config.MCPServerConfig) (ConnectorRecord, ConnectorCleaning) {
	leftOut := func(reason, detail string) (ConnectorRecord, ConnectorCleaning) {
		return ConnectorRecord{}, ConnectorCleaning{LeftOut: true, LeftOutReason: reason, LeftOutDetail: detail}
	}
	rec := ConnectorRecord{
		Schema:          ConnectorRecordSchema,
		Name:            name,
		Type:            ConnectorTransport(c),
		EnabledAtSource: c.Enabled,
		EnvNames:        []string{},
		HeaderNames:     []string{},
	}
	if c.Deferred != nil {
		d := *c.Deferred
		rec.Deferred = &d
	}
	var cl ConnectorCleaning
	switch rec.Type {
	case ConnectorTypeStdio:
		// Words first (CA ruling 18.2), then the program name, so the cut
		// can only drop text that was already cleaned.
		words, removedWords := CleanConnectorCommandWords(c.Command)
		cmd, ok := CleanConnectorCommand(words) // empty command: no program name
		if !ok {
			return leftOut(ConnectorLeftOutNotCarried, "transport")
		}
		rec.Command, cl.CommandRemoved = cmd, removedWords
		rec.Args, cl.ArgsRemoved = CleanConnectorArgs(c.Args)
		rec.EnvNames = sortedNames(c.Env, c.EnvRefs)
	case ConnectorTypeSSE, ConnectorTypeHTTP:
		if c.URL == "" {
			return leftOut(ConnectorLeftOutNotCarried, "transport")
		}
		u, info, ok := CleanConnectorURL(c.URL)
		if !ok || !MCPURLSchemeValid(u) {
			return leftOut(ConnectorLeftOutNotCarried, "url")
		}
		rec.URL, cl.URL = u, info
		rec.HeaderNames = sortedNames(c.Headers, c.HeaderRefs)
	default:
		return leftOut(ConnectorLeftOutNotCarried, "transport")
	}
	cl.EnvFileDropped = c.EnvFile != ""
	cl.AddressCheck = rec.URL != "" || rec.Command != "" || len(rec.Args) > 0
	cl.RemovedKeys = ConnectorRemovedKeys(rec.Command, rec.Args, rec.URL)
	return rec, cl
}

// ConnectorRemovedKeys names every place of a server's command, arguments
// and address that still holds the REMOVED placeholder, for the server's
// missing_secrets list ("Needs a key: ...", CA ruling 17, spec B4C-23 (b)):
//   - an element equal to REMOVED after an option without '=': that option
//     ("--token"); an option whose value after '=' is REMOVED or a web
//     address with a REMOVED sign-in: that option;
//   - any other element equal to REMOVED or holding a REMOVED sign-in:
//     "argument N" (1-based position);
//   - the same for the words of the command, positional ones as
//     "command word N" (CA ruling 18.2);
//   - a query value REMOVED: "address: <name>"; a path segment REMOVED:
//     "address: path segment N" (1-based among non-empty segments); a bare
//     query part REMOVED: "address: query part N".
//
// It reads only the configured entry, so the list stays right after the
// import and after the person edits the server; a key typed in place of
// REMOVED drops out. Labels only, never a value.
func ConnectorRemovedKeys(command string, args []string, rawURL string) []string {
	out := removedInWords(strings.Fields(command), "command word %d")
	out = append(out, removedInWords(args, "argument %d")...)
	if rawURL == "" {
		return out
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return out
	}
	seg := 0
	for _, s := range strings.Split(u.EscapedPath(), "/") {
		if s == "" {
			continue
		}
		seg++
		if s == RemovedPlaceholder {
			out = append(out, fmt.Sprintf("address: path segment %d", seg))
		}
	}
	seen := map[string]bool{}
	part := 0
	for _, q := range strings.Split(u.RawQuery, "&") {
		if q == "" {
			continue
		}
		part++
		name, value, hasValue := strings.Cut(q, "=")
		switch {
		case hasValue && value == RemovedPlaceholder:
			if !seen[name] {
				seen[name] = true
				out = append(out, "address: "+name)
			}
		case !hasValue && name == RemovedPlaceholder:
			out = append(out, fmt.Sprintf("address: query part %d", part))
		}
	}
	return out
}

// holdsPlaceholder: v is REMOVED or a web address whose sign-in is REMOVED.
func holdsPlaceholder(v string) bool {
	return v == RemovedPlaceholder || strings.Contains(v, signInPlaceholder)
}

func removedInWords(words []string, positional string) []string {
	var out []string
	for i, a := range words {
		if strings.HasPrefix(a, "-") {
			if name, value, ok := strings.Cut(a, "="); ok && holdsPlaceholder(value) {
				out = append(out, name)
			}
			continue
		}
		switch {
		case a == RemovedPlaceholder && i > 0 && strings.HasPrefix(words[i-1], "-") && !strings.Contains(words[i-1], "="):
			out = append(out, words[i-1])
		case holdsPlaceholder(a):
			out = append(out, fmt.Sprintf(positional, i+1))
		}
	}
	return out
}

// ConnectorKeyNameClash reports an env name equal to "header_" + a header
// name: both would derive the same credential ref (B4C-11 key_name_clash).
func ConnectorKeyNameClash(envNames, headerNames []string) bool {
	env := make(map[string]bool, len(envNames))
	for _, n := range envNames {
		env[n] = true
	}
	for _, h := range headerNames {
		if env["header_"+h] {
			return true
		}
	}
	return false
}

// ConnectorDerivedRefs is the full set of credential refs a connector named
// server would use (B4C-12 (b)): one per env name, then one per header name.
func ConnectorDerivedRefs(server string, envNames, headerNames []string) []string {
	out := make([]string, 0, len(envNames)+len(headerNames))
	for _, n := range envNames {
		out = append(out, ConnectorEnvRef(server, n))
	}
	for _, h := range headerNames {
		out = append(out, ConnectorHeaderRef(server, h))
	}
	return out
}

// ConnectorEntryFingerprint is the ownership and compare-and-write
// fingerprint of a configured entry (B4C-28, B4C-30, B8 K-2): SHA-256 of
// the canonical JSON of the server's name and its whole entry (encoding/json
// writes struct fields in order and map keys sorted).
func ConnectorEntryFingerprint(name string, c config.MCPServerConfig) (string, error) {
	b, err := json.Marshal(struct {
		Name  string                 `json:"name"`
		Entry config.MCPServerConfig `json:"entry"`
	}{name, c})
	if err != nil {
		return "", fmt.Errorf("fingerprint of connector %q: %w", name, err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// ConnectorEnvRef is the credential-store key an imported connector's env
// name points at; the same format as the gateway's mcpEnvCredKey
// (pkg/gateway/rest_config.go), which the MCP edit route fills.
func ConnectorEnvRef(server, name string) string { return "mcp_" + server + "_" + name }

// ConnectorHeaderRef is the header counterpart (gateway mcpHeaderCredKey).
func ConnectorHeaderRef(server, header string) string {
	return "mcp_" + server + "_header_" + header
}

// ConnectorSecretNames are the keys a connector needs before it can connect
// ("Needs a key"): env names, then header names.
func ConnectorSecretNames(rec ConnectorRecord) []string {
	out := make([]string, 0, len(rec.EnvNames)+len(rec.HeaderNames))
	out = append(out, rec.EnvNames...)
	return append(out, rec.HeaderNames...)
}

// ConnectorConfigForImport is the config entry an import writes for rec
// under finalName: always switched off, references for every key name and
// no value (the field table's Import column).
func ConnectorConfigForImport(rec ConnectorRecord, finalName string) config.MCPServerConfig {
	out := config.MCPServerConfig{
		Enabled: false,
		Command: rec.Command,
		Type:    rec.Type,
		URL:     rec.URL,
	}
	if rec.Deferred != nil {
		d := *rec.Deferred
		out.Deferred = &d
	}
	if len(rec.Args) > 0 {
		out.Args = append([]string(nil), rec.Args...)
	}
	for _, n := range rec.EnvNames {
		if out.EnvRefs == nil {
			out.EnvRefs = map[string]string{}
		}
		out.EnvRefs[n] = ConnectorEnvRef(finalName, n)
	}
	for _, n := range rec.HeaderNames {
		if out.HeaderRefs == nil {
			out.HeaderRefs = map[string]string{}
		}
		out.HeaderRefs[n] = ConnectorHeaderRef(finalName, n)
	}
	return out
}
