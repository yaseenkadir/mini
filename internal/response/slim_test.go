package response_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/minimcp/minimcp/internal/response"
)

// --- Slimify shape detection ---

func TestSlimifyBareArray(t *testing.T) {
	input := []any{
		map[string]any{"name": "main", "protected": true, "sha": "abc123"},
		map[string]any{"name": "dev", "protected": false, "sha": "def456"},
	}
	s := response.Slimify(input)
	meta := mustMeta(t, s)

	if meta["shape"] != "array" {
		t.Errorf("shape = %v, want array", meta["shape"])
	}
	if meta["count"].(int) != 2 {
		t.Errorf("count = %v, want 2", meta["count"])
	}
	items := s["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items len = %d, want 2", len(items))
	}
	// sha is noise (40-hex or field named sha) — should be dropped
	item := items[0].(map[string]any)
	if _, ok := item["sha"]; ok {
		t.Error("sha should be stripped as noise")
	}
	if item["name"] != "main" {
		t.Errorf("name = %v, want main", item["name"])
	}
	// protected:true should be kept; protected:false dropped
	if _, ok := item["protected"]; !ok {
		t.Error("protected:true should be kept")
	}
}

func TestSlimifyDropsFalseAndZero(t *testing.T) {
	input := []any{
		map[string]any{"number": float64(1), "draft": false, "merged": false, "comments": float64(0), "title": "fix bug"},
		map[string]any{"number": float64(2), "draft": true, "merged": false, "comments": float64(3), "title": "add feature"},
	}
	s := response.Slimify(input)
	items := s["items"].([]any)

	item0 := items[0].(map[string]any)
	if _, ok := item0["draft"]; ok {
		t.Error("draft:false should be dropped")
	}
	if _, ok := item0["merged"]; ok {
		t.Error("merged:false should be dropped")
	}
	if _, ok := item0["comments"]; ok {
		t.Error("comments:0 should be dropped")
	}

	item1 := items[1].(map[string]any)
	if _, ok := item1["draft"]; !ok {
		t.Error("draft:true should be kept")
	}
	if item1["comments"] != float64(3) {
		t.Errorf("comments = %v, want 3", item1["comments"])
	}
}

func TestSlimifyWrappedArrayWithPagination(t *testing.T) {
	// Mirrors list_issues GraphQL response shape
	input := map[string]any{
		"issues": []any{
			map[string]any{"number": float64(78158), "title": "gopls issue", "state": "OPEN", "user": map[string]any{"login": "ericchiang"}},
			map[string]any{"number": float64(78156), "title": "sync issue", "state": "OPEN", "user": map[string]any{"login": "MarcoPolo"}},
		},
		"pageInfo": map[string]any{
			"endCursor":       "Y3Vyc29yOnYy==",
			"hasNextPage":     true,
			"hasPreviousPage": false,
		},
		"totalCount": float64(9469),
	}
	s := response.Slimify(input)
	meta := mustMeta(t, s)

	if meta["shape"] != "array" {
		t.Errorf("shape = %v, want array", meta["shape"])
	}
	if meta["total"] != float64(9469) {
		t.Errorf("total = %v, want 9469", meta["total"])
	}
	if meta["next_cursor"] != "Y3Vyc29yOnYy==" {
		t.Errorf("next_cursor = %v, want Y3Vyc29yOnYy==", meta["next_cursor"])
	}
	if meta["has_more"] != true {
		t.Errorf("has_more = %v, want true", meta["has_more"])
	}
	items := s["items"].([]any)
	item := items[0].(map[string]any)
	// user.login should be flattened to user_login
	if item["user_login"] != "ericchiang" {
		t.Errorf("user_login = %v, want ericchiang", item["user_login"])
	}
	if _, ok := item["user"]; ok {
		t.Error("user object should be flattened, not kept as nested")
	}
}

