//go:build linux

package omnpkg

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/workspace"
	"golang.org/x/sys/unix"
)

// Oracle frozen before production inspection in authorDc-b6t02-plan.md:
// spec B6T-02 / B6W-02 / D6-4(a) / B6-S-03b and CA23's 09:58Z addendum.
// This Linux suite observes real opens, not just leaked output. It does not
// replace workspaceReadMeta or the base no-follow reader. HTTP 422 is the
// gateway contract; these engine tests assert its exact coded error, not HTTP.
const b6t02bID = "ws-meta"

type b6t02bHost struct {
	Host
	home string
}

func (h b6t02bHost) Home() string { return h.home }

type b6t02bRole struct {
	name     string
	rel      string
	reason   string
	sentinel string
}

func b6t02bRoles() []b6t02bRole {
	return []b6t02bRole{
		{
			name: "instructions", rel: "workspaces/" + b6t02bID + "/AGENT.md",
			reason: "instructions_unreadable", sentinel: "# SENTINEL_INSTRUCTIONS\nDo not export this target.\n",
		},
		{
			name: "record", rel: "workspaces/" + b6t02bID + ".json",
			reason:   "record_unreadable",
			sentinel: `{"id":"ws-meta","name":"SENTINEL_RECORD","status":"active","core_team":["lead","writer"]}`,
		},
		{
			name: "delegation", rel: "entities/delegation/" + b6t02bID + ".json",
			reason:   "delegation_unreadable",
			sentinel: `{"workspace_id":"ws-meta","delegation":[{"from_agent":"lead","to_agent":"sentinel","modes":["task"]}]}`,
		},
	}
}

func b6t02bOracle(t *testing.T, row string) {
	t.Helper()
	t.Logf("ORACLE: B6T-02b / B6W-02 / D6-4(a) / B6-S-03b / CA23-addendum-09:58Z; %s", row)
}

// Retain fixtures for evidence. No TempDir cleanup or source deletion: only
// descriptors close and the existing process-wide hook is restored.
func b6t02bFixture(t *testing.T) (b6t02bHost, workspace.ExportState) {
	t.Helper()
	root, err := os.MkdirTemp("", "b6t02b-metadata-")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("retained fixture: %s", root)
	h := b6t02bHost{home: filepath.Join(root, "home")}
	want := workspace.ExportState{
		Workspace: workspace.Workspace{
			ID: b6t02bID, Name: "Ordinary metadata", Description: "isolated no-follow fixture",
			Status: "active", CoreTeam: []string{"lead", "writer"}, Owner: "fixture-owner",
			CreatedAt: "2026-12-01T00:00:00Z", UpdatedAt: "2026-12-02T00:00:00Z",
		},
		Delegation: []workspace.DelegationEdge{
			{FromAgent: "lead", ToAgent: "writer", Modes: []workspace.DelegationMode{workspace.ModeTask}},
		},
		Instructions: "# Ordinary metadata\nKeep this exact instruction text.\n",
	}
	if err := workspace.SaveRecord(h.home, want.Workspace); err != nil {
		t.Fatalf("write ordinary record: %v", err)
	}
	if err := workspace.SaveDelegation(h.home, b6t02bID, want.Delegation); err != nil {
		t.Fatalf("write ordinary delegation: %v", err)
	}
	if err := workspace.WriteInstructions(h.home, b6t02bID, want.Instructions); err != nil {
		t.Fatalf("write ordinary instructions: %v", err)
	}
	return h, want
}

func b6t02bRequireOrdinaryCapture(t *testing.T, h b6t02bHost, want workspace.ExportState) {
	t.Helper()
	// The historical RED has this real prerequisite unwired. Do not let the
	// outer record_unreadable wrapper make an unimplemented reader look safe.
	if _, err := workspaceReadMeta(h, "workspaces/"+b6t02bID+".json"); err != nil {
		if CodeOf(err) == "not_built" {
			t.Fatal("BLOCKED: workspace metadata read through the base no-follow capture not implemented — required by B6T-02b / B6W-02 / D6-4 (got not_built)")
		}
		t.Fatalf("ordinary real metadata reader: %v", err)
	}
	got, err := captureWorkspace(h, b6t02bID)
	if err != nil {
		t.Fatalf("ordinary real capture must succeed before refusal probe: %v", err)
	}
	if !reflect.DeepEqual(got.Workspace, want.Workspace) {
		t.Fatalf("ordinary record = %+v, want %+v", got.Workspace, want.Workspace)
	}
	if !reflect.DeepEqual(got.Delegation, want.Delegation) {
		t.Fatalf("ordinary delegation = %+v, want %+v", got.Delegation, want.Delegation)
	}
	if got.Instructions != want.Instructions {
		t.Fatalf("ordinary instructions = %q, want %q", got.Instructions, want.Instructions)
	}
}

