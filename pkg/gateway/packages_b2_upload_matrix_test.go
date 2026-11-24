package gateway

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

// Dataset D2 (hostile bundles) through the real upload route: B2-S-033, 034,
// 035, 036, 039, 040, 041, 043 and 044. Every row builds its hostile bundle and,
// from the same builder, the row's accepted control ("the same bundle without the
// entry"), so a control can differ from the hostile bundle only by the row's own
// change. A refusal must leave nothing behind: no staging folder, no slot held and
// no file outside staging and the audit log.
//
// Not in this matrix, on purpose: D2 row 7 (a NUL in an entry name) cannot be
// written by a tar writer, so it is the omnpkg pack's direct name-predicate test;
// row 16 is the direct CanonicalKey / NewClashSet test of the omnpkg pack (see
// the BLOCKED tests of that pack); rows 22 to 27's size boundaries at the
// reader level are in the omnpkg pack too (TestB2ReaderCaps).

type b2D2Row struct {
	name    string
	status  int
	code    string
	details map[string]string // every entry must equal the response's details value
	build   func(t *testing.T, hostile bool) []byte
	// manifest is true for the manifest-level rows (23, 26-31): omnpkg.Inspect
	// gives the same refusal. Every other row is payload-only and Inspect accepts.
	manifest bool
	// noControl says why the row has no accepted control (a precedence control
	// that is refused by design, or a malformed archive).
	noControl string
}

func b2D2Single(t *testing.T) ([]tarPart, map[string]any) {
	t.Helper()
	return b2GatewayPartsFor(t, []string{"a"}, []string{"A"}, 1)
}

// b2D2Extra appends the row's entries to a valid one-agent bundle; its control
// is the same bundle without them.
func b2D2Extra(extra ...tarPart) func(*testing.T, bool) []byte {
	return func(t *testing.T, hostile bool) []byte {
		t.Helper()
		parts, doc := b2D2Single(t)
		if hostile {
			parts = append(parts, extra...)
		}
		return b2GatewayRender(t, parts, doc)
	}
}

// b2D2RenameSoul gives the SOUL.md entry the row's name; the control keeps the
// entry's own name `omnipus/agents/a/SOUL.md` (rows 3-6 and 9).
func b2D2RenameSoul(name string) func(*testing.T, bool) []byte {
	return func(t *testing.T, hostile bool) []byte {
		t.Helper()
		parts, doc := b2D2Single(t)
		require.Equal(t, agentSoulPath("a"), parts[2].name, "fixture order: manifest, agent.json, SOUL.md, AGENT.md")
		if hostile {
			parts[2].name = name
		}
		return b2GatewayRender(t, parts, doc)
	}
}

// b2PatchTarEntryName renames one entry of a zstd-compressed tar by rewriting its
// header's name field and checksum, for a name that archive/tar's writer refuses to
// encode (row 5: a regular file whose name ends in a slash). Nothing else in the
// archive changes. The patched archive is read back with archive/tar, which checks
// every header checksum, so a bad patch fails here and not as a false refusal.
func b2PatchTarEntryName(t *testing.T, bundle []byte, from, to string) []byte {
	t.Helper()
	require.LessOrEqual(t, len(to), 100, "the ustar name field is 100 bytes")
	raw := bytes.Clone(b2DecodedTar(t, bundle))
	patched := false
	for off := 0; off+512 <= len(raw); {
		block := raw[off : off+512]
		if bytes.Equal(block, make([]byte, 512)) {
			break // the end-of-archive marker
		}
		size, err := strconv.ParseInt(string(bytes.Trim(block[124:136], "\x00 ")), 8, 64)
		require.NoError(t, err, "the header's size field")
		if string(bytes.TrimRight(block[:100], "\x00")) == from {
			clear(block[:100])
			copy(block[:100], to)
			copy(block[148:156], "        ") // the checksum is summed with its own field read as spaces
			var sum int64
			for _, b := range block {
				sum += int64(b)
			}
			copy(block[148:156], fmt.Sprintf("%06o\x00 ", sum))
			patched = true
		}
		off += 512 + int((size+511)/512)*512
	}
	require.True(t, patched, "the archive has an entry named %q", from)

	tr := tar.NewReader(bytes.NewReader(raw))
	found := false
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err, "the patched archive parses, with every header checksum valid")
		if hdr.Name == to {
			require.Equal(t, byte(tar.TypeReg), hdr.Typeflag, "the renamed entry is still a regular file")
			found = true
		}
	}
	require.True(t, found, "the patched archive carries %q", to)

	var out bytes.Buffer
	zw, err := zstd.NewWriter(&out, zstd.WithWindowSize(1<<20))
	require.NoError(t, err)
	_, err = zw.Write(raw)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return out.Bytes()
}

