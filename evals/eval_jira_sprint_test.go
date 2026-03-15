//go:build evals

package evals_test

import "testing"

func TestEval_JiraSprint(t *testing.T) {
	servers := defaultServers(t, "jira", "linear", "slack")
	task := "Check Jira and Linear for in-progress and high-priority tickets assigned to me or unassigned. Also check Slack for any urgent messages. Tell me what I should work on first today."

	r := runTriple(t, evalParams{servers: servers}, task)
	logTriple(t, "Sprint priorities (Jira + Linear + Slack)", r)

	if r.Raw.Text == "" {
		t.Fatal("expected non-empty response")
	}
}
