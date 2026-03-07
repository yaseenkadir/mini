package projection_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/projection"
)

var defaultLimits = &projection.Defaults{
	StringLimit:        1000,
	ArrayLimit:         3,
	DepthLimit:         3,
	ContentFields:      []string{"body", "description", "text", "readme", "content", "message", "summary", "patch"},
	AutoStripThreshold: 500,
}

func TestPassthroughOnNoConfig(t *testing.T) {
	value := map[string]any{"status": "ok", "id": "abc"}
	result := projection.Apply(value, nil, defaultLimits)

	if result.Summary == nil {
		t.Fatal("expected non-nil summary")
	}
	m := result.Summary.(map[string]any)
	if m["status"] != "ok" {
		t.Errorf("expected status=ok, got %v", m["status"])
	}
}

func TestIncludeFilter(t *testing.T) {
	cfg := &config.ProjectionConfig{Include: []string{"status", "branch"}}
	value := map[string]any{
		"status": "failed",
		"branch": "main",
		"env":    map[string]any{"SECRET": "password"},
	}

	result := projection.Apply(value, cfg, defaultLimits)
	m := result.Summary.(map[string]any)

	if _, ok := m["env"]; ok {
		t.Error("env should be excluded by include filter")
	}
	if m["status"] != "failed" {
		t.Errorf("expected status=failed, got %v", m["status"])
	}
}

func TestExcludeAlways(t *testing.T) {
	cfg := &config.ProjectionConfig{ExcludeAlways: []string{"env", "pipeline.configuration"}}
	value := map[string]any{
		"status": "ok",
		"env":    map[string]any{"SECRET": "123"},
	}

	result := projection.Apply(value, cfg, defaultLimits)
	m := result.Summary.(map[string]any)

	if _, ok := m["env"]; ok {
		t.Error("env should be excluded")
	}
}

func TestArrayLimit(t *testing.T) {
	value := map[string]any{
		"steps": []any{"a", "b", "c", "d", "e"},
	}
	result := projection.Apply(value, nil, &projection.Defaults{ArrayLimit: 2, StringLimit: 1000, DepthLimit: 5})
	m := result.Summary.(map[string]any)
	steps := m["steps"].([]any)
	if len(steps) != 3 { // 2 items + sentinel
		t.Errorf("expected 2 items + sentinel = 3, got %d", len(steps))
	}
	if steps[2] != "...+3 more" {
		t.Errorf("expected sentinel, got %v", steps[2])
	}
}

func TestStringTruncation(t *testing.T) {
	long := make([]byte, 2000)
	for i := range long {
		long[i] = 'x'
	}
	value := map[string]any{"body": string(long)}

	result := projection.Apply(value, nil, &projection.Defaults{StringLimit: 100, ArrayLimit: 10, DepthLimit: 5})
	m := result.Summary.(map[string]any)

	body := m["body"].(string)
	if !strings.HasSuffix(body, "<trnc") {
		t.Error("expected truncation marker <trnc")
	}
	if len(strings.TrimSuffix(body, "<trnc")) > 100 {
		t.Errorf("expected body content truncated to ≤100 chars, got %d", len(body))
	}
}

// TestDepthLimit verifies that depth is counted from 0 (top-level = depth 0).
// With depthLimit=2: depth 0 (top-level) and depth 1 (a) are projected,
// but depth 2 (a.b) returns "[depth limit reached]".
func TestDepthLimit(t *testing.T) {
	value := map[string]any{
		"a": map[string]any{
			"b": map[string]any{
				"c": map[string]any{
					"deep": "value",
				},
			},
		},
	}

	result := projection.Apply(value, nil, &projection.Defaults{DepthLimit: 2, StringLimit: 1000, ArrayLimit: 10})
	m := result.Summary.(map[string]any)
	a := m["a"].(map[string]any)

	if a["b"] != "[depth limit reached]" {
		t.Errorf("expected a.b=[depth limit reached] at depth 2, got %v", a["b"])
	}
}

func TestElidedKeys(t *testing.T) {
	cfg := &config.ProjectionConfig{Include: []string{"status"}}
	value := map[string]any{
		"status": "ok",
		"env":    "secret",
		"body":   "long text",
	}

	result := projection.Apply(value, cfg, defaultLimits)
	if len(result.ElidedKeys) < 2 {
		t.Errorf("expected at least 2 elided keys, got %v", result.ElidedKeys)
	}
}