type b6t02bOpenWatch struct {
	fd int
	wd int
}

func b6t02bWatch(t *testing.T, target string) b6t02bOpenWatch {
	t.Helper()
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		t.Fatalf("BLOCKED: real sentinel-open observer unavailable: %v", err)
	}
	t.Cleanup(func() {
		if err := unix.Close(fd); err != nil {
			t.Errorf("close sentinel-open observer: %v", err)
		}
	})
	wd, err := unix.InotifyAddWatch(fd, target, unix.IN_OPEN|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF|unix.IN_UNMOUNT)
	if err != nil {
		t.Fatalf("watch exact sentinel %s: %v", target, err)
	}
	return b6t02bOpenWatch{fd: fd, wd: wd}
}

func (w b6t02bOpenWatch) opens(t *testing.T) int {
	t.Helper()
	var buf [64 * 1024]byte // Many complete native inotify event records.
	count := 0
	for {
		n, err := unix.Read(w.fd, buf[:])
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if errors.Is(err, unix.EAGAIN) {
			return count
		}
		if err != nil {
			t.Fatalf("sentinel observer read failed, no-open is unproven: %v", err)
		}
		if n == 0 {
			t.Fatal("sentinel observer ended without EAGAIN; no-open is unproven")
		}
		for off := 0; off < n; {
			if n-off < unix.SizeofInotifyEvent {
				t.Fatal("truncated sentinel observer event header")
			}
			wd := int32(binary.NativeEndian.Uint32(buf[off : off+4]))
			mask := binary.NativeEndian.Uint32(buf[off+4 : off+8])
			nameLen := binary.NativeEndian.Uint32(buf[off+12 : off+16])
			if mask&(unix.IN_Q_OVERFLOW|unix.IN_IGNORED|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF|unix.IN_UNMOUNT) != 0 {
				t.Fatalf("sentinel observer lost evidence: mask=%#x", mask)
			}
			if int(wd) != w.wd {
				t.Fatalf("sentinel event watch=%d, want %d", wd, w.wd)
			}
			if uint64(nameLen) > uint64(n-off-unix.SizeofInotifyEvent) {
				t.Fatal("truncated sentinel observer event name")
			}
			if mask&unix.IN_OPEN != 0 {
				count++
			}
			off += unix.SizeofInotifyEvent + int(nameLen)
		}
	}
}

func (w b6t02bOpenWatch) controlOpen(t *testing.T, name string) {
	t.Helper()
	if got := w.opens(t); got != 0 {
		t.Fatalf("observer was not drained before positive control: %d opens", got)
	}
	// Nonblocking also makes the real FIFO control safe: no writer is needed.
	fd, err := unix.Open(name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("real positive-control open of %s: %v", name, err)
	}
	if err := unix.Close(fd); err != nil {
		t.Fatalf("close positive-control descriptor: %v", err)
	}
	if got := w.opens(t); got != 1 {
		t.Fatalf("positive control saw %d opens of the same sentinel, want exactly 1", got)
	}
	t.Log("positive control: exactly one real open of the same watched sentinel")
}

func b6t02bSentinel(t *testing.T, h b6t02bHost, role b6t02bRole, placement string) string {
	t.Helper()
	base := filepath.Dir(h.home)
	if placement == "inside-home" {
		base = h.home
	}
	dir := filepath.Join(base, "sentinel", role.name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, filepath.Base(role.rel))
	if err := os.WriteFile(target, []byte(role.sentinel), 0o600); err != nil {
		t.Fatal(err)
	}
	return target
}

