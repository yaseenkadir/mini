//go:build evals

package evals_test

import "testing"

func TestEval_CodeSearch(t *testing.T) {
	servers := defaultServers(t, "github")
	task := "Search the codebase for authentication-related code. Identify any potential security issues or areas that look like they need improvement."

	r := runTriple(t, evalParams{servers: servers}, task)
	logTriple(t, "Code search — auth security audit (GitHub)", r)

	if r.Raw.Text == "" {
		t.Fatal("expected non-empty response")
	}
}