func TestPassthroughFields(t *testing.T) {
	cfg := &config.ProjectionConfig{
		Include:     []string{"status"},
		Passthrough: []string{"cursor", "next_page"},
	}
	value := map[string]any{
		"status":    "ok",
		"env":       "secret",
		"cursor":    "page2-token",
		"next_page": "https://example.com/next",
	}

	result := projection.Apply(value, cfg, defaultLimits)
	if result.Passthrough["cursor"] != "page2-token" {
		t.Errorf("cursor should be in passthrough: %v", result.Passthrough)
	}
}

// TestIncludeFilterOnlyTopLevel verifies that the include list filters top-level
// keys only — nested fields inside an included object must not be stripped.
func TestIncludeFilterOnlyTopLevel(t *testing.T) {
	cfg := &config.ProjectionConfig{Include: []string{"issues", "totalCount"}}
	value := map[string]any{
		"issues": []any{
			map[string]any{
				"number": 1,
				"title":  "Bug report",
				"state":  "open",
				"labels": []any{"bug"},
			},
		},
		"totalCount": 42,
		"pageInfo":   map[string]any{"hasNextPage": true},
	}

	result := projection.Apply(value, cfg, defaultLimits)
	m := result.Summary.(map[string]any)

	// pageInfo should be excluded (not in include list)
	if _, ok := m["pageInfo"]; ok {
		t.Error("pageInfo should be excluded by include filter")
	}

	// issues array must be present
	issues, ok := m["issues"].([]any)
	if !ok || len(issues) == 0 {
		t.Fatal("issues array should be present and non-empty")
	}

	// fields inside each issue must NOT be stripped by the include filter
	issue := issues[0].(map[string]any)
	if issue["number"] == nil {
		t.Error("number inside issue should not be stripped by include filter")
	}
	if issue["title"] == nil {
		t.Error("title inside issue should not be stripped by include filter")
	}
	if issue["state"] == nil {
		t.Error("state inside issue should not be stripped by include filter")
	}
}

func TestNamedArrayLimit(t *testing.T) {
	cfg := &config.ProjectionConfig{
		ArrayLimits: map[string]int{"issues": 5},
	}
	value := map[string]any{
		"issues":     []any{1, 2, 3, 4, 5, 6, 7},
		"other_list": []any{"a", "b", "c", "d", "e"},
	}
	// Use global default of 2 so named limit (5) is clearly different
	limits := &projection.Defaults{StringLimit: 1000, ArrayLimit: 2, DepthLimit: 5,
		ContentFields: []string{}, AutoStripThreshold: 0}

	result := projection.Apply(value, cfg, limits)
	m := result.Summary.(map[string]any)

	issues := m["issues"].([]any)
	// named limit 5: first 5 items + "...+2 more" sentinel
	if len(issues) != 6 {
		t.Errorf("expected 5 items + sentinel = 6, got %d", len(issues))
	}
	if issues[5] != "...+2 more" {
		t.Errorf("expected sentinel ...+2 more, got %v", issues[5])
	}

	// other_list capped at global default 2: 2 items + "...+3 more" sentinel
	other := m["other_list"].([]any)
	if len(other) != 3 {
		t.Errorf("expected 2 items + sentinel = 3, got %d", len(other))
	}
	if other[2] != "...+3 more" {
		t.Errorf("expected sentinel ...+3 more, got %v", other[2])
	}
}

func TestNamedStringLimit(t *testing.T) {
	cfg := &config.ProjectionConfig{
		StringLimits: map[string]int{"body": 50},
	}
	long := "word word word word word word word word word word word word word word"
	value := map[string]any{
		"body":  long,
		"title": long,
	}

	result := projection.Apply(value, cfg, &projection.Defaults{StringLimit: 1000, ArrayLimit: 10, DepthLimit: 5})
	m := result.Summary.(map[string]any)

	body := m["body"].(string)
	content := strings.TrimSuffix(body, "<trnc")
	if len(content) > 50 {
		t.Errorf("body should be capped at 50 chars content, got %d", len(content))
	}
	// title has no named limit — should pass through untruncated
	title := m["title"].(string)
	if title != long {
		t.Errorf("title should not be truncated, got len=%d", len(title))
	}
}

