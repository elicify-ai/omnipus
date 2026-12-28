// shell_blind_preflight.go carries the folder a command starts in to the
// checks that run before it. A command that cannot be read shows no card under
// Auto-approve: it gets no extra folder (planAutoCommand), and the same internet
// access as every other command (networkForCall).

package tools

import "context"

var ctxKeyShellRunCWD = &toolCtxKey{"shellRunCWD"}

// withShellRunCWD carries executeRun's resolved working directory to the
// checks before the start, so they judge the command exactly as executeRun's
// later guard does.
func withShellRunCWD(ctx context.Context, cwd string) context.Context {
	return context.WithValue(ctx, ctxKeyShellRunCWD, cwd)
}

// shellRunCWD returns the cwd executeRun resolved for this call, else the
// turn's base directory (a direct enforceShellPermissionMode caller).
func (t *ExecTool) shellRunCWD(ctx context.Context) string {
	if cwd, ok := ctx.Value(ctxKeyShellRunCWD).(string); ok && cwd != "" {
		return cwd
	}
	if d := TurnWorkspaceDir(ctx); d != "" {
		return d
	}
	return t.workingDir
}