func TestSlimifyNestedObjectFlattening(t *testing.T) {
	// Mirrors list_pull_requests item shape
	input := []any{
		map[string]any{
			"number": float64(78151),
			"title":  "fix bug",
			"state":  "open",
			"draft":  false,
			"merged": false,
			"base":   map[string]any{"ref": "master", "sha": "abc123abc123abc123abc123abc123abc123abc1", "repo": map[string]any{"full_name": "golang/go", "description": "Go"}},
			"head":   map[string]any{"ref": "fix/debug-macho", "sha": "def456def456def456def456def456def456def4"},
			"user":   map[string]any{"login": "zheliu2", "avatar_url": "https://avatars.githubusercontent.com/u/1?v=4", "id": float64(15888718)},
		},
	}
	s := response.Slimify(input)
	items := s["items"].([]any)
	item := items[0].(map[string]any)

	// Nested fields flattened
	if item["base_ref"] != "master" {
		t.Errorf("base_ref = %v, want master", item["base_ref"])
	}
	if item["head_ref"] != "fix/debug-macho" {
		t.Errorf("head_ref = %v, want fix/debug-macho", item["head_ref"])
	}
	if item["user_login"] != "zheliu2" {
		t.Errorf("user_login = %v, want zheliu2", item["user_login"])
	}
	// Noise fields dropped
	if _, ok := item["user_avatar_url"]; ok {
		t.Error("user_avatar_url should be dropped (_url noise)")
	}
	if _, ok := item["base_sha"]; ok {
		t.Error("base_sha should be dropped (sha noise)")
	}
	// 2nd-level nesting (base.repo) skipped
	if _, ok := item["base_repo"]; ok {
		t.Error("base_repo should be skipped (2nd level nesting)")
	}
}

func TestSlimifyURLNoise(t *testing.T) {
	// All the REST API URL template fields that plague search results
	input := []any{
		map[string]any{
			"number":         float64(1),
			"title":          "issue",
			"html_url":       "https://github.com/golang/go/issues/1", // keep
			"comments_url":   "https://api.github.com/repos/golang/go/issues/1/comments", // drop
			"events_url":     "https://api.github.com/repos/golang/go/issues/1/events", // drop
			"labels_url":     "https://api.github.com/repos/golang/go/issues/1/labels{/name}", // drop (template)
			"repository_url": "https://api.github.com/repos/golang/go", // drop
			"url":            "https://api.github.com/repos/golang/go/issues/1", // drop (not html_url)
			"node_id":        "MDU6SXNzdWU0MDcx", // drop
		},
	}
	s := response.Slimify(input)
	items := s["items"].([]any)
	item := items[0].(map[string]any)

	if _, ok := item["html_url"]; !ok {
		t.Error("html_url should be kept")
	}
	for _, noisy := range []string{"comments_url", "events_url", "labels_url", "repository_url", "url", "node_id"} {
		if _, ok := item[noisy]; ok {
			t.Errorf("%s should be dropped as noise", noisy)
		}
	}
}

func TestSlimifyLabelsAsStringArray(t *testing.T) {
	// list_issues already projects labels to []string
	input := []any{
		map[string]any{
			"number": float64(78158),
			"labels": []any{"FeatureRequest", "gopls", "Tools"},
		},
	}
	s := response.Slimify(input)
	items := s["items"].([]any)
	item := items[0].(map[string]any)
	labels, ok := item["labels"].([]any)
	if !ok || len(labels) != 3 {
		t.Errorf("labels = %v, want 3-element string slice", item["labels"])
	}
}

func TestSlimifyLabelObjectsDropped(t *testing.T) {
	// search_issues returns full label objects — nested arrays of maps should be dropped
	input := []any{
		map[string]any{
			"number": float64(1),
			"labels": []any{
				map[string]any{"name": "bug", "color": "d73a4a", "id": float64(1)},
			},
		},
	}
	s := response.Slimify(input)
	items := s["items"].([]any)
	item := items[0].(map[string]any)
	// Array of non-strings should be dropped (only string arrays kept)
	if _, ok := item["labels"]; ok {
		t.Error("labels (array of objects) should be dropped")
	}
}

