package api

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"badseed.local/internal/store"
)

func (a *API) execAgentTool(ctx context.Context, root, name string, args map[string]any, callID string) agentToolOutcome {
	return a.execAgentToolForUser(ctx, store.User{}, root, name, args, callID)
}

func TestExecAgentGlob(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for rel, body := range map[string]string{"a.go": "package a", "src/b.go": "package b", "src/sub/c.go": "package c", "src/readme.md": "# hi"} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := &API{}
	out := a.execAgentTool(context.Background(), root, "glob", map[string]any{"pattern": "**/*.go"}, "call1")
	if out.IsError {
		t.Fatalf("unexpected error: %s", out.Output)
	}
	for _, name := range []string{"a.go", "src/b.go", "src/sub/c.go"} {
		if !strings.Contains(out.Output, name) {
			t.Errorf("missing %s in %q", name, out.Output)
		}
	}
	if strings.Contains(out.Output, "readme.md") {
		t.Errorf("markdown should not match *.go: %q", out.Output)
	}
	out = a.execAgentTool(context.Background(), root, "glob", map[string]any{"pattern": "../*.go"}, "call2")
	if !out.IsError {
		t.Fatal("expected traversal pattern to fail")
	}
}

func TestExecAgentWebfetchRejectsLocalhost(t *testing.T) {
	a := &API{}
	for _, u := range []string{"http://127.0.0.1:8080/", "http://169.254.169.254/latest/meta-data/", "file:///etc/passwd"} {
		out := a.execAgentTool(context.Background(), t.TempDir(), "webfetch", map[string]any{"url": u}, "call1")
		if !out.IsError {
			t.Fatalf("expected %s to be blocked, got %q", u, out.Output)
		}
	}
}

func TestAgentToolApprovalCoversNewTools(t *testing.T) {
	for _, name := range []string{"glob", "webfetch"} {
		if toolNeedsApproval("confirm", name) {
			t.Errorf("%s is read-only and should not require approval", name)
		}
	}
	if !toolNeedsApproval("confirm", "write") || !toolNeedsApproval("confirm", "bash") {
		t.Error("write/bash must require approval in confirm mode")
	}
}
