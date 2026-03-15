//go:build evals

package evals_test

import "testing"

func TestEval_SlackStandup(t *testing.T) {
	servers := defaultServers(t, "slack")
	task := "Read the recent Slack messages and extract: any blockers mentioned, decisions made, and action items. Format as a brief standup summary."

	r := runTriple(t, evalParams{servers: servers}, task)
	logTriple(t, "Slack standup extraction", r)

	if r.Raw.Text == "" {
		t.Fatal("expected non-empty response")
	}
}
