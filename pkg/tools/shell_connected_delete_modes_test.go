//go:build linux || darwin

package tools

import "testing"

func cdelRunModeRows(t *testing.T, sandboxOn bool) {
	t.Helper()
	rows := []struct {
		label   string
		opts    cdelOptions
		command func(*cdelWorld) string
	}{
		{"auto-off-no-card", cdelOptions{mountName: cdelNamePlain, mode: ShellModeAsk}, func(*cdelWorld) string {
			return "rm -r " + cdelQuote(cdelNamePlain+"/")
		}},
		{"god-mode", cdelOptions{mountName: cdelNamePlain, mode: ShellModeGod, godMode: true}, func(*cdelWorld) string {
			return "rm -r " + cdelQuote(cdelNamePlain+"/")
		}},
		{"task-row", cdelOptions{mountName: cdelNamePlain, mode: ShellModeAuto, task: true}, func(*cdelWorld) string {
			return "rm -r " + cdelQuote(cdelNamePlain+"/")
		}},
		{"auto-off-pattern", cdelOptions{mountName: cdelNamePlain, mode: ShellModeAsk, withPlainDir: true}, func(*cdelWorld) string {
			return "rm -rf *"
		}},
		{"god-mode-pattern", cdelOptions{mountName: cdelNamePlain, mode: ShellModeGod, godMode: true, withPlainDir: true}, func(*cdelWorld) string {
			return "rm -rf *"
		}},
		{"auto-off-real-path", cdelOptions{mountName: cdelNamePlain, mode: ShellModeAsk}, func(w *cdelWorld) string {
			return "rm -r " + cdelQuote(w.host+"/")
		}},
		{"god-mode-real-path", cdelOptions{mountName: cdelNamePlain, mode: ShellModeGod, godMode: true}, func(w *cdelWorld) string {
			return "rm -r " + cdelQuote(w.host+"/")
		}},
	}
	for _, row := range rows {
		t.Run(row.label, func(t *testing.T) {
			cdelRefusalCaseWith(t, sandboxOn, row.opts, nil, row.command, nil, nil)
		})
	}
}