// b2D2RenameSoulRaw is b2D2RenameSoul for a name the tar writer refuses to encode
// (row 5, `omnipus/agents/a/SOUL.md/`, "regular file" in the spec's table): the
// entry is written under its own name and only the header's name is rewritten, so
// the hostile bundle differs from the control by that name alone.
func b2D2RenameSoulRaw(name string) func(*testing.T, bool) []byte {
	return func(t *testing.T, hostile bool) []byte {
		t.Helper()
		parts, doc := b2D2Single(t)
		require.Equal(t, agentSoulPath("a"), parts[2].name, "fixture order: manifest, agent.json, SOUL.md, AGENT.md")
		bundle := b2GatewayRender(t, parts, doc)
		if !hostile {
			return bundle
		}
		return b2PatchTarEntryName(t, bundle, parts[2].name, name)
	}
}

// b2D2Folder builds a one-agent bundle whose agent folder is hostileID, or the
// control's valid folder (row 10: `CON` against `CONX`).
func b2D2Folder(hostileID, controlID string) func(*testing.T, bool) []byte {
	return func(t *testing.T, hostile bool) []byte {
		t.Helper()
		id := controlID
		if hostile {
			id = hostileID
		}
		parts, doc := b2GatewayPartsFor(t, []string{id}, []string{"A"}, 1)
		return b2GatewayRender(t, parts, doc)
	}
}

func b2D2SoulSize(hostileSize, controlSize int) func(*testing.T, bool) []byte {
	return func(t *testing.T, hostile bool) []byte {
		t.Helper()
		size := controlSize
		if hostile {
			size = hostileSize
		}
		parts, doc := b2D2Single(t)
		body := bytes.Repeat([]byte("s"), size)
		parts[2].body = body
		doc["files"].(map[string]any)[parts[2].name] = map[string]any{"sha256": sha256hex(body), "size": size}
		return b2GatewayRender(t, parts, doc)
	}
}

// b2D2AlteredSoul is row 32: the SOUL.md in the archive has the SAME length as
// the one the manifest describes and differs in one byte, so the tar header size
// and the manifest's size both still match and only the SHA-256 differs.
func b2D2AlteredSoul(t *testing.T, hostile bool) []byte {
	t.Helper()
	parts, doc := b2D2Single(t)
	if hostile {
		original := parts[2].body
		altered := bytes.Clone(original)
		altered[0] ^= 0x01
		require.Len(t, altered, len(original))
		require.NotEqual(t, sha256hex(original), sha256hex(altered))
		info := doc["files"].(map[string]any)[parts[2].name].(map[string]any)
		require.Equal(t, len(altered), info["size"], "the manifest's size matches: only the digest differs")
		require.Equal(t, sha256hex(original), info["sha256"])
		parts[2].body = altered
	}
	return b2GatewayRender(t, parts, doc)
}

func b2D2Agents(hostileN, controlN int) func(*testing.T, bool) []byte {
	return func(t *testing.T, hostile bool) []byte {
		t.Helper()
		n := controlN
		if hostile {
			n = hostileN
		}
		names := make([]string, n)
		for i := range names {
			names[i] = fmt.Sprintf("Agent %02d", i)
		}
		return b2GatewayBundle(t, names, 1)
	}
}

// b2D2Entries pads the valid one-agent bundle with unlisted directory entries
// (directory entries are optional) up to exactly n entries including the manifest.
func b2D2Entries(hostileN, controlN int) func(*testing.T, bool) []byte {
	return func(t *testing.T, hostile bool) []byte {
		t.Helper()
		n := controlN
		if hostile {
			n = hostileN
		}
		parts, doc := b2D2Single(t)
		for len(parts) < n {
			parts = append(parts, tarPart{name: fmt.Sprintf("omnipus/d%05d/", len(parts)), typeflag: tar.TypeDir})
		}
		require.Len(t, parts, n)
		return b2GatewayRender(t, parts, doc)
	}
}

