package api

import "testing"

func TestAgentRoles(t *testing.T) {
	if len(agentRoles) < 8 {
		t.Fatalf("want >=8 builtin roles, got %d", len(agentRoles))
	}
	r, ok := agentRoleByID("debugger")
	if !ok || r.Prompt == "" || r.Name == "" {
		t.Fatalf("debugger role missing prompt")
	}
	if _, ok := agentRoleByID("general"); !ok {
		t.Fatalf("general role missing")
	}
	if _, ok := agentRoleByID("not-exist"); ok {
		t.Fatalf("unknown role should not resolve")
	}
}
