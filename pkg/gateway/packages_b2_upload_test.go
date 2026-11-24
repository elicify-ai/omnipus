package gateway

import (
	"archive/tar"
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

func b2AppendTarPart(t *testing.T, raw []byte, part tarPart) []byte {
	t.Helper()
	dec, err := zstd.NewReader(bytes.NewReader(raw))
	require.NoError(t, err)
	defer dec.Close()
	tr := tar.NewReader(dec)
	parts := []tarPart{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		body, err := io.ReadAll(tr)
		require.NoError(t, err)
		parts = append(parts, tarPart{name: hdr.Name, body: body, typeflag: hdr.Typeflag, link: hdr.Linkname})
	}
	return zstdTar(t, append(parts, part))
}

// B2-S-033 / 034 / 035: exercise the real upload, check exact code/reason,
// staging release and protected-file positive control (not just Verify).
func TestPackagesB2UploadRefusals(t *testing.T) {
	for _, tc := range []struct {
		name, path, code, reason string
		flag                     byte
	}{
		{"unsafe_colon", "omnipus/agents/a/SOUL.md:x", "unsafe_path", "colon", tar.TypeReg},
		{"reserved_name", "omnipus/agents/CON/agent.json", "unsafe_path", "reserved_name", tar.TypeReg},
		{"case_clash", "omnipus/agents/b2-source-00/soul.md", "unsafe_path", "case_or_unicode_clash", tar.TypeReg},
		{"symlink", "omnipus/agents/a/link", "unsafe_entry_type", "", tar.TypeSymlink},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := packageAPI(t)
			sentinel := filepath.Join(api.homePath, "outside-staging.txt")
			require.NoError(t, os.WriteFile(sentinel, []byte("do not touch"), 0o600))
			raw := b2GatewayBundle(t, []string{"A"}, 1)
			bad := b2AppendTarPart(t, raw, tarPart{name: tc.path, typeflag: tc.flag, link: "outside-staging.txt"})
			got := callPackageImport(t, api, bad)
			er := requirePackageStatus(t, got, http.StatusUnprocessableEntity, tc.code)
			if tc.reason != "" {
				require.Equal(t, tc.reason, (*er.Details)["reason"])
			}
			dirs, err := os.ReadDir(filepath.Join(api.homePath, "backups", ".staging"))
			if !os.IsNotExist(err) {
				require.NoError(t, err)
				require.Empty(t, dirs, "refusal frees every reserved slot")
			}
			require.Equal(t, []byte("do not touch"), fileBytes(t, sentinel))
			require.Equal(t, http.StatusCreated, callPackageImport(t, api, raw).Code, "slot freed; valid control")
		})
	}
}

func TestPackagesB2ExtractPermissions(t *testing.T) {
	api := packageAPI(t)
	prev := b2Stage(t, api, "A")
	base := filepath.Join(api.homePath, "backups", ".staging", b2String(t, prev, "staging_id"), "payload")
	for _, leaf := range []string{"agent.json", "SOUL.md", "AGENT.md"} {
		path := filepath.Join(base, "omnipus", "agents", "b2-source-00", leaf)
		info, err := os.Stat(path)
		require.NoError(t, err, "B2-S-038: real disk extraction must exist, not an in-memory payload")
		require.Equal(t, os.FileMode(0o600), info.Mode().Perm(), path)
	}
	for _, path := range []string{base, filepath.Join(base, "omnipus"), filepath.Join(base, "omnipus", "agents"), filepath.Join(base, "omnipus", "agents", "b2-source-00")} {
		info, err := os.Stat(path)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0o700), info.Mode().Perm())
	}
}

func TestPackagesB2ExtractExclusiveCreate(t *testing.T) {
	// A random staging ID is allocated inside the real handler. No callback in
	// the release exposes its payload root before the first O_EXCL open (the same
	// missing hook as TestPackagesB2ExtractCreationTrace; test-disputes.md D28).
	t.Fatal("BLOCKED: pre-extraction file-creation hook and payload-root seam not implemented — required by B2-S-038 " +
		"(pre-create a payload file; assert upload refuses and preserves its original bytes); test-disputes.md D28")
}

func TestPackagesB2ExtractFreeDisk(t *testing.T) {
	for _, delta := range []int64{-1, 0, 1} {
		t.Run(map[int64]string{-1: "one_short", 0: "exact", 1: "one_extra"}[delta], func(t *testing.T) {
			api := packageAPI(t)
			usePackageSeams(t)
			raw := b2GatewayBundle(t, []string{"A"}, 1)
			// Derive needed from fixture bytes as FR-021 defines (2×file sizes), not
			// from the server response or a production cap constant.
			dec, err := zstd.NewReader(bytes.NewReader(raw))
			require.NoError(t, err)
			tr := tar.NewReader(dec)
			_, err = tr.Next()
			require.NoError(t, err)
			manifest, err := io.ReadAll(tr)
			require.NoError(t, err)
			dec.Close()
			doc := b2JSON(t, manifest)
			files, ok := doc["files"].(map[string]any)
			require.True(t, ok)
			var total int64
			for _, value := range files {
				total += int64(value.(map[string]any)["size"].(float64))
			}
			needed := 2 * total
			field := reflect.ValueOf(&packageT5).Elem().FieldByName("FreeBytes")
			if !field.IsValid() {
				t.Fatal("BLOCKED: packageT5.FreeBytes not implemented — required by B2-S-037 / FR-021")
			}
			require.Equal(t, reflect.Func, field.Kind())
			calls := 0
			field.Set(reflect.MakeFunc(field.Type(), func(_ []reflect.Value) []reflect.Value {
				calls++
				out := make([]reflect.Value, field.Type().NumOut())
				for i := range out {
					out[i] = reflect.Zero(field.Type().Out(i))
					switch out[i].Kind() {
					case reflect.Int64, reflect.Int:
						out[i].SetInt(needed + delta)
					case reflect.Uint64, reflect.Uint:
						out[i].SetUint(uint64(needed + delta))
					case reflect.Interface: // nil error
					default:
						t.Fatalf("FreeBytes result %s: bind the documented test seam", out[i].Type())
					}
				}
				return out
			}))
			got := callPackageImport(t, api, raw)
			require.Positive(t, calls, "free-disk instrument must actually run")
			if delta < 0 {
				er := requirePackageStatus(t, got, http.StatusInsufficientStorage, "insufficient_disk")
				require.Equal(t, needed, int64((*er.Details)["needed_bytes"].(float64)))
			} else {
				require.Equal(t, http.StatusCreated, got.Code, "exact free-disk boundary; body=%s", got.Body)
			}
		})
	}
}

func TestPackagesB2GoldenV1Apply(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }
	ws := createWorkspaceViaAPI(t, api, "Golden", "")
	raw, err := os.ReadFile(filepath.Join("..", "omnpkg", "testdata", "golden", "v1-one-agent.omnpkg"))
	require.NoError(t, err)
	prev := stageUpload(t, api, raw)
	got := callPackageApply(t, api, prev.StagingId, applyBody("new", ws))
	require.Equal(t, http.StatusOK, got.Code, "B2-S-030 guard; body=%s", got.Body)
	res := decodeResult(t, got.Body)
	require.Len(t, res.Created, 1)
	require.Equal(t, "Writer", res.Created[0].Name)
	require.Contains(t, workspaceTeam(t, api.homePath, ws), res.Created[0].NewId)
}