func TestSlimifySingleObject(t *testing.T) {
	// Mirrors pull_request_read shape
	input := map[string]any{
		"number":          float64(78151),
		"title":           "fix bug",
		"state":           "open",
		"additions":       float64(47),
		"deletions":       float64(2),
		"changed_files":   float64(2),
		"draft":           false,
		"merged":          false,
		"html_url":        "https://github.com/golang/go/pull/78151",
		"body":            "When macho.NewFile encounters io.EOF...",
		"user":            map[string]any{"login": "zheliu2", "id": float64(15888718), "avatar_url": "https://..."},
		"mergeable_state": "blocked",
	}
	s := response.Slimify(input)
	meta := mustMeta(t, s)

	if meta["shape"] != "object" {
		t.Errorf("shape = %v, want object", meta["shape"])
	}
	fields := meta["fields"].([]string)
	if len(fields) == 0 {
		t.Error("fields should not be empty")
	}
	if s["number"] != float64(78151) {
		t.Errorf("number = %v, want 78151", s["number"])
	}
	if _, ok := s["draft"]; ok {
		t.Error("draft:false should be dropped")
	}
	if s["user_login"] != "zheliu2" {
		t.Errorf("user_login = %v, want zheliu2", s["user_login"])
	}
	if _, ok := s["user_avatar_url"]; ok {
		t.Error("user_avatar_url should be dropped")
	}
}

func TestSlimifyDocument(t *testing.T) {
	input := "This is the file content.\nLine two.\nLine three."
	s := response.Slimify(input)
	meta := mustMeta(t, s)

	if meta["shape"] != "document" {
		t.Errorf("shape = %v, want document", meta["shape"])
	}
	if meta["chars"].(int) == 0 {
		t.Error("chars should be non-zero")
	}
	if _, ok := s["preview"]; !ok {
		t.Error("preview should be present")
	}
}

func TestSlimifyDocumentTruncatesAt500(t *testing.T) {
	input := strings.Repeat("x", 1000)
	s := response.Slimify(input)
	preview, _ := s["preview"].(string)
	// preview is JSON-encoded string, so will have quotes
	if len(preview) > 510 {
		t.Errorf("preview length %d should be ~500", len(preview))
	}
}

func TestSlimifyBuildsCategoricalIndex(t *testing.T) {
	input := []any{
		map[string]any{"number": float64(1), "state": "open", "base_ref": "master"},
		map[string]any{"number": float64(2), "state": "open", "base_ref": "dev"},
		map[string]any{"number": float64(3), "state": "closed", "base_ref": "master"},
	}
	s := response.Slimify(input)
	meta := mustMeta(t, s)
	idx, ok := meta["index"].(map[string]any)
	if !ok {
		t.Fatal("index missing")
	}
	stateCounts, ok := idx["state"].(map[string]int)
	if !ok {
		t.Fatalf("state index = %T, want map[string]int", idx["state"])
	}
	if stateCounts["open"] != 2 {
		t.Errorf("open count = %d, want 2", stateCounts["open"])
	}
	if stateCounts["closed"] != 1 {
		t.Errorf("closed count = %d, want 1", stateCounts["closed"])
	}
}

func TestSlimifyNoIndexForHighCardinality(t *testing.T) {
	// 25 distinct string values — should not be indexed (>20 limit)
	items := make([]any, 25)
	for i := range items {
		items[i] = map[string]any{"id": float64(i), "title": strings.Repeat("x", i+1)}
	}
	s := response.Slimify(items)
	meta := mustMeta(t, s)
	idx, _ := meta["index"].(map[string]any)
	if _, ok := idx["title"]; ok {
		t.Error("high-cardinality field should not be indexed")
	}
}

