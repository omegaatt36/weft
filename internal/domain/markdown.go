package domain

import (
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const wikiLinkHrefPrefix = "#wikilink/"

// ExtractTitle determines a note's display title from YAML frontmatter "title",
// falling back to the first H1 heading and finally the filename stem.
func ExtractTitle(notePath, content string) string {
	normalized := normalizeNewlines(content)
	fm, body := splitFrontmatter(normalized)
	if title := frontmatterTitle(fm); title != "" {
		return title
	}
	for _, h := range ExtractHeadings(body) {
		if h.Level == 1 && h.Text != "" {
			return h.Text
		}
	}
	return NoteStem(notePath)
}

// ExtractTags returns normalized lowercase deduplicated tags from YAML
// frontmatter and inline #tag tokens outside code blocks and inline code.
func ExtractTags(content string) []string {
	normalized := normalizeNewlines(content)
	fm, body := splitFrontmatter(normalized)
	seen := make(map[string]struct{})
	add := func(raw string) {
		tag := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "#"))
		if isValidTag(tag) {
			seen[tag] = struct{}{}
		}
	}
	for _, tag := range frontmatterTags(fm) {
		add(tag)
	}

	inFence := false
	var fenceChar byte
	var fenceLen int
	for line := range strings.SplitSeq(body, "\n") {
		if char, n, ok := fenceDelimiter(line); ok {
			if !inFence {
				inFence, fenceChar, fenceLen = true, char, n
			} else if char == fenceChar && n >= fenceLen {
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}
		if _, _, ok := parseATXHeading(line); ok {
			continue
		}
		scrubbed := maskInlineCode(line)
		for _, tag := range scanInlineTags(scrubbed) {
			add(tag)
		}
	}

	tags := make([]string, 0, len(seen))
	for tag := range seen {
		tags = append(tags, tag)
	}
	slices.Sort(tags)
	return tags
}

// ExtractWikiLinks parses [[Target]], [[Target|Alias]], and [[Target#Section|Alias]]
// outside YAML frontmatter, fenced code blocks, and inline code spans.
func ExtractWikiLinks(content string) []WikiLink {
	normalized := normalizeNewlines(content)
	fm, body := splitFrontmatter(normalized)
	lineOffset := 0
	if fm != "" {
		lineOffset = strings.Count(fm, "\n")
	}

	var links []WikiLink
	inFence := false
	var fenceChar byte
	var fenceLen int
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		if char, n, ok := fenceDelimiter(line); ok {
			if !inFence {
				inFence, fenceChar, fenceLen = true, char, n
			} else if char == fenceChar && n >= fenceLen {
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}
		lineNum := lineOffset + i + 1
		scanWikiLinksInLine(line, lineNum, func(link WikiLink, _, _ int) {
			links = append(links, link)
		})
	}
	return links
}

// ExtractHeadings parses ATX headings (# through ######) outside YAML
// frontmatter and fenced code blocks.
func ExtractHeadings(content string) []Heading {
	normalized := normalizeNewlines(content)
	fm, body := splitFrontmatter(normalized)
	lineOffset := 0
	if fm != "" {
		lineOffset = strings.Count(fm, "\n")
	}

	var headings []Heading
	inFence := false
	var fenceChar byte
	var fenceLen int
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		if char, n, ok := fenceDelimiter(line); ok {
			if !inFence {
				inFence, fenceChar, fenceLen = true, char, n
			} else if char == fenceChar && n >= fenceLen {
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}
		if level, text, ok := parseATXHeading(line); ok {
			headings = append(headings, Heading{
				Level: level,
				Text:  text,
				Line:  lineOffset + i + 1,
			})
		}
	}
	return headings
}

// WordStats returns word count, rune count (excluding frontmatter), and
// estimated reading time in minutes (at 200 words/minute, minimum 1 when non-empty).
func WordStats(content string) (words, chars, readMinutes int) {
	_, body := splitFrontmatter(normalizeNewlines(content))
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return 0, 0, 0
	}
	chars = utf8.RuneCountInString(body)
	words = len(strings.Fields(trimmed))
	readMinutes = max(1, (words+199)/200)
	return words, chars, readMinutes
}

