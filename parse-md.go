package main

import (
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ---------- Markdown parsing ----------

// section is a Markdown heading chapter.
type section struct {
	line  int
	title string
	level int
}

// link is an inline Markdown [text](target) reference on a source line.
type link struct {
	line  int    // source line
	start int    // rune offset of the opening '[' within the source line
	end   int    // rune offset just past the closing ')'
	url   string // link target
	text  string // displayed text: the whole [text](target) span
}

var linkRe = regexp.MustCompile(`\[([^\]\n]*)\]\(([^()\s]+)(?:\s+"[^"]*")?\)`)

// parseHeadings detects ATX-style Markdown headings (# ... ######).
func parseHeadings(lines []string) []section {
	var out []section
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if !strings.HasPrefix(t, "#") {
			continue
		}
		level := 0
		for level < len(t) && t[level] == '#' {
			level++
		}
		if level > 6 || (len(t) > level && t[level] != ' ') {
			continue
		}
		title := strings.TrimSpace(t[level:])
		if title == "" {
			continue
		}
		out = append(out, section{line: i, title: title, level: level})
	}
	return out
}

// parseLinks extracts inline Markdown links from lines, in document order.
// Images (![alt](src)) and reference-style links are ignored.
func parseLinks(lines []string) []link {
	var out []link
	for i, l := range lines {
		runes := []rune(l)
		for _, m := range linkRe.FindAllStringSubmatchIndex(l, -1) {
			if m[0] > 0 && l[m[0]-1] == '!' {
				continue // image, not a link
			}
			start := byteToRuneIndex(runes, m[0])
			end := byteToRuneIndex(runes, m[1])
			out = append(out, link{
				line:  i,
				start: start,
				end:   end,
				url:   unescapeMarkdown(string(runes[byteToRuneIndex(runes, m[4]):byteToRuneIndex(runes, m[5])])),
				text:  string(runes[start:end]),
			})
		}
	}
	return out
}

// resolveLink turns a Markdown link target into a fetchable address relative to addr.
// It returns "" for targets that cannot be opened (e.g. in-page anchors).
func resolveLink(addr, target string) string {
	target = strings.TrimSpace(target)
	if target == "" || strings.HasPrefix(target, "#") {
		return "" // empty target or in-page anchor
	}
	if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
		return target
	}
	if u, err := url.Parse(addr); err == nil && u.Scheme != "" && u.Host != "" {
		if ref, err := url.Parse(target); err == nil {
			return u.ResolveReference(ref).String()
		}
	}
	if path.IsAbs(target) {
		return target
	}
	return path.Join(path.Dir(addr), target)
}

// byteToRuneIndex converts a byte offset into a rune offset within runes.
func byteToRuneIndex(runes []rune, byteIdx int) int {
	b := 0
	for i, r := range runes {
		if b >= byteIdx {
			return i
		}
		b += utf8.RuneLen(r)
	}
	return len(runes)
}

// unescapeMarkdown resolves backslash escapes for common Markdown punctuation.
func unescapeMarkdown(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && strings.ContainsRune("[]()#", rune(s[i+1])) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