func TestSlimifySearchRepositories(t *testing.T) {
	// Mirrors search_repositories response
	input := map[string]any{
		"incomplete_results": false,
		"total_count":        float64(417),
		"items": []any{
			map[string]any{
				"full_name":          "metoro-io/mcp-golang",
				"name":               "mcp-golang",
				"language":           "Go",
				"stargazers_count":   float64(1206),
				"forks_count":        float64(119),
				"open_issues_count":  float64(44),
				"description":        "Write MCP servers in Go",
				"html_url":           "https://github.com/metoro-io/mcp-golang",
				"topics":             []any{"ai", "golang", "mcp"},
				"archived":           false,
				"fork":               false,
				"private":            false,
			},
		},
	}
	s := response.Slimify(input)
	meta := mustMeta(t, s)

	if meta["total"] != float64(417) {
		t.Errorf("total = %v, want 417", meta["total"])
	}
	items := s["items"].([]any)
	item := items[0].(map[string]any)
	if item["stargazers_count"] != float64(1206) {
		t.Errorf("stargazers_count = %v, want 1206", item["stargazers_count"])
	}
	// topics is a string slice — should be kept
	if _, ok := item["topics"]; !ok {
		t.Error("topics (string array) should be kept")
	}
	// archived/fork/private are false — should be dropped
	for _, f := range []string{"archived", "fork", "private"} {
		if _, ok := item[f]; ok {
			t.Errorf("%s:false should be dropped", f)
		}
	}
}

func TestSlimifyGetCommit(t *testing.T) {
	// Mirrors get_commit response: single object with files array
	input := map[string]any{
		"sha":      "1f9de17ca8ed2612a682bf2731b7c6b2e80fb96a",
		"html_url": "https://github.com/golang/go/commit/1f9de17",
		"author":   map[string]any{"login": "matloob", "id": float64(16470053), "avatar_url": "https://..."},
		"commit": map[string]any{
			"message": "cmd/go: split mod_get_pseudo_hg test",
			"author":  map[string]any{"name": "matloob", "email": "matloob@golang.org", "date": "2026-03-11T16:38:32Z"},
		},
		"stats": map[string]any{"additions": float64(249), "deletions": float64(81), "total": float64(330)},
		"files": []any{
			map[string]any{"filename": "src/cmd/go/testdata/script/mod_get_pseudo_hg.txt", "status": "removed", "changes": float64(81)},
		},
	}
	s := response.Slimify(input)
	meta := mustMeta(t, s)
	if meta["shape"] != "object" {
		t.Errorf("shape = %v, want object", meta["shape"])
	}
	// sha at top level is noise
	if _, ok := s["sha"]; ok {
		t.Error("sha should be dropped as noise")
	}
	// Nested commit.message flattened
	if s["commit_message"] == nil {
		t.Error("commit_message should be present after flattening")
	}
	// stats flattened
	if s["stats_additions"] != float64(249) {
		t.Errorf("stats_additions = %v, want 249", s["stats_additions"])
	}
	// author_login flattened, avatar_url dropped
	if s["author_login"] != "matloob" {
		t.Errorf("author_login = %v, want matloob", s["author_login"])
	}
}

// --- WritePair storage tests ---