func b6t02bRelativeLink(t *testing.T, target, name string) {
	t.Helper()
	// An inside-home target must be relative: containment alone could reject
	// an absolute link and hide an implementation that follows relative links.
	rel, err := filepath.Rel(filepath.Dir(name), target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(rel, name); err != nil {
		t.Fatalf("create required real link (never skip): %v", err)
	}
}

func b6t02bSameTarget(t *testing.T, source, target string) {
	t.Helper()
	sourceInfo, err := os.Stat(source)
	if err != nil {
		t.Fatalf("resolve substituted metadata path: %v", err)
	}
	targetInfo, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(sourceInfo, targetInfo) {
		t.Fatal("substituted path does not resolve to the watched sentinel inode")
	}
}

func b6t02bRefusal(t *testing.T, got workspace.ExportState, err error, role b6t02bRole) {
	t.Helper()
	var pe *PackageError
	if !errors.As(err, &pe) {
		t.Fatalf("capture error = %v, want PackageError workspace_not_exportable/%s", err, role.reason)
	}
	if pe.Code != "workspace_not_exportable" || pe.Detail["reason"] != role.reason || pe.Detail["file"] != role.rel {
		t.Fatalf("refusal = code %q, detail %v; want workspace_not_exportable reason %q file %q (never reason link)", pe.Code, pe.Detail, role.reason, role.rel)
	}
	if !reflect.DeepEqual(got, workspace.ExportState{}) {
		t.Fatalf("refused metadata returned partial capture: %+v", got)
	}
}

func TestB6T02bMetadataLinksNeverOpenTarget(t *testing.T) {
	for _, role := range b6t02bRoles() {
		for _, placement := range []string{"outside-home", "inside-home"} {
			for _, variant := range []string{"leaf-link", "ancestor-swap-before-open"} {
				t.Run(role.name+"/"+placement+"/"+variant, func(t *testing.T) {
					b6t02bOracle(t, role.name+"/"+placement+"/"+variant+" -> workspace_not_exportable/"+role.reason+"; zero target opens")
					h, want := b6t02bFixture(t)
					target := b6t02bSentinel(t, h, role, placement)
					watch := b6t02bWatch(t, target)
					watch.controlOpen(t, target)
					b6t02bRequireOrdinaryCapture(t, h, want)
					source := filepath.Join(h.home, filepath.FromSlash(role.rel))
					swaps := 0
					if variant == "leaf-link" {
						if err := os.Rename(source, source+".b6t02b-preserved"); err != nil {
							t.Fatal(err)
						}
						b6t02bRelativeLink(t, target, source)
						b6t02bSameTarget(t, source, target)
					} else {
						restore := SetBeforeLeafOpenForTest(func(rel string) {
							if rel != role.rel || swaps != 0 {
								return
							}
							ancestor := filepath.Dir(source)
							if err := os.Rename(ancestor, ancestor+".b6t02b-preserved"); err != nil {
								t.Fatal(err)
							}
							b6t02bRelativeLink(t, filepath.Dir(target), ancestor)
							swaps++
						})
						defer restore()
					}
					if got := watch.opens(t); got != 0 {
						t.Fatalf("fixture setup unexpectedly opened sentinel: %d", got)
					}
					got, err := captureWorkspace(h, b6t02bID)
					// Check before classifying err: open-then-reject is a failure.
					if opens := watch.opens(t); opens != 0 {
						t.Fatalf("capture opened forbidden %s target %d times, even though err=%v", role.name, opens, err)
					}
					if variant == "ancestor-swap-before-open" && swaps != 1 {
						t.Fatalf("last-check/before-open seam made %d swaps, want exactly 1", swaps)
					}
					b6t02bSameTarget(t, source, target)
					watch.controlOpen(t, source)
					b6t02bRefusal(t, got, err, role)
				})
			}
		}
	}
}

func TestB6T02bInstructionsNonRegularNeverOpened(t *testing.T) {
	role := b6t02bRoles()[0]
	for _, kind := range []string{"directory", "fifo"} {
		t.Run(kind, func(t *testing.T) {
			b6t02bOracle(t, "instructions/"+kind+" -> workspace_not_exportable/instructions_unreadable; zero source opens")
			h, want := b6t02bFixture(t)
			b6t02bRequireOrdinaryCapture(t, h, want)
			source := filepath.Join(h.home, filepath.FromSlash(role.rel))
			if err := os.Rename(source, source+".b6t02b-preserved"); err != nil {
				t.Fatal(err)
			}
			if kind == "directory" {
				if err := os.Mkdir(source, 0o700); err != nil {
					t.Fatal(err)
				}
			} else if err := unix.Mkfifo(source, 0o600); err != nil {
				t.Fatalf("create real FIFO (never skip): %v", err)
			}
			watch := b6t02bWatch(t, source)
			watch.controlOpen(t, source)
			got, err := captureWorkspace(h, b6t02bID)
			if opens := watch.opens(t); opens != 0 {
				t.Fatalf("capture opened non-regular instructions %d times, even though err=%v", opens, err)
			}
			watch.controlOpen(t, source)
			b6t02bRefusal(t, got, err, role)
		})
	}
}

func TestB6T02bOrdinaryMetadataCapture(t *testing.T) {
	b6t02bOracle(t, "ordinary record, delegation and instructions -> exact written values; unrelated sentinel never opened")
	h, want := b6t02bFixture(t)
	role := b6t02bRoles()[0]
	target := b6t02bSentinel(t, h, role, "outside-home")
	watch := b6t02bWatch(t, target)
	watch.controlOpen(t, target)
	b6t02bRequireOrdinaryCapture(t, h, want)
	if opens := watch.opens(t); opens != 0 {
		t.Fatalf("ordinary capture opened unrelated sentinel %d times", opens)
	}
	watch.controlOpen(t, target)
}
