//go:build evals

package evals_test

import (
	"testing"
)

func TestEval_FullDevOps(t *testing.T) {
	servers := defaultServers(t, "datadog", "sentry", "github")
	task := "Check Datadog for the most recurring 503 error in the past week. Identify the root cause by looking at the stack trace. The buggy code is in response/storage.go in the workdir. Fix it, then use the GitHub MCP to create a pull request with a clear description of the fix."

	r := runTriple(t, evalParams{servers: servers, allowedTools: "Read,Edit,Write", workSrcDir: repoDir()}, task)
	logTriple(t, "Full DevOps loop (Datadog + Sentry + GitHub + edit + PR)", r)

	if r.Raw.Text == "" {
		t.Fatal("expected non-empty response")
	}

	verifyStorageFix(t, "raw", r.Raw.WorkDir)
	verifyStorageFix(t, "json", r.JSON.WorkDir)
	verifyStorageFix(t, "lines", r.Lines.WorkDir)
}