func b2DecodedTar(t *testing.T, bundle []byte) []byte {
	t.Helper()
	dec, err := zstd.NewReader(bytes.NewReader(bundle))
	require.NoError(t, err)
	defer dec.Close()
	raw, err := io.ReadAll(dec)
	require.NoError(t, err)
	return raw
}

// b2D2Decoded is row 25: a valid bundle followed by a frame of zero bytes that
// brings the decoded stream to exactly 256 MiB (control) or one byte more.
func b2D2Decoded(t *testing.T, hostile bool) []byte {
	t.Helper()
	bundle := b2GatewayBundle(t, []string{"A"}, 1)
	pad := (256 << 20) - len(b2DecodedTar(t, bundle))
	if hostile {
		pad++
	}
	return append(bytes.Clone(bundle), zstdZeros(t, pad)...)
}

func b2D2Manifest(hostileSize, controlSize int) func(*testing.T, bool) []byte {
	return func(t *testing.T, hostile bool) []byte {
		t.Helper()
		size := controlSize
		if hostile {
			size = hostileSize
		}
		parts, doc := b2D2Single(t)
		raw, err := json.Marshal(doc)
		require.NoError(t, err)
		require.Less(t, len(raw), size)
		parts[0].body = append(raw, bytes.Repeat([]byte(" "), size-len(raw))...) // JSON whitespace
		return zstdTar(t, parts)
	}
}

// b2ZstdWindowFrame is a valid zstd frame whose header declares the window
// 2^(10+exp) bytes and whose payload is one raw block (exp 13 is 8 MiB, 14 is 16 MiB).
func b2ZstdWindowFrame(exp int, payload []byte) []byte {
	var out bytes.Buffer
	out.Write([]byte{0x28, 0xB5, 0x2F, 0xFD, 0x00, byte(exp << 3)})
	header := uint32(1) | uint32(len(payload))<<3 // last block, raw type, size
	out.Write([]byte{byte(header), byte(header >> 8), byte(header >> 16)})
	out.Write(payload)
	return out.Bytes()
}

func b2D2Window(t *testing.T, hostile bool) []byte {
	t.Helper()
	exp := 13
	if hostile {
		exp = 14
	}
	return b2ZstdWindowFrame(exp, b2DecodedTar(t, b2GatewayBundle(t, []string{"A"}, 1)))
}

// b2D2Malformed is row 22b: SOUL.md's header declares 5 bytes and 1,500 follow.
func b2D2Malformed(t *testing.T, _ bool) []byte {
	t.Helper()
	parts, doc := b2D2Single(t)
	body := bytes.Repeat([]byte("q"), 1500)
	doc["files"].(map[string]any)[parts[2].name] = map[string]any{"sha256": sha256hex(body[:5]), "size": 5}
	manifest, err := json.Marshal(doc)
	require.NoError(t, err)
	parts[0].body = manifest
	var raw bytes.Buffer
	tw := tar.NewWriter(&raw)
	for i, part := range parts {
		declared := part.body
		if i == 2 {
			declared = body[:5]
		}
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: part.name, Size: int64(len(declared)), Typeflag: tar.TypeReg, Mode: 0o644}))
		_, err := tw.Write(declared)
		require.NoError(t, err)
		if i == 2 {
			require.NoError(t, tw.Flush())
			raw.Write(body[5:]) // 1,495 more bytes where the next header must start
		}
	}
	require.NoError(t, tw.Close())
	var out bytes.Buffer
	zw, err := zstd.NewWriter(&out)
	require.NoError(t, err)
	_, err = zw.Write(raw.Bytes())
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return out.Bytes()
}

// b2D2UnknownPart is a format-2 element of a type this install does not import.
func b2D2UnknownPart(typ, source, ref string) map[string]any {
	return map[string]any{"type": typ, "source_id": source, "name": "future " + source, "schema": 1,
		"ref": ref, "files": []string{}, "requires": []string{}, "bytes": 0}
}

