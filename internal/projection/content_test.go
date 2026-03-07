package projection_test

import (
	"strings"
	"testing"

	"github.com/minimcp/minimcp/internal/config"
	"github.com/minimcp/minimcp/internal/projection"
)

func TestDetectHTML(t *testing.T) {
	if projection.DetectContentType("<p>Hello <b>world</b></p>") != projection.ContentHTML {
		t.Error("expected HTML detection")
	}
}

func TestDetectMarkdown(t *testing.T) {
	if projection.DetectContentType("## Heading\n\n**bold** text") != projection.ContentMarkdown {
		t.Error("expected Markdown detection")
	}
}

func TestDetectPlain(t *testing.T) {
	if projection.DetectContentType("just plain text") != projection.ContentPlain {
		t.Error("expected plain text detection")
	}
}

func TestStripHTML(t *testing.T) {
	input := "<p>Hello <b>world</b>. <a href='#'>link</a></p>"
	out := projection.StripHTML(input)

	if strings.Contains(out, "<") || strings.Contains(out, ">") {
		t.Errorf("HTML tags should be stripped, got: %s", out)
	}
	if !strings.Contains(out, "Hello") || !strings.Contains(out, "world") {
		t.Errorf("text content should be preserved, got: %s", out)
	}
}

func TestStripMarkdown(t *testing.T) {
	input := "## Heading\n\n**bold** and *italic* text\n\n[link](https://example.com)"
	out := projection.StripMarkdown(input)

	if strings.Contains(out, "##") {
		t.Errorf("heading syntax should be stripped, got: %s", out)
	}
	if strings.Contains(out, "**") {
		t.Errorf("bold syntax should be stripped, got: %s", out)
	}
	if !strings.Contains(out, "Heading") || !strings.Contains(out, "bold") {
		t.Errorf("text content should be preserved, got: %s", out)
	}
	if strings.Contains(out, "https://example.com") {
		t.Errorf("link URL should be stripped, got: %s", out)
	}
	if !strings.Contains(out, "link") {
		t.Errorf("link text should be kept, got: %s", out)
	}
}

func TestStripContentDispatch(t *testing.T) {
	html := "<p>Hello <b>world</b></p>"
	result := projection.StripContent(html)
	if strings.Contains(result, "<p>") {
		t.Errorf("expected HTML stripped, got: %s", result)
	}
}

func TestProjectionStripsHTMLInSummary(t *testing.T) {
	value := map[string]any{
		"title": "My Page",
		"body":  "<p>Hello <b>world</b></p>",
	}

	cfg := &config.ProjectionConfig{StripContent: true}
	result := projection.Apply(value, cfg, defaultLimits)
	m := result.Summary.(map[string]any)

	body := m["body"].(string)
	if strings.Contains(body, "<p>") || strings.Contains(body, "<b>") {
		t.Errorf("HTML should be stripped from summary, got: %s", body)
	}
	if !strings.Contains(body, "Hello") || !strings.Contains(body, "world") {
		t.Errorf("text content should be preserved, got: %s", body)
	}
}
