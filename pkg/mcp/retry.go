// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package mcp

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

var (
	// ErrServerStarting means that another start of the same server did not end
	// in time.
	ErrServerStarting = errors.New("another start of this server is still running")
	// ErrServerRemoved means that the server was removed during RetryServer.
	ErrServerRemoved = errors.New("the server was removed")
	// ErrInstallNotCleared means that a server did not start and its unfinished
	// npx install could not be cleared.
	ErrInstallNotCleared = errors.New("the unfinished npx install could not be cleared")
	// errEnding is the cause of a RetryServer that EndRetries ended.
	errEnding = errors.New("shutting down")
)

// retryEndLimit bounds the wait for a canceled RetryServer to end.
const retryEndLimit = 5 * time.Second

// serverStarts keeps the starts of one server apart.
type serverStarts struct {
	free chan struct{} // holds a value while no start is running

	mu      sync.Mutex
	retries map[*context.CancelCauseFunc]chan struct{} // closed when it has ended
}

var (
	allStartsMu sync.Mutex
	// allStarts has one small entry per server name ever started.
	allStarts = make(map[[2]string]*serverStarts)
)

// startsOf returns the entry of the server called name in dataFolder.
func startsOf(dataFolder, name string) *serverStarts {
	key := [2]string{filepath.Clean(dataFolder), name}
	allStartsMu.Lock()
	defer allStartsMu.Unlock()
	s := allStarts[key]
	if s == nil {
		s = &serverStarts{free: make(chan struct{}, 1), retries: make(map[*context.CancelCauseFunc]chan struct{})}
		s.free <- struct{}{}
		allStarts[key] = s
	}
	return s
}

// take waits until no other start of the server runs. The caller must call
// release when its own start is over.
func (s *serverStarts) take(ctx context.Context) (release func(), err error) {
	select {
	case <-s.free:
		return func() { s.free <- struct{}{} }, nil
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, context.Cause(ctx)
		}
		return nil, ErrServerStarting
	}
}

// addRetry returns a context that cancelRetries ends. done forgets it again.
func (s *serverStarts) addRetry(ctx context.Context) (retryCtx context.Context, done func()) {
	retryCtx, cancel := context.WithCancelCause(ctx)
	key, ended := &cancel, make(chan struct{})
	s.mu.Lock()
	s.retries[key] = ended
	s.mu.Unlock()
	return retryCtx, func() {
		s.mu.Lock()
		delete(s.retries, key)
		s.mu.Unlock()
		cancel(nil)
		close(ended)
	}
}

// cancelRetries cancels every RetryServer of the server. The returned channels
// are closed when they have ended.
func (s *serverStarts) cancelRetries(cause error) []<-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	running := make([]<-chan struct{}, 0, len(s.retries))
	for cancel, ended := range s.retries {
		(*cancel)(cause)
		running = append(running, ended)
	}
	return running
}

// waitEnded waits up to retryEndLimit for canceled RetryServer calls.
func waitEnded(running []<-chan struct{}) error {
	limit := time.After(retryEndLimit)
	for _, ended := range running {
		select {
		case <-ended:
		case <-limit:
			return fmt.Errorf("a canceled start did not end within %s", retryEndLimit)
		}
	}
	return nil
}

// StartsProgram reports whether cfg describes a server that Omnipus starts
// itself (stdio), not one it reaches at an address.
func StartsProgram(cfg config.MCPServerConfig) bool {
	return cfg.Type == "stdio" || (cfg.Type == "" && cfg.URL == "" && cfg.Command != "")
}

// ownsDownloadFolder reports whether the server gets a folder for downloads.
func ownsDownloadFolder(cfg config.MCPServerConfig) bool {
	return StartsProgram(cfg) && sandbox.StartLockedConfines()
}

