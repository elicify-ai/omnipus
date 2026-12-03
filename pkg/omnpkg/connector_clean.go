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
//     query values and the URL fragment never reach the record.
//   - Heuristic, disclosed: URL path segments, the start command and its
//     arguments are cleaned by pattern (Rule T and the flagged-name rule);
//     short, letters-only, digits-only or host-label secrets can survive.
//
// The record is a separate type with explicit fields, so a field added to
// config.MCPServerConfig never travels until someone adds it here; the
// field table and its coverage test make that a decision.

import (
	"net/url"
	"reflect"
	"sort"
	"strings"
	"unicode"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// ConnectorRecordSchema is the connector.json schema this build writes.
const ConnectorRecordSchema = 1

// RemovedPlaceholder replaces a removed value: never a hash, prefix or
// length of the value.
const RemovedPlaceholder = "REMOVED"

// Reasons a connector is left out of a bundle entirely (left_out reason
// secret_value).
const (
	ConnectorLeftOutCommand = "command" // start command contains '=' or whitespace (OQ-2 A)
	ConnectorLeftOutURL     = "url"     // address cannot be parsed into scheme://host/path?query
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
	LeftOutReason  string               `json:"left_out_reason,omitempty"`
	URL            ConnectorURLCleaning `json:"url"`
	ArgsRemoved    int                  `json:"args_removed,omitempty"`
	EnvFileDropped bool                 `json:"env_file_dropped,omitempty"`
	AddressCheck   bool                 `json:"address_check,omitempty"` // URL path, command or arguments present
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
	{Field: "Command", Rule: "base name only; '=' or whitespace leaves the connector out"},
	{Field: "Args", Rule: "flagged-name values and token-looking values become REMOVED"},
	{Field: "Env", Secret: true, Guaranteed: true, Rule: "names only (env_names)"},
	{Field: "EnvRefs", Secret: true, Guaranteed: true, Rule: "names only (env_names); ref strings never travel"},
	{Field: "EnvFile", Secret: true, Guaranteed: true, Rule: "dropped; left_out host_path"},
	{Field: "Type", Rule: "travels; empty derived as the MCP manager does"},
	{Field: "URL", Rule: "user-info, query values and fragment removed (guaranteed); token-looking path segments REMOVED"},
	{Field: "Headers", Secret: true, Guaranteed: true, Rule: "names only (header_names)"},
	{Field: "HeaderRefs", Secret: true, Guaranteed: true, Rule: "names only (header_names); ref strings never travel"},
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
// the number of values replaced with REMOVED. A flagged option's value
// (after '=', or the next argument unless it starts with '-') is replaced;
// a token-looking positional argument, or token-looking value after '=' of
// any option, is replaced.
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
		out = append(out, a)
	}
	return out, removed
}

// CleanConnectorCommand returns the command's base name (after the last '/'
// or '\'). ok is false — the connector is left out — when the command
// contains '=' or whitespace anywhere, or nothing is left of it.
func CleanConnectorCommand(cmd string) (string, bool) {
	if strings.ContainsRune(cmd, '=') || strings.IndexFunc(cmd, unicode.IsSpace) >= 0 {
		return "", false
	}
	if i := strings.LastIndexAny(cmd, `/\`); i >= 0 {
		cmd = cmd[i+1:]
	}
	if cmd == "" {
		return "", false
	}
	return cmd, true
}

// CleanConnectorURL removes user-info, every query value and the fragment,
// and replaces token-looking path segments (and token-looking query parts
// without '=') with REMOVED. ok is false when the address is not an absolute
// scheme://host URL that can be taken apart reliably.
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
		if seg == "" {
			continue
		}
		plain, err := url.PathUnescape(seg)
		if err != nil {
			return "", ConnectorURLCleaning{}, false
		}
		if LooksLikeToken(plain) {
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
			shown, err := url.QueryUnescape(name)
			if err != nil {
				shown = name
			}
			if !seen[shown] {
				seen[shown] = true
				info.QueryNamesRemoved = append(info.QueryNamesRemoved, shown)
			}
			continue
		}
		plain, err := url.QueryUnescape(part)
		if err != nil {
			return "", ConnectorURLCleaning{}, false
		}
		if LooksLikeToken(plain) {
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

// CleanConnector builds the bundle record of MCP server name. When the
// connector cannot travel (LeftOut), the record is empty.
func CleanConnector(name string, c config.MCPServerConfig) (ConnectorRecord, ConnectorCleaning) {
	var cl ConnectorCleaning
	leftOut := func(reason string) (ConnectorRecord, ConnectorCleaning) {
		return ConnectorRecord{}, ConnectorCleaning{LeftOut: true, LeftOutReason: reason}
	}
	rec := ConnectorRecord{
		Schema:          ConnectorRecordSchema,
		Name:            name,
		Type:            c.Type,
		EnabledAtSource: c.Enabled,
		EnvNames:        sortedNames(c.Env, c.EnvRefs),
		HeaderNames:     sortedNames(c.Headers, c.HeaderRefs),
	}
	if rec.Type == "" {
		// As pkg/mcp/manager.go decides the transport: URL first, then command.
		switch {
		case c.URL != "":
			rec.Type = "sse"
		case c.Command != "":
			rec.Type = "stdio"
		}
	}
	if c.Deferred != nil {
		d := *c.Deferred
		rec.Deferred = &d
	}
	if c.Command != "" {
		cmd, ok := CleanConnectorCommand(c.Command)
		if !ok {
			return leftOut(ConnectorLeftOutCommand)
		}
		rec.Command = cmd
	}
	if c.URL != "" {
		u, info, ok := CleanConnectorURL(c.URL)
		if !ok {
			return leftOut(ConnectorLeftOutURL)
		}
		rec.URL, cl.URL = u, info
	}
	rec.Args, cl.ArgsRemoved = CleanConnectorArgs(c.Args)
	cl.EnvFileDropped = c.EnvFile != ""
	cl.AddressCheck = cl.URL.HasPath || rec.Command != "" || len(rec.Args) > 0
	return rec, cl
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
