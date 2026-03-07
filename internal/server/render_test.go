package server

import (
	"strings"
	"testing"

	"github.com/minimcp/minimcp/internal/response"
)

func TestSanitizeLine_passthrough(t *testing.T) {
	if got := sanitizeLine("hello"); got != "hello" {
		t.Errorf("expected hello, got %q", got)
	}
}

func TestSanitizeLine_newlineReplaced(t *testing.T) {
	got := sanitizeLine("line1\nline2")
	if strings.Contains(got, "\n") {
		t.Errorf("newline not replaced: %q", got)
	}
	if !strings.Contains(got, " ") {
		t.Errorf("expected space replacement: %q", got)
	}
}

func TestSanitizeLine_carriageReturnStripped(t *testing.T) {
	got := sanitizeLine("hello\r\nworld")
	if strings.Contains(got, "\r") {
		t.Errorf("carriage return not stripped: %q", got)
	}
}

func TestSanitizeLine_truncatedAt80(t *testing.T) {
	long := strings.Repeat("a", 100)
	got := sanitizeLine(long)
	if len(got) > 80 {
		t.Errorf("expected max 80 chars, got %d", len(got))
	}
	if !strings.HasSuffix(got, "...") {
		t.Errorf("expected ... suffix for truncated string, got %q", got)
	}
}

func TestSanitizeLine_exactly80_notTruncated(t *testing.T) {
	s := strings.Repeat("b", 80)
	got := sanitizeLine(s)
	if got != s {
		t.Errorf("80-char string should not be truncated")
	}
}

func TestFormatScalar_nil(t *testing.T) {
	if got := formatScalar(nil); got != "-" {
		t.Errorf("expected -, got %q", got)
	}
}

func TestFormatScalar_boolTrue(t *testing.T) {
	if got := formatScalar(true); got != "true" {
		t.Errorf("expected true, got %q", got)
	}
}

func TestFormatScalar_boolFalse(t *testing.T) {
	if got := formatScalar(false); got != "-" {
		t.Errorf("expected -, got %q", got)
	}
}

func TestFormatScalar_float64Zero(t *testing.T) {
	if got := formatScalar(float64(0)); got != "-" {
		t.Errorf("expected -, got %q", got)
	}
}

func TestFormatScalar_float64Nonzero(t *testing.T) {
	if got := formatScalar(float64(42)); got != "42" {
		t.Errorf("expected 42, got %q", got)
	}
}

func TestFormatScalar_int(t *testing.T) {
	if got := formatScalar(7); got != "7" {
		t.Errorf("expected 7, got %q", got)
	}
}

func TestFormatScalar_intZero(t *testing.T) {
	if got := formatScalar(0); got != "-" {
		t.Errorf("expected -, got %q", got)
	}
}

func TestFormatScalar_stringEmpty(t *testing.T) {
	if got := formatScalar(""); got != "-" {
		t.Errorf("expected -, got %q", got)
	}
}

func TestFormatScalar_stringNewlineReplaced(t *testing.T) {
	got := formatScalar("foo\nbar")
	if strings.Contains(got, "\n") {
		t.Errorf("newline not replaced in scalar: %q", got)
	}
}

func TestFormatScalar_stringTruncated(t *testing.T) {
	long := strings.Repeat("x", 100)
	got := formatScalar(long)
	if len(got) > 80 {
		t.Errorf("scalar string not truncated at 80: len=%d", len(got))
	}
	if !strings.HasSuffix(got, "...") {
		t.Errorf("expected ... suffix")
	}
}

func TestFormatScalar_objectFallsBackToJSON(t *testing.T) {
	got := formatScalar(map[string]any{"k": "v"})
	if !strings.HasPrefix(got, "{") {
		t.Errorf("expected JSON for object, got %q", got)
	}
}

func TestUniformKeys_emptySlice(t *testing.T) {
	if uniformKeys(nil) != nil {
		t.Error("expected nil for empty slice")
	}
}

func TestUniformKeys_singleItem(t *testing.T) {
	items := []any{map[string]any{"a": 1}}
	if uniformKeys(items) != nil {
		t.Error("expected nil for single-item slice (not worth a header)")
	}
}

func TestUniformKeys_uniformTwoItems(t *testing.T) {
	items := []any{
		map[string]any{"a": 1, "b": 2},
		map[string]any{"a": 3, "b": 4},
	}
	keys := uniformKeys(items)
	if keys == nil {
		t.Fatal("expected keys for uniform items")
	}
	if len(keys) != 2 {
		t.Errorf("expected 2 keys, got %v", keys)
	}
}

