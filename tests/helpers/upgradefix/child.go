package upgradefix

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
)

// ChildFlag marks the re-run test binary as one start of Omnipus.
const ChildFlag = "--skill-upgrade-child"

// StopExitCode is the exit code of a child stopped by the write seam.
const StopExitCode = 73

// Steps of a start. StepsAll is C-19 step A (agent records) and then steps B
// and C inside config.LoadConfig; StepsAgents stops after step A.
const (
	StepsAll    = "AB"
	StepsAgents = "A"
)

const (
	envHome   = "S110_HOME"
	envStopAt = "S110_STOP_AT"
	envSteps  = "S110_STEPS"
	envLog    = "S110_LOG"
	envWrites = "S110_WRITES"
)

// IsChild reports whether this test binary was started as a child start.
func IsChild() bool { return slices.Contains(os.Args, ChildFlag) }

// WriteRecord is one call of fileutil.WriteFileAtomic seen by the write seam,
// recorded BEFORE the write happens.
type WriteRecord struct {
	N       int    `json:"n"`
	Path    string `json:"path"` // relative to the data folder when inside it
	Len     int    `json:"len"`
	SHA256  string `json:"sha256"`
	Payload []byte `json:"payload"` // what would have been written
	Stopped bool   `json:"stopped,omitempty"`
}

// LogLine is one entry of the child's log file.
type LogLine struct {
	Level   string // "warn", "error", ...
	Message string
	Raw     string // the whole JSON line (every field)
}

// Start describes one start of Omnipus on a data folder.
type Start struct {
	// TestName is the top-level test function hosting the child branch.
	TestName string
	Home     string
	// StopAt, when > 0, ends the process with StopExitCode before the
	// StopAt-th atomic write happens (that write is recorded as Stopped).
	StopAt int
	// Steps is StepsAll (the default) or StepsAgents.
	Steps string
}

// Result is what one start left behind.
type Result struct {
	ExitCode int
	// Writes are the writes that went through, in order.
	Writes []WriteRecord
	// Stopped is the write the process was stopped before, if any.
	Stopped *WriteRecord
	Log     []LogLine
	Output  string
}

// RunChild is the child branch of a hosting test: it runs one start with the
// real entries and the write seam, and returns (or ends the process through
// the seam). It fails BLOCKED when a seam is not wired.
func RunChild(t *testing.T) {
	t.Helper()
	home := os.Getenv(envHome)
	if home == "" {
		t.Fatal("child start: no data folder given")
	}
	setFault := SetWriteFault(t)
	convert := ConvertAgentRecords(t)
	t.Setenv(config.EnvHome, home)
	if err := logger.EnableFileLogging(os.Getenv(envLog)); err != nil {
		t.Fatalf("child start: enable the log file: %v", err)
	}
	t.Cleanup(logger.DisableFileLogging)

	stopAt := 0
	if raw := os.Getenv(envStopAt); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			t.Fatalf("child start: stop point %q is not a number: %v", raw, err)
		}
		stopAt = n
	}
	writesPath := os.Getenv(envWrites)
	var mu sync.Mutex
	count := 0
	restore := setFault(func(path string, data []byte) error {
		mu.Lock()
		defer mu.Unlock()
		count++
		sum := sha256.Sum256(data)
		rec := WriteRecord{
			N: count, Path: relativeTo(home, path), Len: len(data),
			SHA256: hex.EncodeToString(sum[:]), Payload: data, Stopped: stopAt > 0 && count == stopAt,
		}
		appendWriteRecord(t, writesPath, rec)
		if rec.Stopped {
			os.Exit(StopExitCode) // before the write: a real process stop, not a returned state
		}
		return nil
	})
	t.Cleanup(restore)

	steps := os.Getenv(envSteps)
	if steps == "" {
		steps = StepsAll
	}
	if _, err := convert(home, agentstore.New(home)); err != nil {
		t.Errorf("child start: step A returned an error: %v", err)
	}
	if steps == StepsAll {
		if _, err := config.LoadConfig(filepath.Join(home, ConfigRel)); err != nil {
			t.Errorf("child start: config.LoadConfig returned an error: %v", err)
		}
	}
}

func relativeTo(home, path string) string {
	rel, err := filepath.Rel(home, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return path
	}
	return filepath.ToSlash(rel)
}

func appendWriteRecord(t *testing.T, path string, rec WriteRecord) {
	t.Helper()
	line, err := json.Marshal(rec)
	if err != nil {
		t.Fatalf("child start: encode a write record: %v", err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("child start: open the write log: %v", err)
	}
	defer file.Close()
	if _, err := file.Write(append(line, '\n')); err != nil {
		t.Fatalf("child start: append to the write log: %v", err)
	}
	if err := file.Sync(); err != nil {
		t.Fatalf("child start: sync the write log: %v", err)
	}
}

// RunStart runs one start as a real child process of the test binary and
// reads back its write log and its log file. It never inspects the data
// folder: the caller reads the actual files.
func RunStart(t testing.TB, s Start) Result {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("locate the test binary: %v", err)
	}
	dir := t.TempDir()
	logPath := filepath.Join(dir, "startup.jsonl")
	writesPath := filepath.Join(dir, "writes.jsonl")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^"+s.TestName+"$", "-test.v", "--", ChildFlag)
	stop := ""
	if s.StopAt > 0 {
		stop = strconv.Itoa(s.StopAt)
	}
	cmd.Env = append(os.Environ(),
		envHome+"="+s.Home, envStopAt+"="+stop, envSteps+"="+s.Steps, envLog+"="+logPath, envWrites+"="+writesPath)
	out, runErr := cmd.CombinedOutput()
	res := Result{Output: string(out)}
	var exit *exec.ExitError
	switch {
	case runErr == nil:
	case errors.As(runErr, &exit):
		res.ExitCode = exit.ExitCode()
	default:
		t.Fatalf("start the child process: %v\n%s", runErr, out)
	}
	for _, rec := range readWriteRecords(t, writesPath) {
		if rec.Stopped {
			stopped := rec
			res.Stopped = &stopped
			continue
		}
		res.Writes = append(res.Writes, rec)
	}
	res.Log = readLogLines(t, logPath)
	return res
}

func readWriteRecords(t testing.TB, path string) []WriteRecord {
	t.Helper()
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("read the child's write log: %v", err)
	}
	var out []WriteRecord
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 1<<20), 1<<26)
	for scanner.Scan() {
		if len(bytes.TrimSpace(scanner.Bytes())) == 0 {
			continue
		}
		var rec WriteRecord
		if err := json.Unmarshal(scanner.Bytes(), &rec); err != nil {
			t.Fatalf("parse a write record: %v\n%s", err, scanner.Bytes())
		}
		out = append(out, rec)
	}
	return out
}

// ReadLogFile parses a log file written by the production logger's file sink
// (one JSON object per line) into LogLine entries; a missing file is empty.
func ReadLogFile(t testing.TB, path string) []LogLine { return readLogLines(t, path) }

func readLogLines(t testing.TB, path string) []LogLine {
	t.Helper()
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("read the child's log file: %v", err)
	}
	var out []LogLine
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 1<<20), 1<<26)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal(line, &entry); err != nil {
			t.Fatalf("parse a log line: %v\n%s", err, line)
		}
		level, _ := entry["level"].(string)
		message, _ := entry["message"].(string)
		out = append(out, LogLine{Level: strings.ToLower(level), Message: message, Raw: string(line)})
	}
	return out
}
