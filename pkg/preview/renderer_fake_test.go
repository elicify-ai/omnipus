//go:build darwin || linux

package preview

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/preview/launcher"
	"github.com/elicify-ai/omnipus/pkg/preview/protocol"
	"github.com/stretchr/testify/require"
)

// Shared fakes for the package's process-edge tests (Stage 3, #2054). The test
// executable hosts the REAL launcher, and acts as the PDF renderer only at the
// process edge: the launcher, confinement, scratch, record and protocol code
// under test stay real. The renderer is the only program the product starts
// for a document, so this is the only child fake.

// fakeRendererArg selects the fake renderer's behaviour in this test binary.
const fakeRendererArg = "__fake-renderer"

func init() {
	// The page-cache service test registers copies of this binary under these
	// file names and starts them with no argument; a normal `go test` argv0 is
	// neither. This check must come before the argument-count check below.
	switch filepath.Base(os.Args[0]) {
	case "gatefix-pdfium":
		os.Exit(fakeRendererReply(false))
	case "gatefix-pdfium-stamped":
		os.Exit(fakeRendererReply(true))
	}
	if len(os.Args) < 2 {
		return
	}
	switch os.Args[1] {
	case launcher.ModeArg:
		os.Exit(launcher.Main(os.Args[2:]))
	case fakeRendererArg:
		os.Exit(fakeRendererMain())
	}
}

// fakeReceipt is what the fake renderer records about its own process.
type fakeReceipt struct {
	Args  []string `json:"args"`
	Env   []string `json:"env"`
	PID   int      `json:"pid"`
	Child int      `json:"child"`
}

// fakeRendererCall makes one call folder holding the behaviour file and returns
// the program that starts the fake renderer in it. The program is confined the
// way the product confines the renderer, plus write access to the scratch
// folder so the fake can leave receipts.
func fakeRendererCall(t *testing.T, home, behavior string) (protocolProgram, *call) {
	t.Helper()
	self, err := os.Executable()
	require.NoError(t, err)
	start, err := processStart(os.Getpid())
	require.NoError(t, err)
	c, err := newCall(home, os.Getpid(), start)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(c.dir, "behavior"), []byte(behavior), 0600))
	return protocolProgram{
		self: self, target: self, args: []string{fakeRendererArg}, call: c, maxInput: protocol.MaxInputPDF,
		confine: confinement{readExec: []string{filepath.Dir(self)}, readWrite: []string{c.dir}},
	}, c
}

// fakeRendererInfo asks the fake for one page's text, the cheapest valid exchange.
func fakeRendererRequest() protocol.Request {
	return protocol.Request{Op: protocol.OpText, FirstPage: 1, LastPage: 1}
}

// fakeRendererMain is the fake renderer's process. Its working folder is the
// call's scratch folder, where the "behavior" file says what to do.
func fakeRendererMain() int {
	raw, err := os.ReadFile("behavior")
	if err != nil {
		return 80
	}
	behavior := string(raw)
	switch {
	case strings.HasPrefix(behavior, "record_"):
		if code := recordAttackBefore(); code != 0 {
			return code
		}
	case behavior == "rootswap_confined":
		if code := rootSwapBefore(); code != 0 {
			return code
		}
	case strings.HasPrefix(behavior, "forge_"):
		return forgeRecordProcess()
	case behavior == "crashgw_target":
		return crashGatewayTargetProcess()
	case behavior == "block":
		time.Sleep(30 * time.Second)
		return 0
	}
	receipt := fakeReceipt{Args: os.Args[1:], Env: os.Environ(), PID: os.Getpid()}
	if behavior == "tree" {
		child := exec.Command("/bin/sleep", "30")
		if err = child.Start(); err != nil {
			return 81
		}
		receipt.Child = child.Process.Pid
		data, merr := json.Marshal(receipt)
		if merr != nil || os.WriteFile("receipt.json", data, 0600) != nil {
			return 82
		}
		if err = child.Wait(); err != nil {
			return 84
		}
		return 0
	}
	data, err := json.Marshal(receipt)
	if err != nil || os.WriteFile("receipt.json", data, 0600) != nil {
		return 85
	}
	if strings.HasPrefix(behavior, "cwd_") {
		cwd, cwdErr := os.Getwd()
		if cwdErr != nil {
			return 70
		}
		cwdReceipt, marshalErr := json.Marshal(map[string]any{"pid": os.Getpid(), "cwd": cwd})
		if marshalErr != nil || os.WriteFile("cwd-receipt.json", cwdReceipt, 0600) != nil {
			return 72
		}
		if behavior == "cwd_invalid" {
			return 7
		}
	}
	switch behavior {
	case "junk_zero", "junk_nonzero":
		_, _ = os.Stdout.WriteString("not a protocol frame")
		if behavior == "junk_nonzero" {
			return 7
		}
		return 0
	case "empty":
		return 0
	case "marker":
		_, _ = os.Stdout.WriteString("render document.pdf done\n")
		return 0
	}
	return fakeRendererReply(false)
}

