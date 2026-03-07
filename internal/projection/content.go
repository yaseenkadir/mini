package projection

import (
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

// ContentType describes the format of a string field.
type ContentType int

const (
	ContentPlain ContentType = iota
	ContentHTML
	ContentMarkdown
)

// DetectContentType sniffs whether a string looks like HTML or Markdown.
func DetectContentType(s string) ContentType {
	trimmed := strings.TrimSpace(s)
	if htmlTagPattern.MatchString(trimmed) {
		return ContentHTML
	}
	if looksLikeMarkdown(trimmed) {
		return ContentMarkdown
	}
	return ContentPlain
}

func looksLikeMarkdown(s string) bool {
	return markdownPattern.MatchString(s)
}

var markdownPattern = regexp.MustCompile(`(?m)^#{1,6} |^\* |\*\*|__|\[.+\]\(.+\)|` + "```")

// StripHTML removes HTML tags and decodes entities, preserving paragraph breaks.
func StripHTML(s string) string {
	tokenizer := html.NewTokenizer(strings.NewReader(s))
	var sb strings.Builder

	for {
		tt := tokenizer.Next()
		switch tt {
		case html.ErrorToken:
			return normalizeWhitespace(sb.String())
		case html.TextToken:
			sb.Write(tokenizer.Text())
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := tokenizer.TagName()
			if isBlockElement(string(name)) {
				sb.WriteByte('\n')
			}
		}
	}
}

func isBlockElement(tag string) bool {
	switch tag {
	case "p", "div", "br", "h1", "h2", "h3", "h4", "h5", "h6",
		"li", "tr", "td", "th", "blockquote", "pre":
		return true
	}
	return false
}

// StripMarkdown removes Markdown formatting syntax, keeping content.
func StripMarkdown(s string) string {
	s = headingPattern.ReplaceAllString(s, "")
	s = boldItalicPattern.ReplaceAllString(s, "$1$2")
	s = linkPattern.ReplaceAllString(s, "$1")
	s = codeFencePattern.ReplaceAllString(s, "")
	s = inlineCodePattern.ReplaceAllString(s, "$1")
	return normalizeWhitespace(s)
}

var (
	htmlTagPattern    = regexp.MustCompile(`(?i)^<[a-z][a-z0-9]*[\s>]`)
	headingPattern    = regexp.MustCompile(`(?m)^#{1,6} `)
	boldItalicPattern = regexp.MustCompile(`\*{1,2}([^*]+)\*{1,2}|_{1,2}([^_]+)_{1,2}`)
	linkPattern       = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	codeFencePattern  = regexp.MustCompile("(?m)^```[^\n]*\n?")
	inlineCodePattern = regexp.MustCompile("`([^`]+)`")
)

func normalizeWhitespace(s string) string {
	s = multiSpacePattern.ReplaceAllString(s, " ")
	s = multiNewlinePattern.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

var (
	multiSpacePattern   = regexp.MustCompile(`[^\S\n]+`)
	multiNewlinePattern = regexp.MustCompile(`\n{3,}`)
)

// StripContent strips formatting from a string based on its detected type.
func StripContent(s string) string {
	switch DetectContentType(s) {
	case ContentHTML:
		return StripHTML(s)
	case ContentMarkdown:
		return StripMarkdown(s)
	default:
		return s
	}
}