func TestWritePairCreatesSlimAndRawFiles(t *testing.T) {
	store := newTestStore(t)

	data := map[string]any{
		"items": []any{
			map[string]any{"number": float64(1), "title": "fix bug", "state": "open"},
		},
		"totalCount": float64(100),
	}
	slim := response.Slimify(data)
	rawJSON := []byte(`[{"number":1,"title":"fix bug","state":"open"}]`)

	slimPath, err := store.WritePair(slim, rawJSON)
	if err != nil {
		t.Fatal(err)
	}

	// Slim file exists and is valid JSON
	slimBytes, err := os.ReadFile(slimPath)
	if err != nil {
		t.Fatal(err)
	}
	var slimDoc map[string]any
	if err := json.Unmarshal(slimBytes, &slimDoc); err != nil {
		t.Fatalf("slim file is not valid JSON: %v", err)
	}

	// Slim has _meta with raw pointer
	meta, ok := slimDoc["_meta"].(map[string]any)
	if !ok {
		t.Fatal("slim missing _meta")
	}
	rawPath, _ := meta["raw"].(string)
	if rawPath == "" {
		t.Fatal("_meta.raw should be set")
	}

	// Raw file exists alongside slim, named .raw.json
	if _, err := os.Stat(rawPath); err != nil {
		t.Fatalf("raw file missing at %s: %v", rawPath, err)
	}
	if !strings.HasSuffix(rawPath, ".raw.json") {
		t.Errorf("raw path should end in .raw.json, got %s", rawPath)
	}

	// Both share the same base name
	slimBase := strings.TrimSuffix(filepath.Base(slimPath), ".json")
	rawBase := strings.TrimSuffix(filepath.Base(rawPath), ".raw.json")
	if slimBase != rawBase {
		t.Errorf("base mismatch: slim=%s raw=%s", slimBase, rawBase)
	}

	// Raw file contains the pretty-printed upstream JSON
	rawBytes, _ := os.ReadFile(rawPath)
	var rawDoc any
	if err := json.Unmarshal(rawBytes, &rawDoc); err != nil {
		t.Fatalf("raw file is not valid JSON: %v", err)
	}
}

func TestWritePairSlimFileIsTimestampNamed(t *testing.T) {
	store := newTestStore(t)
	slim := response.Slimify(map[string]any{"x": "y"})
	path, err := store.WritePair(slim, []byte(`{"x":"y"}`))
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(path)
	if len(name) != 17+len(".json") {
		t.Errorf("slim filename should be 17+5 chars, got %q", name)
	}
}

func TestWritePairEvictsBothFiles(t *testing.T) {
	dir := t.TempDir()
	store, _ := response.NewStore(dir, time.Hour, 0, time.Hour) // 0MB budget = evict immediately
	defer store.Close()

	slim := response.Slimify(map[string]any{"items": []any{map[string]any{"x": strings.Repeat("a", 500)}}})
	rawJSON := []byte(`{"raw":"` + strings.Repeat("b", 500) + `"}`)

	path1, _ := store.WritePair(slim, rawJSON)
	rawPath1 := strings.TrimSuffix(path1, ".json") + ".raw.json"

	time.Sleep(2 * time.Millisecond) // ensure different timestamp so path2 != path1

	// Write a second pair — should evict first
	store.WritePair(slim, rawJSON)

	// Both files of the first pair should be gone
	if _, err := os.Stat(path1); !os.IsNotExist(err) {
		t.Error("evicted slim file should be deleted")
	}
	if _, err := os.Stat(rawPath1); !os.IsNotExist(err) {
		t.Error("evicted raw file should be deleted")
	}
}

func TestLoadExistingLoadsSlimAndAccountsForRaw(t *testing.T) {
	dir := t.TempDir()
	store, _ := response.NewStore(dir, time.Hour, 200, time.Hour)

	// Write a pair
	slim := response.Slimify(map[string]any{"x": "y"})
	slimPath, err := store.WritePair(slim, []byte(`{"raw":"data"}`))
	if err != nil {
		t.Fatal(err)
	}
	store.Close()

	// Reopen store — should reload the pair
	store2, _ := response.NewStore(dir, time.Hour, 200, time.Hour)
	defer store2.Close()

	count, used := store2.Stats()
	if count != 1 {
		t.Errorf("expected 1 entry after reload, got %d", count)
	}
	// Used bytes should include both slim and raw
	rawPath := strings.TrimSuffix(slimPath, ".json") + ".raw.json"
	slimSize := fileSize(t, slimPath)
	rawSize := fileSize(t, rawPath)
	if used < slimSize+rawSize {
		t.Errorf("used bytes %d should include both slim (%d) and raw (%d)", used, slimSize, rawSize)
	}
}

// --- helpers ---

func mustMeta(t *testing.T, s map[string]any) map[string]any {
	t.Helper()
	meta, ok := s["_meta"].(map[string]any)
	if !ok {
		t.Fatalf("_meta missing or wrong type, got %T", s["_meta"])
	}
	return meta
}

func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return info.Size()
}
