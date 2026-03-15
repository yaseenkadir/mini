//go:build evals

package evals_test

import "testing"

func TestEval_DBInvestigation(t *testing.T) {
	servers := defaultServers(t, "postgres")
	task := "Query the database to find the slowest queries and tables with the most dead tuples. Summarize what needs attention."

	r := runTriple(t, evalParams{servers: servers}, task)
	logTriple(t, "DB investigation (Postgres)", r)

	if r.Raw.Text == "" {
		t.Fatal("expected non-empty response")
	}
}