func TestUniformKeys_nonUniformDifferentKeys(t *testing.T) {
	items := []any{
		map[string]any{"a": 1},
		map[string]any{"b": 2},
	}
	if uniformKeys(items) != nil {
		t.Error("expected nil for items with different keys")
	}
}

func TestUniformKeys_nonUniformDifferentCount(t *testing.T) {
	items := []any{
		map[string]any{"a": 1, "b": 2},
		map[string]any{"a": 3},
	}
	if uniformKeys(items) != nil {
		t.Error("expected nil when key counts differ")
	}
}

func TestUniformKeys_firstItemNotMap(t *testing.T) {
	items := []any{"string", map[string]any{"a": 1}}
	if uniformKeys(items) != nil {
		t.Error("expected nil when first item is not a map")
	}
}

func TestUniformKeys_laterItemNotMap(t *testing.T) {
	items := []any{map[string]any{"a": 1}, "string"}
	if uniformKeys(items) != nil {
		t.Error("expected nil when later item is not a map")
	}
}

func TestUniformKeys_sorted(t *testing.T) {
	items := []any{
		map[string]any{"z": 1, "a": 2, "m": 3},
		map[string]any{"z": 4, "a": 5, "m": 6},
	}
	keys := uniformKeys(items)
	if keys == nil {
		t.Fatal("expected keys")
	}
	if keys[0] != "a" || keys[1] != "m" || keys[2] != "z" {
		t.Errorf("expected sorted keys [a m z], got %v", keys)
	}
}

func TestRenderItemLine_floatZeroSkipped(t *testing.T) {
	got := renderItemLine(map[string]any{"score": float64(0)})
	if strings.Contains(got, "score") {
		t.Errorf("zero float should be skipped, got %q", got)
	}
}

func TestRenderItemLine_floatNonzero(t *testing.T) {
	got := renderItemLine(map[string]any{"score": float64(9.5)})
	if !strings.Contains(got, "score:9.5") {
		t.Errorf("expected score:9.5, got %q", got)
	}
}

func TestRenderItemLine_boolFalseSkipped(t *testing.T) {
	got := renderItemLine(map[string]any{"active": false})
	if strings.Contains(got, "active") {
		t.Errorf("false bool should be skipped, got %q", got)
	}
}

func TestRenderItemLine_boolTrueFlag(t *testing.T) {
	got := renderItemLine(map[string]any{"active": true})
	if !strings.Contains(got, "+active") {
		t.Errorf("expected +active flag, got %q", got)
	}
}

func TestRenderItemLine_emptyStringSkipped(t *testing.T) {
	got := renderItemLine(map[string]any{"name": ""})
	if strings.Contains(got, "name") {
		t.Errorf("empty string should be skipped, got %q", got)
	}
}

func TestRenderItemLine_stringNewlineStripped(t *testing.T) {
	got := renderItemLine(map[string]any{"title": "line1\nline2"})
	if strings.Contains(got, "\n") {
		t.Errorf("newline should be replaced in item line, got %q", got)
	}
}

func TestRenderItemLine_stringTruncated(t *testing.T) {
	long := strings.Repeat("y", 100)
	got := renderItemLine(map[string]any{"body": long})
	parts := strings.Split(got, "body:")
	if len(parts) < 2 {
		t.Fatalf("expected body: in output, got %q", got)
	}
	if len(parts[1]) > 80 {
		t.Errorf("string value should be truncated to 80 chars")
	}
}

func TestRenderItemLine_stringArray(t *testing.T) {
	got := renderItemLine(map[string]any{"tags": []any{"go", "test"}})
	if !strings.Contains(got, "tags:[go,test]") {
		t.Errorf("expected tags:[go,test], got %q", got)
	}
}

func TestRenderItemLine_stringArrayWithNonStrings(t *testing.T) {
	got := renderItemLine(map[string]any{"mixed": []any{"str", 42, true}})
	if strings.Contains(got, "42") || strings.Contains(got, "true") {
		t.Errorf("non-string array elements should be skipped, got %q", got)
	}
}

func TestRenderItemLine_emptyStringArraySkipped(t *testing.T) {
	got := renderItemLine(map[string]any{"nums": []any{1, 2, 3}})
	if strings.Contains(got, "nums") {
		t.Errorf("array with no string elements should be skipped, got %q", got)
	}
}

