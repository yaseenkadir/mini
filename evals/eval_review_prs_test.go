//go:build evals

package evals_test

import "testing"

func TestEval_ReviewPRs(t *testing.T) {
	servers := defaultServers(t, "github")
	task := "List the open pull requests. For each PR report: number, title, author, and state. Flag any that look security-sensitive. Keep your summary concise."

	r := runTriple(t, evalParams{servers: servers}, task)
	logTriple(t, "Review Open PRs (GitHub)", r)
}