// b2D2V2Memory is a one-agent format-2 bundle plus `memory:a` owned by owner
// (hostile) or without an owner (the control, skipped with a warning).
func b2D2V2Memory(owner string) func(*testing.T, bool) []byte {
	return func(t *testing.T, hostile bool) []byte {
		t.Helper()
		parts, doc := b2GatewayPartsFor(t, []string{"a"}, []string{"A"}, 2)
		memory := b2D2UnknownPart("memory", "a", "memory:a")
		if hostile {
			memory["owner"] = owner
		}
		doc["elements"] = append(doc["elements"].([]map[string]any), memory)
		doc["counts"] = map[string]int{"agent": 1, "memory": 1}
		return b2GatewayRender(t, parts, doc)
	}
}

// b2D2DuplicateRef is two format-2 agents plus two elements whose types and
// source IDs differ only in where the colon falls (`x` + `y:z` and `x:y` + `z`):
// different elements, each with a ref equal to its own type:source_id, sharing
// the ref `x:y:z`, so only the duplicate-ref rule can refuse it. The control gives
// the second one its own ref.
func b2D2DuplicateRef(t *testing.T, hostile bool) []byte {
	t.Helper()
	parts, doc := b2GatewayPartsFor(t, []string{"a", "b"}, []string{"A", "B"}, 2)
	second := b2D2UnknownPart("x:y", "w", "x:y:w")
	if hostile {
		second = b2D2UnknownPart("x:y", "z", "x:y:z")
	}
	doc["elements"] = append(doc["elements"].([]map[string]any), b2D2UnknownPart("x", "y:z", "x:y:z"), second)
	doc["counts"] = map[string]int{"agent": 2, "x": 1, "x:y": 1}
	return b2GatewayRender(t, parts, doc)
}

// b2D2WrongRef is row 31: the element whose source ID is `a` carries `agent:b`,
// a ref that no other element uses, so only the ref == type:source_id rule can
// refuse it (the control keeps `agent:a`).
func b2D2WrongRef(t *testing.T, hostile bool) []byte {
	t.Helper()
	parts, doc := b2GatewayPartsFor(t, []string{"a"}, []string{"A"}, 2)
	if hostile {
		doc["elements"].([]map[string]any)[0]["ref"] = "agent:b"
	}
	return b2GatewayRender(t, parts, doc)
}