func TestRenderItemLine_nestedObjectSkipped(t *testing.T) {
	got := renderItemLine(map[string]any{"meta": map[string]any{"x": 1}})
	if strings.Contains(got, "meta") {
		t.Errorf("nested object should be skipped, got %q", got)
	}
}

func TestFindPrimaryArray_noArrays(t *testing.T) {
	k, arr := findPrimaryArray(map[string]any{"a": 1, "b": "str"})
	if k != "" || arr != nil {
		t.Errorf("expected empty key and nil array, got %q %v", k, arr)
	}
}

func TestFindPrimaryArray_singleArray(t *testing.T) {
	m := map[string]any{"items": []any{1, 2, 3}, "total": 3}
	k, arr := findPrimaryArray(m)
	if k != "items" || len(arr) != 3 {
		t.Errorf("expected items array, got key=%q len=%d", k, len(arr))
	}
}

func TestFindPrimaryArray_largestArrayWins(t *testing.T) {
	m := map[string]any{
		"small": []any{1},
		"big":   []any{1, 2, 3, 4, 5},
	}
	k, arr := findPrimaryArray(m)
	if k != "big" || len(arr) != 5 {
		t.Errorf("expected big array, got key=%q len=%d", k, len(arr))
	}
}

func TestIsScalarValue_primitives(t *testing.T) {
	cases := []any{nil, true, false, 42, float64(3.14), "hello"}
	for _, c := range cases {
		if !isScalarValue(c) {
			t.Errorf("expected %v to be scalar", c)
		}
	}
}

func TestIsScalarValue_map(t *testing.T) {
	if isScalarValue(map[string]any{}) {
		t.Error("map should not be scalar")
	}
}

func TestIsScalarValue_slice(t *testing.T) {
	if isScalarValue([]any{}) {
		t.Error("slice should not be scalar")
	}
}

func makeEnvelope(ok bool, data any) *response.Envelope {
	e := &response.Envelope{OK: ok}
	if ok {
		e.Data = data
	} else {
		e.Error = "tool_error"
		e.Message = "something went wrong"
	}
	return e
}

func TestRenderLines_header(t *testing.T) {
	e := makeEnvelope(true, "hello")
	out := renderLines("myserver", "mytool", e)
	if !strings.HasPrefix(out, "[myserver.mytool]\n") {
		t.Errorf("expected header [myserver.mytool], got: %q", out)
	}
}

func TestRenderLines_withFile(t *testing.T) {
	e := makeEnvelope(true, "hello")
	path := "/tmp/resp.json"
	e.File = &path
	out := renderLines("srv", "tool", e)
	if !strings.Contains(out, "file:/tmp/resp.json") {
		t.Errorf("expected file path in header, got: %q", out)
	}
}

func TestRenderLines_error(t *testing.T) {
	e := makeEnvelope(false, nil)
	out := renderLines("srv", "tool", e)
	if !strings.Contains(out, "ERROR tool_error") {
		t.Errorf("expected ERROR line, got: %q", out)
	}
	if !strings.Contains(out, "something went wrong") {
		t.Errorf("expected error message, got: %q", out)
	}
}

func TestRenderLines_stringData(t *testing.T) {
	e := makeEnvelope(true, "hello world")
	out := renderLines("srv", "tool", e)
	if !strings.Contains(out, "hello world") {
		t.Errorf("expected string data, got: %q", out)
	}
}

func TestRenderLines_topLevelArray(t *testing.T) {
	items := []any{
		map[string]any{"name": "alice"},
		map[string]any{"name": "bob"},
	}
	e := makeEnvelope(true, items)
	out := renderLines("srv", "tool", e)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 4 {
		t.Errorf("expected at least 4 lines for 2-item array, got %d: %q", len(lines), out)
	}
}

func TestRenderLines_mapWithPrimaryArray(t *testing.T) {
	data := map[string]any{
		"total": float64(2),
		"items": []any{"a", "b"},
	}
	e := makeEnvelope(true, data)
	out := renderLines("srv", "tool", e)
	if !strings.Contains(out, "total:") {
		t.Errorf("expected scalar total: in output, got: %q", out)
	}
	if !strings.Contains(out, "a") || !strings.Contains(out, "b") {
		t.Errorf("expected array items in output, got: %q", out)
	}
}

func TestRenderLines_unknownScalarData(t *testing.T) {
	e := makeEnvelope(true, float64(42))
	out := renderLines("srv", "tool", e)
	if !strings.Contains(out, "42") {
		t.Errorf("expected scalar value in output, got: %q", out)
	}
}
