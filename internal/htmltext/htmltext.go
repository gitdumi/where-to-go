// Package htmltext turns an HTML fragment into readable plain text that keeps
// its paragraphs, so a description can be shown formatted without trusting the
// source's HTML.
package htmltext

import (
	"html"
	"regexp"
	"strings"
)

// Breaks are first marked with these private-use characters, then each run of
// marks becomes one blank line (if any mark in it is a paragraph) or one line
// break. That way "</div><div>" gives one line break, not two.
const (
	para = ""
	line = ""
)

var (
	// Script and style contents are never text.
	dropRe = regexp.MustCompile(`(?is)<(script|style)\b[^>]*>.*?</(script|style)>`)
	paraRe = regexp.MustCompile(`(?i)</?p\b[^>]*>`)
	lineRe = regexp.MustCompile(`(?i)<br\s*/?>|</?(div|h[1-6]|tr|section|article|header|footer|ul|ol)\b[^>]*>|</li\s*>`)
	itemRe = regexp.MustCompile(`(?i)<li\b[^>]*>`) // a list item starts a line with a bullet
	tagRe  = regexp.MustCompile(`<[^>]*>`)

	blankLinesRe = regexp.MustCompile(`\n[ \t]*\n\s*`)
	breaksRe     = regexp.MustCompile(`\s*[\x{E000}\x{E001}][\s\x{E000}\x{E001}]*`)
)

// Text returns s as plain text. Paragraphs are separated by a blank line;
// line breaks, headings, divs and list items start a new line, and list items
// get a bullet. Spaces within a line are collapsed. Text without HTML keeps its
// own line breaks and blank lines.
func Text(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = dropRe.ReplaceAllString(s, " ")
	if tagRe.MatchString(s) {
		// In HTML, newlines in the source are just spaces.
		s = strings.ReplaceAll(s, "\n", " ")
		s = paraRe.ReplaceAllString(s, para)
		s = lineRe.ReplaceAllString(s, line)
		s = itemRe.ReplaceAllString(s, line+"• ")
		s = tagRe.ReplaceAllString(s, " ")
	} else {
		s = blankLinesRe.ReplaceAllString(s, para)
		s = strings.ReplaceAll(s, "\n", line)
	}
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, " ", " ") // &nbsp;

	s = breaksRe.ReplaceAllStringFunc(s, func(run string) string {
		if strings.Contains(run, para) {
			return "\n\n"
		}
		return "\n"
	})
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.Join(strings.Fields(l), " ")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