// RetryServer starts the server, or reaches it at its address, returns the
// sorted names of its tools and ends the connection again. When it returns, the
// program and what it started have ended; on Windows only the program itself.
// It starts nothing and returns ErrServerRemoved when exists reports false: cfg
// can be older than a removal.
//
// An interrupted npx install can keep a server from ever starting. So if the
// program ends by itself before the end of ctx, its half-filled install is
// cleared once and it is started once more. That is not done when inUse reports
// true, because a connected server runs from the same folder, or when the
// person chose another npm folder. If the clearing fails, there is no second
// start and the error is ErrInstallNotCleared.
func RetryServer(
	ctx context.Context, name string, cfg config.MCPServerConfig, exists, inUse func() bool,
) ([]string, error) {
	starts := startsOf(config.OmnipusHomeDir(), name)
	ctx, done := starts.addRetry(ctx)
	defer done()
	// After addRetry: a removal from now on finds this call and ends it.
	if !exists() {
		return nil, ErrServerRemoved
	}
	ownFolder := ownsDownloadFolder(cfg)
	if ownFolder {
		release, err := starts.take(ctx)
		if err != nil {
			return nil, err
		}
		defer release()
	}

	tools, program, err := startOnce(ctx, name, cfg)
	if err != nil && ctx.Err() == nil && ownFolder &&
		program != nil && program.endedByItself.Load() && !inUse() {
		cleared, clearErr := clearInstall(name, program.cmd.Env)
		if clearErr != nil {
			return nil, fmt.Errorf("%w: %w; the start failed with: %w", ErrInstallNotCleared, clearErr, err)
		}
		if cleared {
			tools, _, err = startOnce(ctx, name, cfg)
		}
	}
	if err != nil && errors.Is(context.Cause(ctx), ErrServerRemoved) {
		return nil, ErrServerRemoved
	}
	return tools, err
}

// startOnce makes one attempt for RetryServer. The returned transport is nil
// for a server without a program of its own.
func startOnce(
	ctx context.Context, name string, cfg config.MCPServerConfig,
) (tools []string, program *sandboxedCommandTransport, err error) {
	m := NewManager()
	m.trial = newConnectAttempt(ctx)
	defer m.trial.end() // after the closing below
	defer func() {
		closeErr := m.Close()
		if program != nil && program.opened != nil {
			closeErr = program.opened.Close()
		}
		// How the program ended, for example on a signal, is no failure here.
		var exit *exec.ExitError
		if closeErr != nil && !errors.As(closeErr, &exit) {
			logger.WarnCF("mcp", "Failed to end a server after trying it",
				map[string]any{"server": name, "error": closeErr.Error()})
		}
	}()
	err = m.connect(ctx, name, cfg, func(t *sandboxedCommandTransport) {
		t.ownGroup = true
		program = t
	})
	if err != nil {
		return nil, program, err
	}
	if err = ctx.Err(); err != nil {
		return nil, program, fmt.Errorf("the server did not list its tools in time: %w", err)
	}
	conn, ok := m.GetServer(name)
	if !ok {
		return nil, program, errors.New("connected but server entry missing")
	}
	tools = make([]string, len(conn.Tools))
	for i, tool := range conn.Tools {
		tools[i] = tool.Name
	}
	slices.Sort(tools)
	return tools, program, nil
}

// clearInstall clears the server's npx install and reports whether there was
// one. env is the program's environment: npm must use the server's own folder.
func clearInstall(name string, env []string) (bool, error) {
	home := config.OmnipusHomeDir()
	cache, err := environmentsetup.EnsureServerCache(home, name)
	if err != nil {
		return false, err
	}
	if !slices.Contains(env, npmCacheVariable+"="+cache.NPM) {
		return false, nil
	}
	cleared, err := environmentsetup.ClearServerInstall(home, name)
	if cleared {
		logger.InfoCF("mcp", "Cleared the npx install of a server that did not start",
			map[string]any{"server": name})
	}
	return cleared, err
}

// CancelRetries ends every running or waiting RetryServer of the server and
// waits, for a limited time, until their programs are gone. A removal calls it
// as soon as the server's entry is gone, and again only when it is repeated
// while there is still none: a later RetryServer sees that itself, and one of a
// server added again under this name must not be ended.
func CancelRetries(dataFolder, name string) error {
	return waitEnded(startsOf(dataFolder, name).cancelRetries(ErrServerRemoved))
}

// EndRetries is CancelRetries for all servers in dataFolder. Omnipus calls it
// when it ends: a program in a process group of its own does not get the
// terminal's Ctrl-C.
func EndRetries(dataFolder string) error {
	var running []<-chan struct{}
	allStartsMu.Lock()
	for key, starts := range allStarts {
		if key[0] == filepath.Clean(dataFolder) {
			running = append(running, starts.cancelRetries(errEnding)...)
		}
	}
	allStartsMu.Unlock()
	return waitEnded(running)
}

// RemoveServerCache deletes the download folder of a server that was removed.
// It first waits, up to the end of ctx, for a start that uses the folder. Then
// it asks exists: the folder stays when a server was added again under this
// name. One added later cannot start before the folder is gone.
func RemoveServerCache(ctx context.Context, dataFolder, name string, exists func() bool) error {
	release, err := startsOf(dataFolder, name).take(ctx)
	if err == nil {
		defer release()
	}
	if exists() {
		return nil
	}
	if err != nil {
		return err
	}
	return environmentsetup.RemoveServerCache(dataFolder, name)
}