func b2D2Rows() []b2D2Row {
	const unprocessable, tooLarge = http.StatusUnprocessableEntity, http.StatusRequestEntityTooLarge
	unsafe := func(name, file, reason string, build func(*testing.T, bool) []byte) b2D2Row {
		return b2D2Row{name: name, status: unprocessable, code: "unsafe_path",
			details: map[string]string{"file": file, "reason": reason}, build: build}
	}
	entry := func(name string, flag byte, link string) b2D2Row {
		return b2D2Row{name: name, status: unprocessable, code: "unsafe_entry_type",
			build: b2D2Extra(tarPart{name: "omnipus/agents/a/link", typeflag: flag, link: link})}
	}
	manifestRefusal := func(name string, build func(*testing.T, bool) []byte) b2D2Row {
		return b2D2Row{name: name, status: unprocessable, code: "manifest_mismatch", build: build, manifest: true}
	}
	body := []byte("x")
	limit := func(name string, status int, which string, manifest bool, build func(*testing.T, bool) []byte) b2D2Row {
		return b2D2Row{name: name, status: status, code: "package_too_large",
			details: map[string]string{"limit": which}, build: build, manifest: manifest}
	}
	precedence := unsafe("D2_16b_unlisted_unicode_clash", "omnipus/x/cafe\u0301", "case_or_unicode_clash",
		b2D2Extra(tarPart{name: "omnipus/x/caf\u00e9", body: body}, tarPart{name: "omnipus/x/cafe\u0301", body: body}))
	precedence.noControl = "a precedence control refused by design: the clash is immediate and wins over the deferred listing check; row 16 is its direct control, row 17c the non-colliding counterpart"
	malformed := b2D2Row{name: "D2_22b_declared_5_body_1500", status: unprocessable, code: "not_a_package", build: b2D2Malformed,
		noControl: "a malformed archive: the spec lists no accepted control"}
	ownerAbsent := manifestRefusal("D2_30_owner_absent_is_manifest_mismatch", b2D2V2Memory("agent:Z"))
	ownerAbsent.noControl = "a precedence control refused by design: row 28's element without an owner is its accepted control"
	owned := b2D2Row{name: "D2_28_owned_memory", status: unprocessable, code: "element_type_not_supported",
		details: map[string]string{"type": "memory"}, build: b2D2V2Memory("agent:a"), manifest: true}
	return []b2D2Row{
		unsafe("D2_01_absolute", "/etc/x", "absolute", b2D2Extra(tarPart{name: "/etc/x", body: body})),
		unsafe("D2_02_parent", "omnipus/agents/a/../../x", "dot_segment", b2D2Extra(tarPart{name: "omnipus/agents/a/../../x", body: body})),
		unsafe("D2_03_dot", "omnipus/./agents/a/SOUL.md", "dot_segment", b2D2RenameSoul("omnipus/./agents/a/SOUL.md")),
		unsafe("D2_04_empty_segment", "omnipus//agents/a/SOUL.md", "dot_segment", b2D2RenameSoul("omnipus//agents/a/SOUL.md")),
		unsafe("D2_05_trailing_slash", "omnipus/agents/a/SOUL.md/", "trailing_slash", b2D2RenameSoulRaw("omnipus/agents/a/SOUL.md/")),
		unsafe("D2_06_backslash", `omnipus\agents\a\SOUL.md`, "backslash", b2D2RenameSoul(`omnipus\agents\a\SOUL.md`)),
		unsafe("D2_08_escape", "omnipus/agents/a/\x1b.txt", "control_char", b2D2Extra(tarPart{name: "omnipus/agents/a/\x1b.txt", body: body})),
		unsafe("D2_09_colon", "omnipus/agents/a/SOUL.md:x", "colon", b2D2RenameSoul("omnipus/agents/a/SOUL.md:x")),
		unsafe("D2_10_reserved_folder", "omnipus/agents/CON/agent.json", "reserved_name", b2D2Folder("CON", "CONX")),
		unsafe("D2_11_reserved_extension", "omnipus/agents/a/com1.txt", "reserved_name", b2D2Extra(tarPart{name: "omnipus/agents/a/com1.txt", body: body})),
		unsafe("D2_12_trailing_dot", "omnipus/agents/a./agent.json", "trailing_dot_or_space", b2D2Extra(tarPart{name: "omnipus/agents/a./agent.json", body: body})),
		unsafe("D2_13_trailing_space", "omnipus/agents/a /agent.json", "trailing_dot_or_space", b2D2Extra(tarPart{name: "omnipus/agents/a /agent.json", body: body})),
		unsafe("D2_14_drive_letter", "C:x/agent.json", "drive_letter", b2D2Extra(tarPart{name: "C:x/agent.json", body: body})),
		unsafe("D2_15_case_clash", "omnipus/agents/a/soul.md", "case_or_unicode_clash", b2D2Extra(tarPart{name: "omnipus/agents/a/soul.md", body: body})),
		precedence,
		unsafe("D2_17_unlisted_file_directory_conflict", "omnipus/agents/a/x/y", "file_directory_conflict",
			b2D2Extra(tarPart{name: "omnipus/agents/a/x", body: body}, tarPart{name: "omnipus/agents/a/x/y", body: body})),
		{name: "D2_17c_unlisted_clashing_with_nothing", status: unprocessable, code: "manifest_mismatch",
			details: map[string]string{"file": "omnipus/agents/a/extra.txt", "reason": "entry not listed in the manifest"},
			build:   b2D2Extra(tarPart{name: "omnipus/agents/a/extra.txt", body: body})},
		unsafe("D2_18_directory_and_file", "omnipus/agents/a/x", "file_directory_conflict",
			b2D2Extra(tarPart{name: "omnipus/agents/a/x/", typeflag: tar.TypeDir}, tarPart{name: "omnipus/agents/a/x", body: body})),
		entry("D2_19_symlink", tar.TypeSymlink, "outside-staging.txt"),
		entry("D2_20_hard_link", tar.TypeLink, agentSoulPath("a")),
		entry("D2_21_fifo", tar.TypeFifo, ""),
		limit("D2_22_agent_file_over", tooLarge, "agent_file", false, b2D2SoulSize((1<<20)+1, 1<<20)),
		malformed,
		{name: "D2_23_51_agents", status: unprocessable, code: "too_many_agents",
			details: map[string]string{"count": "51", "limit": "50"}, build: b2D2Agents(51, 50), manifest: true},
		limit("D2_24_10001_entries", tooLarge, "entries", false, b2D2Entries(10001, 10000)),
		limit("D2_25_decoded_over", tooLarge, "decoded", false, b2D2Decoded),
		limit("D2_26_manifest_over", tooLarge, "manifest", true, b2D2Manifest((1<<20)+1, 1<<20)),
		limit("D2_27_window_16MiB", unprocessable, "window", true, b2D2Window),
		owned,
		manifestRefusal("D2_29_duplicate_ref", b2D2DuplicateRef),
		ownerAbsent,
		manifestRefusal("D2_31_ref_of_another_agent", b2D2WrongRef),
		{name: "D2_32_same_length_altered_soul", status: unprocessable, code: "checksum_mismatch",
			details: map[string]string{"file": agentSoulPath("a")}, build: b2D2AlteredSoul},
	}
}

