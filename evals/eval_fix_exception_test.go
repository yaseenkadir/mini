//go:build evals

package evals_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestEval_FixException(t *testing.T) {
	servers := defaultServers(t, "sentry", "github")
	task := "Check Sentry for the most critical unresolved error. The buggy code is in response/storage.go — WritePair does not check disk space before writing. Fix it by adding a budget check before writing."

	r := runTriple(t, evalParams{servers: servers, allowedTools: "Read,Edit,Write", workSrcDir: repoDir()}, task)
	logTriple(t, "Fix exception from Sentry (Sentry + GitHub + edit)", r)

	if r.Raw.Text == "" {
		t.Fatal("expected non-empty response")
	}

	verifyStorageFix(t, "raw", r.Raw.WorkDir)
	verifyStorageFix(t, "json", r.JSON.WorkDir)
	verifyStorageFix(t, "lines", r.Lines.WorkDir)
}

func verifyStorageFix(t *testing.T, mode, workDir string) {
	t.Helper()
	if workDir == "" {
		return
	}
	content, err := os.ReadFile(filepath.Join(workDir, "response", "storage.go"))
	if err != nil {
		t.Errorf("[%s] could not read storage.go: %v", mode, err)
		return
	}
	hasCheck := bytes.Contains(content, []byte("budget")) ||
		bytes.Contains(content, []byte("avail")) ||
		bytes.Contains(content, []byte("quota")) ||
		bytes.Contains(content, []byte("Stats"))
	if !hasCheck {
		t.Errorf("[%s] storage.go does not appear to include a disk space check", mode)
	}
}
