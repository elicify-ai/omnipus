//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package gitevidence

// #1979 FR-012: only the ignore rules present at the saved base make a copy
// clean; rules added by the helper never hide a change (spec
// "delegation-isolated-workspace-spec.md", edge case "only gitignored files
// changed", dataset D3 rows 5 and 15).

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
)

func TestChildCopyNewIgnoreRules1979(t *testing.T) {
	rows := []struct {
		name    string
		files   map[string]string
		changed bool
	}{
		{"new_rule_in_an_existing_folder_hides_a_result", map[string]string{
			"src/.gitignore": ".gitignore\nnotes.txt\n",
			"src/notes.txt":  "the notes\n",
		}, true},
		{"new_folder_with_its_own_ignore_file_hides_a_result", map[string]string{
			"out/.gitignore": ".gitignore\nresult.txt\n",
			"out/result.txt": "the result\n",
		}, true},
		{"new_folder_whose_ignore_file_hides_everything", map[string]string{
			"report/.gitignore":  "*\n",
			"report/summary.txt": "the summary\n",
		}, true},
		{"new_folder_tree_with_an_ignore_file_deeper_down", map[string]string{
			"notes/2026/out/.gitignore": ".gitignore\nresult.txt\n",
			"notes/2026/out/result.txt": "the result\n",
		}, true},
		{"new_folder_holding_only_files_the_base_ignores", map[string]string{
			"logs/a.log":     "a\n",
			"logs/old/b.log": "b\n",
		}, false},
		{"large_folder_the_base_ignores", newRules1979ManyFiles("node_modules", 30, 10), false},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			x := xfer1979New(t)
			writeFile(t, x.source, ".gitignore", "*.log\nnode_modules/\n")
			writeFile(t, x.source, "src/main.go", "package main\n")
			x.run(t, x.source, "add", ".gitignore", "src/main.go")
			x.run(t, x.source, "commit", "-q", "-m", "ignore rules")
			x.base = x.run(t, x.source, "rev-parse", "HEAD")
			x.create(t)
			for name, body := range row.files {
				writeFile(t, x.copyDir, name, body)
			}
			if got := x.run(t, x.copyDir, "status", "--porcelain", "--untracked-files=all"); got != "" {
				t.Fatalf("setup: git status shows %q; this row is about files the ignore rules hide", got)
			}

			changed, err := CheckChildCopy(context.Background(), x.source, x.copyDir, x.branch, x.base)
			if err != nil {
				t.Fatalf("check: %v", err)
			}
			if changed != row.changed {
				t.Errorf("changed = %t, want %t (changed=false means the run end deletes the copy)", changed, row.changed)
			}
		})
	}
	t.Run("new_folder_holding_only_object_files_is_removed", newRules1979ObjectFilesRow)
}

// newRules1979ObjectFilesRow is the clean control with the removal: the base
// ignores *.o and the helper leaves a new folder holding only object files, so
// the copy counts as clean and its folder is deleted (FR-012, FR-027).
func newRules1979ObjectFilesRow(t *testing.T) {
	x := xfer1979New(t)
	writeFile(t, x.source, ".gitignore", "*.o\n")
	writeFile(t, x.source, "src/main.c", "int main(void) { return 0; }\n")
	x.run(t, x.source, "add", ".gitignore", "src/main.c")
	x.run(t, x.source, "commit", "-q", "-m", "ignore object files")
	x.base = x.run(t, x.source, "rev-parse", "HEAD")
	x.create(t)
	writeFile(t, x.copyDir, "obj/main.o", "object\n")
	writeFile(t, x.copyDir, "obj/lib/util.o", "object\n")
	if got := x.run(t, x.copyDir, "status", "--porcelain", "--untracked-files=all"); got != "" {
		t.Fatalf("setup: git status shows %q; this row is about files the base rule hides", got)
	}

	changed, err := CheckChildCopy(context.Background(), x.source, x.copyDir, x.branch, x.base)
	if err != nil || changed {
		t.Fatalf("check: changed = %t, error = %v; want a clean copy", changed, err)
	}
	res, err := RemoveChildCopy(context.Background(), x.source, x.copyDir, x.branch, x.base)
	if err != nil || res.PartlyRemoved {
		t.Fatalf("removal = %+v, error = %v; want the copy folder removed", res, err)
	}
	if _, statErr := os.Stat(x.copyDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("the clean copy still exists after the removal: stat error = %v", statErr)
	}
	if got := x.run(t, x.source, "rev-parse", "HEAD"); got != x.base {
		t.Errorf("project HEAD = %s, want the unchanged base %s", got, x.base)
	}
}

func newRules1979ManyFiles(root string, folders, files int) map[string]string {
	all := map[string]string{}
	for d := 0; d < folders; d++ {
		for f := 0; f < files; f++ {
			all[fmt.Sprintf("%s/pkg-%02d/file-%02d.js", root, d, f)] = "module.exports = 1\n"
		}
	}
	return all
}
