//go:build evals

package evals_test

import "testing"

func TestEval_ConfluenceFeature(t *testing.T) {
	servers := defaultServers(t, "notion", "github")
	task := "Search our documentation (Notion) for any feature specs or technical designs. Then check GitHub for related issues. Summarize the most important pending feature work and outline an implementation plan."

	r := runTriple(t, evalParams{servers: servers}, task)
	logTriple(t, "Spec → implementation plan (Notion + GitHub)", r)

	if r.Raw.Text == "" {
		t.Fatal("expected non-empty response")
	}
}
