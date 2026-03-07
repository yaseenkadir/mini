package server

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/minimcp/minimcp/internal/response"
)

// renderLines renders the envelope as a compact line-per-item format.
// For responses with a primary array, each item is one line.
// This is ~40% more compact than JSON for list data.
func renderLines(server, tool string, e *response.Envelope) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[%s.%s]", server, tool)
	if e.File != nil {
		fmt.Fprintf(&b, " file:%s", *e.File)
	}
	b.WriteByte('\n')
	if !e.OK {
		fmt.Fprintf(&b, "ERROR %s: %s\n", e.Error, e.Message)
		return b.String()
	}
	writeLineData(&b, e.Data)
	return b.String()
}

func writeLineData(b *strings.Builder, data any) {
	switch v := data.(type) {
	case []any:
		writeItems(b, v)
	case string:
		b.WriteString(v)
		b.WriteByte('\n')
	case map[string]any:
		writeMapLines(b, v)
	default:
		raw, _ := json.Marshal(data)
		b.Write(raw)
		b.WriteByte('\n')
	}
}

func writeMapLines(b *strings.Builder, m map[string]any) {
	mainKey, mainArr := findPrimaryArray(m)
	for k, v := range m {
		if k == mainKey {
			continue
		}
		if isScalarValue(v) {
			fmt.Fprintf(b, "%s:%v\n", k, v)
		}
	}
	writeItems(b, mainArr)
}

func findPrimaryArray(m map[string]any) (string, []any) {
	var key string
	var arr []any
	for k, v := range m {
		if a, ok := v.([]any); ok && len(a) > len(arr) {
			key, arr = k, a
		}
	}
	return key, arr
}

func isScalarValue(v any) bool {
	switch v.(type) {
	case map[string]any, []any:
		return false
	default:
		return true
	}
}

// writeItems renders a slice of items. If all items are objects with identical
// keys, it emits a single header row then value-only rows (TOON-style), saving
// ~30-50% tokens vs repeating key:value on every line.
func writeItems(b *strings.Builder, items []any) {
	if headers := uniformKeys(items); headers != nil {
		b.WriteString(strings.Join(headers, " ") + "\n")
		for _, item := range items {
			b.WriteString(renderValueRow(item.(map[string]any), headers) + "\n")
		}
		return
	}
	for _, item := range items {
		switch v := item.(type) {
		case string:
			b.WriteString(v + "\n")
		case map[string]any:
			b.WriteString(renderItemLine(v) + "\n")
		}
	}
}

// uniformKeys returns sorted keys if every item is a map with identical keys,
// nil otherwise. Requires at least 2 items to be worth a header row.
func uniformKeys(items []any) []string {
	if len(items) < 2 {
		return nil
	}
	first, ok := items[0].(map[string]any)
	if !ok {
		return nil
	}
	keys := sortedKeys(first)
	for _, item := range items[1:] {
		m, ok := item.(map[string]any)
		if !ok || len(m) != len(keys) {
			return nil
		}
		for _, k := range keys {
			if _, exists := m[k]; !exists {
				return nil
			}
		}
	}
	return keys
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// renderValueRow emits column values in header order; uses "-" for zero/null/false.
func renderValueRow(m map[string]any, headers []string) string {
	parts := make([]string, len(headers))
	for i, k := range headers {
		parts[i] = formatScalar(m[k])
	}
	return strings.Join(parts, " ")
}

// sanitizeLine replaces control characters and truncates long strings for line output.
func sanitizeLine(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", "")
	if len(s) > 80 {
		s = s[:77] + "..."
	}
	return s
}

func formatScalar(v any) string {
	switch sv := v.(type) {
	case nil:
		return "-"
	case bool:
		if sv {
			return "true"
		}
		return "-"
	case float64:
		if sv == 0 {
			return "-"
		}
		return fmt.Sprintf("%v", sv)
	case int:
		return formatInt(int64(sv))
	case int64:
		return formatInt(sv)
	case string:
		if sv == "" {
			return "-"
		}
		return sanitizeLine(sv)
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}

func formatInt(n int64) string {
	if n == 0 {
		return "-"
	}
	return fmt.Sprintf("%d", n)
}

// renderItemLine renders a map as space-separated key:value pairs,
// skipping zero/empty/false values (they add noise without information).
func renderItemLine(m map[string]any) string {
	var nums, strs, arrs []string
	for k, v := range m {
		nums, strs, arrs = classifyField(nums, strs, arrs, k, v)
	}
	return strings.Join(append(append(nums, strs...), arrs...), " ")
}

func classifyField(nums, strs, arrs []string, k string, v any) ([]string, []string, []string) {
	switch sv := v.(type) {
	case float64:
		if sv != 0 {
			nums = append(nums, fmt.Sprintf("%s:%v", k, sv))
		}
	case int:
		if sv != 0 {
			nums = append(nums, fmt.Sprintf("%s:%d", k, sv))
		}
	case int64:
		if sv != 0 {
			nums = append(nums, fmt.Sprintf("%s:%d", k, sv))
		}
	case bool:
		if sv {
			nums = append(nums, "+"+k)
		}
	case string:
		if sv != "" {
			strs = append(strs, fmt.Sprintf("%s:%s", k, sanitizeLine(sv)))
		}
	case []any:
		if s := renderStringArray(k, sv); s != "" {
			arrs = append(arrs, s)
		}
	}
	return nums, strs, arrs
}

func renderStringArray(k string, items []any) string {
	var parts []string
	for _, elem := range items {
		if s, ok := elem.(string); ok {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return fmt.Sprintf("%s:[%s]", k, strings.Join(parts, ","))
}