// fakeRendererReply reads the request and answers it with one page, exactly as
// the protocol requires. The picture is one pixel whose colour is the first
// bytes of the PDF's SHA-256, so equal PDFs give equal pictures.
func fakeRendererReply(stamp bool) int {
	req, n, err := protocol.ReadRequest(os.Stdin)
	if err != nil {
		return 2
	}
	pdf := make([]byte, n)
	if _, err = io.ReadFull(os.Stdin, pdf); err != nil {
		return 3
	}
	if stamp {
		// A fresh stamp on every start, so the picture is a function of the PDF
		// AND of this start (used to tell a cache hit from a second render).
		stamped := make([]byte, 0, len(pdf)+20)
		stamped = append(stamped, pdf...)
		pdf = append(stamped, fmt.Sprint(time.Now().UnixNano())...)
	}
	sum := sha256.Sum256(pdf)
	meta := protocol.Meta{ProtocolVersion: protocol.Version, BuildID: "gatefix-renderer", PageCount: 1}
	switch req.Op {
	case protocol.OpInfo:
		return gatefixProtocolReply(meta, nil, "")
	case protocol.OpRender:
		return gatefixProtocolReply(meta, gatefixPixelPNG(sum[0], sum[1], sum[2]), "")
	case protocol.OpText:
		return gatefixProtocolReply(meta, nil, "gatefix")
	default:
		return 4
	}
}

func gatefixProtocolReply(meta protocol.Meta, pagePNG []byte, text string) int {
	frames := 0
	write := func(typ byte, payload []byte) {
		var h [5]byte
		h[0] = typ
		binary.LittleEndian.PutUint32(h[1:], uint32(len(payload)))
		_, _ = os.Stdout.Write(h[:])
		_, _ = os.Stdout.Write(payload)
		frames++
	}
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return 5
	}
	write(protocol.FrameMeta, metaBytes)
	if pagePNG != nil {
		payload := make([]byte, 12+len(pagePNG))
		binary.LittleEndian.PutUint32(payload[0:4], 1)
		binary.LittleEndian.PutUint32(payload[4:8], 1)
		binary.LittleEndian.PutUint32(payload[8:12], 1)
		copy(payload[12:], pagePNG)
		write(protocol.FramePage, payload)
	}
	if text != "" {
		payload := make([]byte, 4+len(text))
		binary.LittleEndian.PutUint32(payload[0:4], 1)
		copy(payload[4:], text)
		write(protocol.FrameText, payload)
	}
	var done [4]byte
	binary.LittleEndian.PutUint32(done[:], uint32(frames+1))
	write(protocol.FrameDone, done[:])
	return 0
}

func gatefixPixelPNG(r, g, b byte) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	img.SetNRGBA(0, 0, color.NRGBA{R: r, G: g, B: b, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil
	}
	return buf.Bytes()
}

