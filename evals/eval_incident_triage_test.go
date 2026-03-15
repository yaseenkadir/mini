//go:build evals

package evals_test

import "testing"

func TestEval_IncidentTriage(t *testing.T) {
	servers := defaultServers(t, "sentry", "slack", "github")
	task := "We have a production incident. Check Sentry errors, look at related GitHub issues and PRs, and check Slack for any discussion. Produce a one-paragraph incident summary with the most likely root cause and recommended next steps."

	r := runTriple(t, evalParams{servers: servers}, task)
	logTriple(t, "Incident triage (Sentry + GitHub + Slack)", r)

	if r.Raw.Text == "" {
		t.Fatal("expected non-empty response")
	}
}
