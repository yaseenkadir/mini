package registry_test

import (
	"encoding/json"
	"testing"

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/registry"
	"github.com/minimcp/minimcp/internal/transport"
)

func defs(names ...string) []transport.ToolDefinition {
	out := make([]transport.ToolDefinition, len(names))
	for i, n := range names {
		out[i] = transport.ToolDefinition{Name: n, Description: "desc for " + n, InputSchema: json.RawMessage(`{}`)}
	}
	return out
}

func TestAddAndLookup(t *testing.T) {
	r := registry.New()
	r.AddServer("ci", defs("getBuild", "listBuilds"), nil)

	e, err := r.Lookup("ci.getBuild")
	if err != nil {
		t.Fatal(err)
	}
	if e.FullName != "ci.getBuild" {
		t.Fatalf("expected ci.getBuild, got %s", e.FullName)
	}
}

func TestLookupMissing(t *testing.T) {
	r := registry.New()
	_, err := r.Lookup("ci.nope")
	if err == nil {
		t.Fatal("expected error for unknown tool")
	}
}

func TestHiddenToolsNotIndexed(t *testing.T) {
	r := registry.New()
	perm := &config.PermissionsConfig{Hidden: []string{"adminSettings"}}
	r.AddServer("ci", defs("getBuild", "adminSettings"), perm)

	all := r.All()
	for _, e := range all {
		if e.Name == "ci.adminSettings" {
			t.Fatal("hidden tool should not appear in All()")
		}
	}
}

func TestProtectedPermission(t *testing.T) {
	r := registry.New()
	perm := &config.PermissionsConfig{Protected: []string{"deleteIssue"}}
	r.AddServer("jira", defs("getIssue", "deleteIssue"), perm)

	e, _ := r.Lookup("jira.deleteIssue")
	if e.Permission != config.PermProtected {
		t.Fatalf("expected protected, got %s", e.Permission)
	}
}

func TestRemoveServer(t *testing.T) {
	r := registry.New()
	r.AddServer("ci", defs("getBuild"), nil)
	r.RemoveServer("ci")

	_, err := r.Lookup("ci.getBuild")
	if err == nil {
		t.Fatal("expected error after server removal")
	}
}

func TestSearch(t *testing.T) {
	r := registry.New()
	r.AddServer("ci", defs("getBuild", "listPipelines"), nil)

	results := r.Search("build")
	if len(results) != 1 || results[0].Name != "ci.getBuild" {
		t.Fatalf("unexpected search results: %v", results)
	}
}