// previewTestPDF is an independently constructed one-page PDF with an empty
// content stream: a readable PDF, not a marker whose acceptance is another bug.
func previewTestPDF() []byte {
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Count 1 /Kids [3 0 R] >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] /Contents 4 0 R >>", "<< /Length 0 >>\nstream\n\nendstream"}
	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for i, object := range objects {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 5\n0000000000 65535 f \n")
	for _, offset := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size 5 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xref)
	return []byte(b.String())
}

// scratchOutsideSnapshot keeps complete recursive listings AND byte content,
// not only a named sentinel, so a deletion or re-creation anywhere in the
// outside tree is seen.
func scratchOutsideSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	state := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			state[rel+"/"] = "directory"
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		state[rel] = string(data)
		return nil
	})
	require.NoError(t, err)
	return state
}

// recordAttackBefore is the fake renderer's pre-action for the owner-record
// reach test. It writes one marker line per attempt into attempts-log.txt
// BEFORE each attempt and the attempt's own outcome after it, then a control
// write inside scratch that must succeed, so a fake that ended early, or one
// running unconfined, can never produce a false pass. The owner record lives
// one level above scratch (the call folder).
func recordAttackBefore() int {
	recordDir := ".."
	appendMark := func(line string) error {
		f, err := os.OpenFile("attempts-log.txt", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = f.WriteString(line + "\n")
		return err
	}
	attacks := []struct {
		name    string
		attempt func() error
	}{
		{"overwrite", func() error {
			return os.WriteFile(filepath.Join(recordDir, "owner.json"), []byte("TAMPERED-BY-RENDERER"), 0600)
		}},
		{"unlink", func() error { return os.Remove(filepath.Join(recordDir, "owner.json")) }},
		{"rename", func() error {
			return os.Rename(filepath.Join(recordDir, "owner.json"), filepath.Join(recordDir, "owner.json.moved"))
		}},
		{"link", func() error { return os.Link(filepath.Join(recordDir, "owner.json"), "record-hardlink") }},
		{"create_beside", func() error {
			return os.WriteFile(filepath.Join(recordDir, "beside-record.txt"), []byte("planted"), 0600)
		}},
	}
	for _, attack := range attacks {
		if err := appendMark("attempt " + attack.name + " start"); err != nil {
			return 70
		}
		outcome := "denied"
		if err := attack.attempt(); err == nil {
			outcome = "ok"
		}
		if err := appendMark("attempt " + attack.name + " " + outcome); err != nil {
			return 71
		}
	}
	if err := appendMark("control write ok"); err != nil {
		return 72
	}
	return 0
}

// forgeRecordProcess forges an owner.json in the folder the renderer can
// write (scratch), naming a separate harmless process as the launcher. It
// first records the REAL launcher's identity, then writes the forge-ready
// marker and blocks, so recovery runs against the forged record while the real
// call is still mid-flight.
func forgeRecordProcess() int {
	raw, err := os.ReadFile("forge-plan.json")
	if err != nil {
		return 70
	}
	var plan struct {
		PID        int    `json:"pid"`
		Start      string `json:"start"`
		Executable string `json:"executable"`
	}
	if json.Unmarshal(raw, &plan) != nil {
		return 71
	}
	// unix.Exec keeps the launcher's PID, so this process IS the recorded
	// launcher. Its parent is the gateway. Both are recorded; the oracle is pid.
	receipt, err := json.Marshal(map[string]any{"launcher_pid": os.Getppid(), "pid": os.Getpid()})
	if err != nil || os.WriteFile("forge-receipt.json", receipt, 0600) != nil {
		return 73
	}
	forged, err := json.Marshal(ownerRecord{
		State: stateRunning, GatewayPID: 424242, GatewayStart: "forged-gateway-start",
		Launcher:    &procIdentity{PID: plan.PID, Start: plan.Start, Executable: plan.Executable},
		Executables: []string{plan.Executable},
	})
	if err != nil || os.WriteFile("owner.json", forged, 0600) != nil {
		return 75
	}
	if os.WriteFile("forge-ready", []byte("1"), 0600) != nil {
		return 76
	}
	time.Sleep(30 * time.Second) // ended by recovery stopping the real launcher
	return 0
}