// RenderForPreview strips leading YAML frontmatter and rewrites Obsidian-style
// wiki-links into safe fragment links (#wikilink/<escaped>) accepted by
// FluidUI's MarkdownView sanitizer.
func RenderForPreview(content string) string {
	_, body := splitFrontmatter(normalizeNewlines(content))
	lines := strings.Split(body, "\n")
	inFence := false
	var fenceChar byte
	var fenceLen int
	for i, line := range lines {
		if char, n, ok := fenceDelimiter(line); ok {
			if !inFence {
				inFence, fenceChar, fenceLen = true, char, n
			} else if char == fenceChar && n >= fenceLen {
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}
		lines[i] = rewriteWikiLinksInLine(line)
	}
	return strings.Join(lines, "\n")
}

// ParseWikiLinkHref decodes a preview link created by RenderForPreview.
func ParseWikiLinkHref(href string) (string, bool) {
	raw, ok := strings.CutPrefix(href, wikiLinkHrefPrefix)
	if !ok || raw == "" {
		return "", false
	}
	target, err := url.PathUnescape(raw)
	if err != nil || strings.TrimSpace(target) == "" {
		return "", false
	}
	return target, true
}

func normalizeNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

// splitFrontmatter separates a leading YAML frontmatter block delimited by "---".
// The returned rawFrontmatter preserves its newlines so callers can compute
// accurate 1-based line numbers into the original document.
func splitFrontmatter(s string) (rawFrontmatter, body string) {
	if !strings.HasPrefix(s, "---\n") && s != "---" {
		return "", s
	}
	rest := strings.TrimPrefix(s, "---\n")
	idx := 0
	for idx <= len(rest) {
		end := strings.IndexByte(rest[idx:], '\n')
		var line string
		var next int
		if end < 0 {
			line = rest[idx:]
			next = len(rest)
		} else {
			line = rest[idx : idx+end]
			next = idx + end + 1
		}
		if strings.TrimSpace(line) == "---" || strings.TrimSpace(line) == "..." {
			fm := s[:len("---\n")+next]
			return fm, rest[next:]
		}
		if end < 0 {
			break
		}
		idx = next
	}
	return "", s
}

func frontmatterTitle(fm string) string {
	if fm == "" {
		return ""
	}
	for line := range strings.SplitSeq(fm, "\n") {
		trimmed := strings.TrimSpace(line)
		if value, ok := strings.CutPrefix(trimmed, "title:"); ok {
			return unquoteYAML(strings.TrimSpace(value))
		}
	}
	return ""
}

func frontmatterTags(fm string) []string {
	if fm == "" {
		return nil
	}
	var tags []string
	inTagsList := false
	for line := range strings.SplitSeq(fm, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "---" || trimmed == "..." || trimmed == "" {
			if inTagsList && trimmed == "" {
				continue
			}
			continue
		}
		if inTagsList {
			if item, ok := strings.CutPrefix(trimmed, "- "); ok {
				tags = append(tags, unquoteYAML(strings.TrimSpace(item)))
				continue
			}
			if strings.Contains(trimmed, ":") {
				inTagsList = false
			}
		}
		if value, ok := strings.CutPrefix(trimmed, "tags:"); ok {
			value = strings.TrimSpace(value)
			if value == "" {
				inTagsList = true
				continue
			}
			if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
				inner := value[1 : len(value)-1]
				for part := range strings.SplitSeq(inner, ",") {
					if v := unquoteYAML(strings.TrimSpace(part)); v != "" {
						tags = append(tags, v)
					}
				}
				continue
			}
			for part := range strings.FieldsSeq(strings.ReplaceAll(value, ",", " ")) {
				if v := unquoteYAML(part); v != "" {
					tags = append(tags, v)
				}
			}
		}
	}
	return tags
}

func unquoteYAML(s string) string {
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func fenceDelimiter(line string) (byte, int, bool) {
	trimmed := strings.TrimLeft(line, " \t")
	if len(trimmed) < 3 {
		return 0, 0, false
	}
	ch := trimmed[0]
	if ch != '`' && ch != '~' {
		return 0, 0, false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, false
	}
	return ch, n, true
}

func parseATXHeading(line string) (int, string, bool) {
	trimmed := strings.TrimLeft(line, " \t")
	level := 0
	for level < len(trimmed) && trimmed[level] == '#' {
		level++
	}
	if level == 0 || level > 6 {
		return 0, "", false
	}
	if level < len(trimmed) && trimmed[level] != ' ' && trimmed[level] != '\t' {
		return 0, "", false
	}
	text := strings.TrimSpace(trimmed[level:])
	// Strip optional closing ATX hashes when preceded by whitespace.
	if idx := strings.LastIndexAny(text, " \t"); idx >= 0 {
		tail := strings.TrimSpace(text[idx:])
		if tail != "" && strings.Trim(tail, "#") == "" {
			text = strings.TrimSpace(text[:idx])
		}
	}
	return level, text, true
}

func maskInlineCode(line string) string {
	var b strings.Builder
	b.Grow(len(line))
	for i := 0; i < len(line); {
		if line[i] != '`' {
			b.WriteByte(line[i])
			i++
			continue
		}
		tickLen := 0
		for i+tickLen < len(line) && line[i+tickLen] == '`' {
			tickLen++
		}
		end := findClosingBackticks(line, i+tickLen, tickLen)
		if end < 0 {
			for range tickLen {
				b.WriteByte(' ')
			}
			i += tickLen
			continue
		}
		for range end + tickLen - i {
			b.WriteByte(' ')
		}
		i = end + tickLen
	}
	return b.String()
}

func findClosingBackticks(s string, start, tickLen int) int {
	for i := start; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		n := 0
		for i+n < len(s) && s[i+n] == '`' {
			n++
		}
		if n == tickLen {
			return i
		}
		i += n
	}
	return -1
}

