package domain

import (
	"slices"
	"strings"
	"testing"
)

func TestExtractTitle(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		content string
		want    string
	}{
		{
			name:    "frontmatter wins over heading",
			path:    "notes/a.md",
			content: "---\ntitle: \"Custom Title\"\n---\n\n# Heading Title\n",
			want:    "Custom Title",
		},
		{
			name:    "first h1 heading wins over filename",
			path:    "notes/file-name.md",
			content: "intro line\n\n# Real Title\n\n## Sub\n",
			want:    "Real Title",
		},
		{
			name:    "ignores heading inside fenced code",
			path:    "notes/fallback.md",
			content: "```sh\n# not a title\n```\n",
			want:    "fallback",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExtractTitle(tc.path, tc.content); got != tc.want {
				t.Fatalf("ExtractTitle = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestExtractTags(t *testing.T) {
	content := strings.Join([]string{
		"---",
		"title: Demo",
		"tags: [Go, desktop/app]",
		"---",
		"# Heading #NotTag",
		"Body has #Sync and #筆記 and duplicate #go plus #12345 and `code #ignored`.",
		"```go",
		"// #fenced_ignored",
		"```",
		"Link https://example.com/#frag should ignore frag.",
	}, "\n")

	want := []string{"desktop/app", "go", "sync", "筆記"}
	got := ExtractTags(content)
	if !slices.Equal(got, want) {
		t.Fatalf("ExtractTags = %v, want %v", got, want)
	}
}

func TestExtractTagsYAMLList(t *testing.T) {
	content := "---\ntags:\n  - Alpha\n  - \"Beta/One\"\n---\nPlain text\n"
	want := []string{"alpha", "beta/one"}
	if got := ExtractTags(content); !slices.Equal(got, want) {
		t.Fatalf("ExtractTags = %v, want %v", got, want)
	}
}

func TestExtractWikiLinksAndPreviewRoundTrip(t *testing.T) {
	content := strings.Join([]string{
		"---",
		"title: Links",
		"---",
		"See [[Architecture/Client-Server Sync|Sync Design]] and [[Welcome#Start]].",
		"Ignore `[[InlineCode]]`.",
		"```md",
		"[[FencedCode]]",
		"```",
	}, "\n")

	links := ExtractWikiLinks(content)
	if len(links) != 2 {
		t.Fatalf("len(ExtractWikiLinks) = %d, want 2 (%+v)", len(links), links)
	}
	if links[0].Target != "Architecture/Client-Server Sync" || links[0].Alias != "Sync Design" || links[0].Line != 4 {
		t.Fatalf("unexpected link[0]: %+v", links[0])
	}
	if links[1].Target != "Welcome" || links[1].Section != "Start" || links[1].Line != 4 {
		t.Fatalf("unexpected link[1]: %+v", links[1])
	}

	preview := RenderForPreview(content)
	if strings.Contains(preview, "title: Links") {
		t.Fatalf("preview should strip frontmatter: %q", preview)
	}
	if !strings.Contains(preview, "[Sync Design](#wikilink/Architecture%2FClient-Server%20Sync)") {
		t.Fatalf("preview missing rewritten aliased link: %q", preview)
	}
	if !strings.Contains(preview, "`[[InlineCode]]`") || !strings.Contains(preview, "[[FencedCode]]") {
		t.Fatalf("preview should leave code spans untouched: %q", preview)
	}

	target, ok := ParseWikiLinkHref("#wikilink/Architecture%2FClient-Server%20Sync")
	if !ok || target != "Architecture/Client-Server Sync" {
		t.Fatalf("ParseWikiLinkHref = (%q, %v), want (%q, true)", target, ok, "Architecture/Client-Server Sync")
	}
	if _, ok := ParseWikiLinkHref("https://example.com"); ok {
		t.Fatalf("external URL must not parse as wikilink")
	}
}

func TestExtractHeadingsAndWordStats(t *testing.T) {
	content := "---\ntitle: Stats\n---\n# One\n\n## Two ##\n\n```go\n# not heading\n```\nHello world test\n"
	headings := ExtractHeadings(content)
	if len(headings) != 2 {
		t.Fatalf("len(headings) = %d, want 2 (%+v)", len(headings), headings)
	}
	if headings[0].Level != 1 || headings[0].Text != "One" || headings[0].Line != 4 {
		t.Fatalf("unexpected heading[0]: %+v", headings[0])
	}
	if headings[1].Level != 2 || headings[1].Text != "Two" || headings[1].Line != 6 {
		t.Fatalf("unexpected heading[1]: %+v", headings[1])
	}

	words, chars, minutes := WordStats(content)
	if words == 0 || chars == 0 || minutes != 1 {
		t.Fatalf("WordStats = (%d, %d, %d), want positive words/chars and 1 min", words, chars, minutes)
	}
}