func TestSlimMode(t *testing.T) {
	cfg := &config.ProjectionConfig{Mode: "slim"}
	long := make([]byte, 500)
	for i := range long {
		long[i] = 'x'
	}
	value := map[string]any{
		"body":  string(long),
		"items": []any{1, 2, 3, 4, 5, 6, 7},
		"nested": map[string]any{
			"a": map[string]any{
				"b": map[string]any{
					"c": "deep",
				},
			},
		},
	}

	result := projection.Apply(value, cfg, defaultLimits)
	m := result.Summary.(map[string]any)

	// string limit 200 (plus up to 5 for <trnc suffix)
	if len(m["body"].(string)) > 205 {
		t.Errorf("slim mode: body should be ≤200 chars content, got %d", len(m["body"].(string)))
	}
	// array limit 3: 3 items + sentinel = 4
	if len(m["items"].([]any)) > 4 {
		t.Errorf("slim mode: items should be capped at 3 + sentinel, got %d", len(m["items"].([]any)))
	}
	// depth limit 2: nested.a is at depth 2, so it should be cut
	nested := m["nested"].(map[string]any)
	if nested["a"] != "[depth limit reached]" {
		t.Errorf("slim mode: depth 2 should cut nested.a, got %v", nested["a"])
	}
}

func TestStripContent(t *testing.T) {
	cfg := &config.ProjectionConfig{StripContent: true}
	value := map[string]any{
		"body": "<p>Hello <strong>world</strong></p>",
	}

	result := projection.Apply(value, cfg, defaultLimits)
	m := result.Summary.(map[string]any)

	body := m["body"].(string)
	if body == "<p>Hello <strong>world</strong></p>" {
		t.Error("strip_content should remove HTML tags")
	}
	if body != "Hello world" {
		t.Errorf("unexpected stripped body: %q", body)
	}
}

func TestAutoStripContentFields(t *testing.T) {
	// Build a string >= 500 chars that is clearly HTML
	longHTML := "<p>" + strings.Repeat("word ", 120) + "</p>"
	shortHTML := "<p>Hello <strong>world</strong></p>" // < 500 chars

	value := map[string]any{
		"body":        longHTML,
		"description": longHTML,
		"other":       longHTML, // not a content field — should not be stripped
		"body_short":  shortHTML, // content field but < threshold — should not be stripped
	}

	result := projection.Apply(value, nil, defaultLimits)
	m := result.Summary.(map[string]any)

	// long content fields should be stripped
	if m["body"] == longHTML {
		t.Error("body (long HTML) should be auto-stripped")
	}
	if m["description"] == longHTML {
		t.Error("description (long HTML) should be auto-stripped")
	}
	// non-content field should not be stripped regardless of length
	if m["other"] != longHTML {
		t.Errorf("other should not be auto-stripped, got %q", m["other"])
	}
	// content field below threshold should not be stripped
	if m["body_short"] != shortHTML {
		t.Errorf("body_short (< threshold) should not be stripped, got %q", m["body_short"])
	}
}

func TestTruncateAtBoundary_utf8Safe(t *testing.T) {
	// "日本語" is 3 three-byte UTF-8 runes = 9 bytes.
	// With a byte limit that falls mid-rune, the result must be valid UTF-8.
	s := strings.Repeat("日本語", 200) // 600 runes, 1800 bytes
	cfg := &config.ProjectionConfig{StringLimits: map[string]int{"body": 100}}
	value := map[string]any{"body": s}
	result := projection.Apply(value, cfg, defaultLimits)
	m := result.Summary.(map[string]any)
	truncated := m["body"].(string)
	if !utf8.ValidString(truncated) {
		t.Errorf("truncated string is not valid UTF-8: %q", truncated[:min(20, len(truncated))])
	}
}

func TestSlimKeepsFalseAndZeroValues(t *testing.T) {
	cfg := &config.ProjectionConfig{}
	value := map[string]any{
		"merged":   false,
		"draft":    false,
		"comments": float64(0),
		"stars":    float64(0),
		"title":    "fix issue",
	}
	result := projection.Apply(value, cfg, defaultLimits)
	m := result.Summary.(map[string]any)
	for _, key := range []string{"merged", "draft", "comments", "stars"} {
		if _, ok := m[key]; !ok {
			t.Errorf("key %q should be present in projected output, not dropped", key)
		}
	}
}
