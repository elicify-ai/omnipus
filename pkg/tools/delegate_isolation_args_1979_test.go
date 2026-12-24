// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// #1979 FR-031: the isolation argument of delegate(action="run"). The path
// rules themselves are the launcher's checks (pkg/agent).

import (
	"context"
	"strings"
	"testing"
)

func TestDelegateIsolationArgs1979_Parse(t *testing.T) {
	rows := []struct {
		name    string
		args    map[string]any
		repo    string
		wantErr string
	}{
		{"absent", map[string]any{}, "", ""},
		{"null", map[string]any{"isolation": nil}, "", ""},
		{"repo", map[string]any{"isolation": map[string]any{"repo": "work/proj"}}, "work/proj", ""},
		{"not an object", map[string]any{"isolation": "work/proj"}, "", "isolation must be an object with one field, repo"},
		{"extra key", map[string]any{"isolation": map[string]any{"repo": "work/p", "base": "main"}}, "", "invalid_argument: isolation.base (isolation takes only repo)"},
		{"empty repo", map[string]any{"isolation": map[string]any{"repo": "  "}}, "", "isolation.repo is required"},
		{"missing repo", map[string]any{"isolation": map[string]any{}}, "", "isolation.repo is required"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			got, present, err := parseDelegateIsolation(row.args)
			if row.wantErr != "" {
				if err == nil || !strings.HasPrefix(err.Error(), row.wantErr) {
					t.Fatalf("err = %v, want prefix %q", err, row.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if row.repo == "" && present {
				t.Fatalf("got %+v, want none", got)
			}
			if row.repo != "" && (!present || got.Repo != row.repo) {
				t.Fatalf("got %+v present=%v, want repo %q", got, present, row.repo)
			}
		})
	}
}

func TestDelegateIsolationArgs1979_RefusedOutsideRun(t *testing.T) {
	tool := NewDelegateTool("", 0, 0)
	tool.SetSessionMessagingEnabled(func() bool { return true })
	for _, action := range []string{"status", "peek", "message", "stop"} {
		res := tool.Execute(context.Background(), map[string]any{
			"action": action, "isolation": map[string]any{"repo": "work/proj"},
		})
		if res == nil || !res.IsError || res.ForLLM != `invalid_argument: isolation (accepted on action="run" only)` {
			t.Fatalf("action %s: result = %+v, want the run-only refusal", action, res)
		}
	}
}

func TestDelegateIsolationArgs1979_SchemaAndDescription(t *testing.T) {
	tool := NewDelegateTool("", 0, 0)
	props, _ := tool.Parameters()["properties"].(map[string]any)
	iso, ok := props["isolation"].(map[string]any)
	if !ok {
		t.Fatal("parameters carry no isolation object")
	}
	if iso["type"] != "object" || iso["additionalProperties"] != false {
		t.Fatalf("isolation schema = %+v, want a closed object", iso)
	}
	repo, _ := iso["properties"].(map[string]any)["repo"].(map[string]any)
	if repo == nil || repo["type"] != "string" {
		t.Fatalf("isolation.repo schema = %+v", repo)
	}
	if desc, _ := repo["description"].(string); !strings.Contains(desc, "a project folder with checked-out files") {
		t.Fatalf("isolation.repo description = %q", desc)
	}
	d := tool.Description()
	for _, want := range []string{"isolation", "a project folder with checked-out files", "isolation_path", "isolation_branch", "isolation_changed", "never merged",
		"complete git copy", "isolation_branch (only once the branch is in the project)", "don't run git in the helper's folder"} {
		if !strings.Contains(d, want) {
			t.Errorf("description lacks %q", want)
		}
	}
	// A complete copy with its own .git: nothing is linked to the source.
	if strings.Contains(d, "linked git copy") {
		t.Errorf("description still promises a linked copy: %q", d)
	}
	// The isolation parameter's own description says the same: a model reads
	// it beside the tool description.
	param, _ := iso["description"].(string)
	if !strings.Contains(param, "its own complete git copy") || strings.Contains(param, "linked") {
		t.Errorf("isolation parameter description = %q, want its own complete git copy", param)
	}
}