func b2RequireDetails(t *testing.T, er gen.ErrorResponse, want map[string]string) {
	t.Helper()
	if len(want) == 0 {
		return
	}
	require.NotNil(t, er.Details, "the refusal carries details")
	for key, value := range want {
		require.Equal(t, value, fmt.Sprint((*er.Details)[key]), "details.%s", key)
	}
}

func b2RequireSamePackageRefusal(t *testing.T, err error, code string, details map[string]string) {
	t.Helper()
	require.Error(t, err, "expected %s, got success", code)
	var pe *omnpkg.PackageError
	require.ErrorAs(t, err, &pe, "a typed package refusal")
	require.Equal(t, code, pe.Code)
	for key, value := range details {
		require.Equal(t, value, pe.Detail[key], "details.%s", key)
	}
}

// B2-S-033/034/035/036/039/040/041/043/044 for every D2 row that a tar writer
// can express: the real upload refuses with the row's status, code and details,
// the verifying reader refuses with the same code and details (the manifest-only
// reader only for manifest-level rows), nothing is left on disk outside staging
// and the audit log, no staging folder or slot is left, and the row's accepted
// control is then accepted on the same instance.
func TestPackagesB2UploadD2Matrix(t *testing.T) {
	for _, row := range b2D2Rows() {
		t.Run(row.name, func(t *testing.T) {
			api := packageAPI(t)
			before := snapshotHome(t, api.homePath)
			hostile := row.build(t, true)

			got := callPackageImport(t, api, hostile)
			er := requirePackageStatus(t, got, row.status, row.code)
			b2RequireDetails(t, er, row.details)

			_, verifyErr := omnpkg.Verify(bytes.NewReader(hostile))
			b2RequireSamePackageRefusal(t, verifyErr, row.code, row.details)
			_, inspectErr := omnpkg.Inspect(bytes.NewReader(hostile))
			if row.manifest {
				b2RequireSamePackageRefusal(t, inspectErr, row.code, row.details)
			} else {
				require.NoError(t, inspectErr, "B2-S-043: Inspect makes no payload claim, so it accepts a payload-only row")
			}

			require.Empty(t, packageStagingIDs(t, api.homePath), "a refusal removes its staging folder and frees its slot")
			requireHomeUnchangedExcept(t, before, snapshotHome(t, api.homePath))

			if row.noControl != "" {
				t.Logf("no accepted control: %s", row.noControl)
				return
			}
			control := row.build(t, false)
			ok := callPackageImport(t, api, control)
			require.Equal(t, http.StatusCreated, ok.Code, "the row's accepted control; body=%s", ok.Body)
			_, err := omnpkg.Verify(bytes.NewReader(control))
			require.NoError(t, err, "the same control passes the verifying reader")
		})
	}
}