func scanInlineTags(line string) []string {
	var tags []string
	for i := 0; i < len(line); {
		if line[i] != '#' {
			i++
			continue
		}
		if i > 0 {
			prev, _ := utf8.DecodeLastRuneInString(line[:i])
			if unicode.IsLetter(prev) || unicode.IsDigit(prev) || prev == '_' || prev == '/' || prev == '&' {
				i++
				continue
			}
		}
		start := i + 1
		end := start
		for end < len(line) {
			r, size := utf8.DecodeRuneInString(line[end:])
			if isTagRune(r) {
				end += size
				continue
			}
			break
		}
		if end > start {
			candidate := strings.TrimRight(line[start:end], "/-_")
			if isValidTag(candidate) {
				tags = append(tags, candidate)
			}
		}
		i = max(end, i+1)
	}
	return tags
}

func isTagRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '/'
}

func isValidTag(tag string) bool {
	if tag == "" || strings.HasPrefix(tag, "/") || strings.HasSuffix(tag, "/") {
		return false
	}
	hasLetter := false
	for _, r := range tag {
		if !isTagRune(r) {
			return false
		}
		if unicode.IsLetter(r) {
			hasLetter = true
		}
	}
	return hasLetter
}

func scanWikiLinksInLine(line string, lineNum int, emit func(link WikiLink, start, end int)) {
	for i := 0; i < len(line); {
		if line[i] == '`' {
			tickLen := 0
			for i+tickLen < len(line) && line[i+tickLen] == '`' {
				tickLen++
			}
			if end := findClosingBackticks(line, i+tickLen, tickLen); end >= 0 {
				i = end + tickLen
				continue
			}
			i += tickLen
			continue
		}
		if i+1 < len(line) && line[i] == '[' && line[i+1] == '[' {
			closeIdx := strings.Index(line[i+2:], "]]")
			if closeIdx >= 0 {
				inner := line[i+2 : i+2+closeIdx]
				if link, ok := parseWikiLinkInner(inner, line[i:i+2+closeIdx+2], lineNum); ok {
					emit(link, i, i+2+closeIdx+2)
				}
				i = i + 2 + closeIdx + 2
				continue
			}
		}
		i++
	}
}

func parseWikiLinkInner(inner, raw string, lineNum int) (WikiLink, bool) {
	if strings.ContainsAny(inner, "[]\n\r") {
		return WikiLink{}, false
	}
	targetPart, alias, hasAlias := strings.Cut(inner, "|")
	target, section, _ := strings.Cut(targetPart, "#")
	target = strings.TrimSpace(target)
	section = strings.TrimSpace(section)
	if hasAlias {
		alias = strings.TrimSpace(alias)
	}
	if target == "" {
		return WikiLink{}, false
	}
	return WikiLink{
		Target:  target,
		Section: section,
		Alias:   alias,
		Raw:     raw,
		Line:    lineNum,
	}, true
}

func rewriteWikiLinksInLine(line string) string {
	var b strings.Builder
	last := 0
	scanWikiLinksInLine(line, 0, func(link WikiLink, start, end int) {
		b.WriteString(line[last:start])
		display := link.Alias
		if display == "" {
			display = link.Target
			if link.Section != "" {
				display += "#" + link.Section
			}
		}
		b.WriteByte('[')
		b.WriteString(display)
		b.WriteString("](")
		b.WriteString(wikiLinkHrefPrefix)
		b.WriteString(url.PathEscape(link.Target))
		b.WriteByte(')')
		last = end
	})
	if last == 0 {
		return line
	}
	b.WriteString(line[last:])
	return b.String()
}
