//go:build evals

package evals_test

import "testing"

func TestEval_Hello(t *testing.T) {
	servers := defaultServers(t, "github", "sentry", "slack", "jira", "linear", "postgres", "datadog")
	task := "Say hello and nothing else. Do not use any tools."

	r := runTriple(t, evalParams{servers: servers}, task)
	logTriple(t, "Hello (all servers, no tool calls)", r)

	if r.Raw.Text == "" {
		t.Fatal("expected non-empty response")
	}
}
