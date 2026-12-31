package vault

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/omegaatt36/weft/internal/domain"
)

// NoteStore is the consumer-owned storage port for a local Markdown vault.
type NoteStore interface {
	List(ctx context.Context) ([]domain.Note, error)
	ListDirs(ctx context.Context) ([]string, error)
	Read(ctx context.Context, path string) (domain.Note, error)
	Write(ctx context.Context, path, content string) (domain.Note, error)
	Delete(ctx context.Context, path string) error
	CreateDir(ctx context.Context, dirPath string) error
	Root() string
}

// Service implements vault operations, wiki-link resolution, tags, search,
// backlinks, and link graph derivation.
type Service struct {
	store  NoteStore
	logger *slog.Logger
}

// New constructs a vault Service backed by store.
func New(store NoteStore, logger *slog.Logger) (*Service, error) {
	if store == nil {
		return nil, fmt.Errorf("%w: vault store is required", domain.ErrInvalidConfig)
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{store: store, logger: logger}, nil
}

// Root returns the filesystem root directory of the underlying vault.
func (s *Service) Root() string {
	return s.store.Root()
}

// SeedIfEmpty creates starter notes when a vault contains no Markdown files.
func (s *Service) SeedIfEmpty(ctx context.Context) (bool, error) {
	notes, err := s.store.List(ctx)
	if err != nil {
		return false, fmt.Errorf("list notes for seed: %w", err)
	}
	if len(notes) > 0 {
		return false, nil
	}

	seeds := []struct {
		path    string
		content string
	}{
		{
			path: "Welcome.md",
			content: `---
title: Welcome to Weft
tags: [welcome, obsidian, fluidui]
---

# Welcome to Weft

A native desktop Markdown editor rendered on the GPU with **Wails v3** and **FluidUI** — no embedded web view.

## Highlights

- Local-first plain Markdown vault with real folder trees
- Bidirectional links like [[Architecture/Client-Server Sync|Client-Server Sync]] and [[Guides/Markdown & WikiLinks|Markdown & WikiLinks]]
- Interactive force-directed link graph and backlinks inspector
- Ready for optional server sync and backup snapshots via the built-in HTTP server

## Quick Checklist

- [x] Browse files, folders, and ` + "`#tags`" + ` from the left sidebar
- [x] Switch between Edit, Split, Preview, and Graph views
- [ ] Try the Command Palette (` + "`Cmd/Ctrl+K`" + `)
- [ ] Configure a remote backup server in **Sync Settings**

Start by exploring [[Guides/Markdown & WikiLinks]] or editing this note directly. #getting-started
`,
		},
		{
			path: "Architecture/Client-Server Sync.md",
			content: `---
title: Client-Server Sync
tags: [architecture, sync, backup]
---

# Client-Server Sync

Weft follows a local-first architecture where your Markdown files live on disk, while an optional HTTP server provides synchronization and point-in-time backups.

## Package Boundaries

| Layer | Responsibility |
| --- | --- |
| ` + "`internal/domain`" + ` | Pure types, validation, path rules, Markdown parsing |
| ` + "`internal/service`" + ` | Vault, 3-way Sync, and Backup orchestration |
| ` + "`internal/repository`" + ` | Local FS, HTTP remote client, and server snapshot store |
| ` + "`internal/handler/httpapi`" + ` | Versioned ` + "`/api/v1`" + ` HTTP transport |
| ` + "`internal/ui`" + ` | FluidUI desktop workspace |

## 3-Way Sync Rules

1. Each sync stores the last-known content hash per note in ` + "`.weft/sync-state.json`" + `.
2. Local-only changes push with an optimistic ` + "`expected_hash`" + ` guard.
3. Remote-only changes pull directly into the local vault.
4. Divergent edits preserve your local note and write the remote version as a ` + "`.conflict-<timestamp>.md`" + ` file so nothing is ever lost.

## Running the Server

` + "```sh" + `
go run ./cmd/weft-server -addr :8080 -data ./data/server
` + "```" + `

Return to [[Welcome]] or read [[Guides/Markdown & WikiLinks]]. #backend #design
`,
		},
		{
			path: "Guides/Markdown & WikiLinks.md",
			content: `---
title: Markdown & WikiLinks
tags: [guide, markdown, wikilinks]
---

# Markdown & WikiLinks

Write standard Markdown with Obsidian-style links and tags.

## Wiki-Links

- Direct link: [[Welcome]]
- Aliased link: [[Architecture/Client-Server Sync|Sync Architecture]]
- Unresolved links automatically prompt creation: [[Roadmap]]

## Code Example

` + "```go" + `
package main

import "fmt"

func main() {
    // Tags and [[links]] inside code fences are ignored by the parser.
    fmt.Println("Weft")
}
` + "```" + `

## Tags

Inline tags like #knowledge-base and #workflow/daily appear in the left **Tags** tab and work inside search queries.

> Tip: Use the right-hand **Outline** and **Links** tabs to navigate long notes quickly.
`,
		},
	}

	for _, seed := range seeds {
		if _, err := s.store.Write(ctx, seed.path, seed.content); err != nil {
			return false, fmt.Errorf("write seed note %q: %w", seed.path, err)
		}
	}
	s.logger.InfoContext(ctx, "seeded empty vault", "root", s.store.Root(), "count", len(seeds))
	return true, nil
}

// ListNotes returns lightweight summaries sorted by POSIX relative path.
func (s *Service) ListNotes(ctx context.Context) ([]domain.NoteSummary, error) {
	notes, err := s.store.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list notes: %w", err)
	}
	summaries := make([]domain.NoteSummary, 0, len(notes))
	for _, n := range notes {
		enriched := enrichNote(n)
		summaries = append(summaries, domain.NoteSummary{
			Path:      enriched.Path,
			Title:     enriched.Title,
			Folder:    domain.NoteFolder(enriched.Path),
			Hash:      enriched.Hash,
			Size:      enriched.Size,
			UpdatedAt: enriched.UpdatedAt,
			Tags:      enriched.Tags,
		})
	}
	slices.SortFunc(summaries, func(a, b domain.NoteSummary) int {
		return strings.Compare(a.Path, b.Path)
	})
	return summaries, nil
}

// ListDirs returns sorted relative folder paths in the vault.
func (s *Service) ListDirs(ctx context.Context) ([]string, error) {
	dirs, err := s.store.ListDirs(ctx)
	if err != nil {
		return nil, fmt.Errorf("list directories: %w", err)
	}
	out := slices.Clone(dirs)
	slices.Sort(out)
	return out, nil
}

// OpenNote validates path, reads the note, and populates parsed metadata.
func (s *Service) OpenNote(ctx context.Context, rawPath string) (domain.Note, error) {
	notePath, err := domain.NormalizeNotePath(rawPath)
	if err != nil {
		return domain.Note{}, err
	}
	note, err := s.store.Read(ctx, notePath)
	if err != nil {
		return domain.Note{}, fmt.Errorf("open note %q: %w", notePath, err)
	}
	return enrichNote(note), nil
}

// CreateNote creates a new Markdown note and returns ErrNoteAlreadyExists if it already exists.
func (s *Service) CreateNote(ctx context.Context, rawPath, initialContent string) (domain.Note, error) {
	notePath, err := domain.NormalizeNotePath(rawPath)
	if err != nil {
		return domain.Note{}, err
	}
	if _, err := s.store.Read(ctx, notePath); err == nil {
		return domain.Note{}, fmt.Errorf("%w: %s", domain.ErrNoteAlreadyExists, notePath)
	} else if !errors.Is(err, domain.ErrNoteNotFound) {
		return domain.Note{}, fmt.Errorf("check existing note %q: %w", notePath, err)
	}
	content := initialContent
	if content == "" {
		content = fmt.Sprintf("# %s\n\n", domain.NoteStem(notePath))
	}
	note, err := s.store.Write(ctx, notePath, content)
	if err != nil {
		return domain.Note{}, fmt.Errorf("create note %q: %w", notePath, err)
	}
	return enrichNote(note), nil
}

// SaveNote writes updated content to notePath.
func (s *Service) SaveNote(ctx context.Context, rawPath, content string) (domain.Note, error) {
	notePath, err := domain.NormalizeNotePath(rawPath)
	if err != nil {
		return domain.Note{}, err
	}
	note, err := s.store.Write(ctx, notePath, content)
	if err != nil {
		return domain.Note{}, fmt.Errorf("save note %q: %w", notePath, err)
	}
	return enrichNote(note), nil
}

// RenameNote copies oldPath to newPath and removes oldPath.
func (s *Service) RenameNote(ctx context.Context, rawOld, rawNew string) (domain.Note, error) {
	oldPath, err := domain.NormalizeNotePath(rawOld)
	if err != nil {
		return domain.Note{}, err
	}
	newPath, err := domain.NormalizeNotePath(rawNew)
	if err != nil {
		return domain.Note{}, err
	}
	if oldPath == newPath {
		return s.OpenNote(ctx, oldPath)
	}
	existing, err := s.store.Read(ctx, oldPath)
	if err != nil {
		return domain.Note{}, fmt.Errorf("read note for rename %q: %w", oldPath, err)
	}
	if _, err := s.store.Read(ctx, newPath); err == nil {
		return domain.Note{}, fmt.Errorf("%w: %s", domain.ErrNoteAlreadyExists, newPath)
	} else if !errors.Is(err, domain.ErrNoteNotFound) {
		return domain.Note{}, fmt.Errorf("check destination %q: %w", newPath, err)
	}
	written, err := s.store.Write(ctx, newPath, existing.Content)
	if err != nil {
		return domain.Note{}, fmt.Errorf("write renamed note %q: %w", newPath, err)
	}
	if err := s.store.Delete(ctx, oldPath); err != nil {
		return domain.Note{}, fmt.Errorf("remove old note %q after rename: %w", oldPath, err)
	}
	return enrichNote(written), nil
}

// DeleteNote deletes the note at rawPath.
func (s *Service) DeleteNote(ctx context.Context, rawPath string) error {
	notePath, err := domain.NormalizeNotePath(rawPath)
	if err != nil {
		return err
	}
	if err := s.store.Delete(ctx, notePath); err != nil {
		return fmt.Errorf("delete note %q: %w", notePath, err)
	}
	return nil
}

// CreateFolder validates and creates a relative directory inside the vault.
func (s *Service) CreateFolder(ctx context.Context, rawDir string) (string, error) {
	dirPath, err := domain.NormalizeDirPath(rawDir)
	if err != nil {
		return "", err
	}
	if dirPath == "" {
		return "", fmt.Errorf("%w: empty folder path", domain.ErrInvalidPath)
	}
	if err := s.store.CreateDir(ctx, dirPath); err != nil {
		return "", fmt.Errorf("create folder %q: %w", dirPath, err)
	}
	return dirPath, nil
}

// ResolveWikiLink maps a wiki-link target to an existing vault note path using
// exact path, case-insensitive path, and filename stem matching. When no note
// matches, it returns a normalized candidate path and exists=false.
func (s *Service) ResolveWikiLink(ctx context.Context, target string) (resolvedPath string, exists bool, err error) {
	notes, err := s.store.List(ctx)
	if err != nil {
		return "", false, fmt.Errorf("list notes for link resolution: %w", err)
	}
	return resolveTarget(target, notes)
}

// Search performs case-insensitive substring matching across note title, path,
// and content. Queries beginning with '#' filter by tag.
func (s *Service) Search(ctx context.Context, query string) ([]domain.SearchResult, error) {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return nil, nil
	}
	notes, err := s.store.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list notes for search: %w", err)
	}

	if strings.HasPrefix(trimmed, "#") && !strings.ContainsAny(trimmed, " \t") {
		wantTag := strings.ToLower(strings.TrimPrefix(trimmed, "#"))
		var results []domain.SearchResult
		for _, n := range notes {
			en := enrichNote(n)
			if slices.Contains(en.Tags, wantTag) {
				results = append(results, domain.SearchResult{
					Path:       en.Path,
					Title:      en.Title,
					Snippet:    firstSnippet(en.Content, wantTag),
					Line:       1,
					MatchCount: 1,
				})
			}
		}
		slices.SortFunc(results, func(a, b domain.SearchResult) int {
			return strings.Compare(a.Path, b.Path)
		})
		return results, nil
	}

	needle := strings.ToLower(trimmed)
	var results []domain.SearchResult
	for _, n := range notes {
		en := enrichNote(n)
		count := strings.Count(strings.ToLower(en.Title), needle) +
			strings.Count(strings.ToLower(en.Path), needle) +
			strings.Count(strings.ToLower(en.Content), needle)
		if count == 0 {
			continue
		}
		lineNum, snippet := matchingLine(en.Content, needle)
		if snippet == "" {
			snippet = firstSnippet(en.Content, "")
		}
		results = append(results, domain.SearchResult{
			Path:       en.Path,
			Title:      en.Title,
			Snippet:    snippet,
			Line:       lineNum,
			MatchCount: count,
		})
	}
	slices.SortFunc(results, func(a, b domain.SearchResult) int {
		if c := cmp.Compare(b.MatchCount, a.MatchCount); c != 0 {
			return c
		}
		return strings.Compare(a.Path, b.Path)
	})
	return results, nil
}

// ListTags returns all tags across the vault sorted by descending count then name.
func (s *Service) ListTags(ctx context.Context) ([]domain.TagCount, error) {
	notes, err := s.store.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list notes for tags: %w", err)
	}
	counts := make(map[string]int)
	for _, n := range notes {
		for _, tag := range enrichNote(n).Tags {
			counts[tag]++
		}
	}
	out := make([]domain.TagCount, 0, len(counts))
	for tag, count := range counts {
		out = append(out, domain.TagCount{Tag: tag, Count: count})
	}
	slices.SortFunc(out, func(a, b domain.TagCount) int {
		if c := cmp.Compare(b.Count, a.Count); c != 0 {
			return c
		}
		return strings.Compare(a.Tag, b.Tag)
	})
	return out, nil
}

// Backlinks finds every note whose wiki-links resolve to targetPath.
func (s *Service) Backlinks(ctx context.Context, rawTarget string) ([]domain.Backlink, error) {
	targetPath, err := domain.NormalizeNotePath(rawTarget)
	if err != nil {
		return nil, err
	}
	notes, err := s.store.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list notes for backlinks: %w", err)
	}
	var results []domain.Backlink
	for _, n := range notes {
		en := enrichNote(n)
		if en.Path == targetPath {
			continue
		}
		lines := strings.Split(strings.ReplaceAll(en.Content, "\r\n", "\n"), "\n")
		for _, link := range en.Links {
			resolved, exists, _ := resolveTarget(link.Target, notes)
			if !exists || resolved != targetPath {
				continue
			}
			snippet := ""
			if link.Line >= 1 && link.Line <= len(lines) {
				snippet = strings.TrimSpace(lines[link.Line-1])
			}
			results = append(results, domain.Backlink{
				SourcePath:  en.Path,
				SourceTitle: en.Title,
				Snippet:     snippet,
				Line:        link.Line,
			})
			break
		}
	}
	slices.SortFunc(results, func(a, b domain.Backlink) int {
		return strings.Compare(a.SourcePath, b.SourcePath)
	})
	return results, nil
}

// OutgoingLinks lists unique wiki-links from sourcePath with resolution status.
func (s *Service) OutgoingLinks(ctx context.Context, rawSource string) ([]domain.OutgoingLink, error) {
	sourcePath, err := domain.NormalizeNotePath(rawSource)
	if err != nil {
		return nil, err
	}
	notes, err := s.store.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list notes for outgoing links: %w", err)
	}
	var source *domain.Note
	for i := range notes {
		if notes[i].Path == sourcePath {
			en := enrichNote(notes[i])
			source = &en
			break
		}
	}
	if source == nil {
		return nil, fmt.Errorf("%w: %s", domain.ErrNoteNotFound, sourcePath)
	}
	seen := make(map[string]struct{})
	var out []domain.OutgoingLink
	for _, link := range source.Links {
		resolved, exists, _ := resolveTarget(link.Target, notes)
		key := cmp.Or(resolved, link.Target)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, domain.OutgoingLink{
			Target:       link.Target,
			Alias:        link.Alias,
			ResolvedPath: resolved,
			Exists:       exists,
		})
	}
	return out, nil
}

// BuildGraph builds the vault note link graph with degree counts.
func (s *Service) BuildGraph(ctx context.Context) (domain.VaultGraph, error) {
	notes, err := s.store.List(ctx)
	if err != nil {
		return domain.VaultGraph{}, fmt.Errorf("list notes for graph: %w", err)
	}
	nodesByID := make(map[string]*domain.GraphNode, len(notes))
	for _, n := range notes {
		en := enrichNote(n)
		nodesByID[en.Path] = &domain.GraphNode{
			ID:     en.Path,
			Title:  en.Title,
			Folder: domain.NoteFolder(en.Path),
		}
	}

	edgeSeen := make(map[domain.GraphEdge]struct{})
	var edges []domain.GraphEdge
	for _, n := range notes {
		en := enrichNote(n)
		for _, link := range en.Links {
			resolved, exists, err := resolveTarget(link.Target, notes)
			if err != nil || !exists || resolved == en.Path {
				continue
			}
			edge := domain.GraphEdge{From: en.Path, To: resolved}
			if _, dup := edgeSeen[edge]; dup {
				continue
			}
			edgeSeen[edge] = struct{}{}
			edges = append(edges, edge)
			nodesByID[en.Path].Degree++
			nodesByID[resolved].Degree++
		}
	}

	nodes := make([]domain.GraphNode, 0, len(nodesByID))
	for _, node := range nodesByID {
		nodes = append(nodes, *node)
	}
	slices.SortFunc(nodes, func(a, b domain.GraphNode) int {
		return strings.Compare(a.ID, b.ID)
	})
	slices.SortFunc(edges, func(a, b domain.GraphEdge) int {
		if c := strings.Compare(a.From, b.From); c != 0 {
			return c
		}
		return strings.Compare(a.To, b.To)
	})
	return domain.VaultGraph{Nodes: nodes, Edges: edges}, nil
}

// Manifest produces a sorted VaultManifest suitable for server sync comparison.
func (s *Service) Manifest(ctx context.Context, vaultID string) (domain.VaultManifest, error) {
	if err := domain.ValidateVaultID(vaultID); err != nil {
		return domain.VaultManifest{}, err
	}
	notes, err := s.store.List(ctx)
	if err != nil {
		return domain.VaultManifest{}, fmt.Errorf("list notes for manifest: %w", err)
	}
	entries := make([]domain.ManifestEntry, 0, len(notes))
	for _, n := range notes {
		hash := cmp.Or(n.Hash, domain.ContentHash(n.Content))
		entries = append(entries, domain.ManifestEntry{
			Path:      n.Path,
			Hash:      hash,
			UpdatedAt: n.UpdatedAt,
			Size:      int64(len(n.Content)),
		})
	}
	slices.SortFunc(entries, func(a, b domain.ManifestEntry) int {
		return strings.Compare(a.Path, b.Path)
	})
	return domain.VaultManifest{
		VaultID:     vaultID,
		GeneratedAt: time.Now().UTC(),
		Entries:     entries,
	}, nil
}

func enrichNote(n domain.Note) domain.Note {
	n.Title = cmp.Or(n.Title, domain.ExtractTitle(n.Path, n.Content))
	n.Hash = cmp.Or(n.Hash, domain.ContentHash(n.Content))
	if n.Size == 0 && len(n.Content) > 0 {
		n.Size = int64(len(n.Content))
	}
	n.Tags = domain.ExtractTags(n.Content)
	n.Links = domain.ExtractWikiLinks(n.Content)
	n.Headings = domain.ExtractHeadings(n.Content)
	return n
}

func resolveTarget(target string, notes []domain.Note) (string, bool, error) {
	candidate, err := domain.NormalizeNotePath(target)
	if err != nil {
		return "", false, err
	}
	for _, n := range notes {
		if n.Path == candidate {
			return n.Path, true, nil
		}
	}
	lowerCandidate := strings.ToLower(candidate)
	for _, n := range notes {
		if strings.ToLower(n.Path) == lowerCandidate {
			return n.Path, true, nil
		}
	}
	wantStem := strings.ToLower(domain.NoteStem(candidate))
	var stemMatches []string
	for _, n := range notes {
		if strings.ToLower(domain.NoteStem(n.Path)) == wantStem {
			stemMatches = append(stemMatches, n.Path)
		}
	}
	if len(stemMatches) > 0 {
		slices.Sort(stemMatches)
		return stemMatches[0], true, nil
	}
	return candidate, false, nil
}

func matchingLine(content, needle string) (int, string) {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	for i, line := range lines {
		if strings.Contains(strings.ToLower(line), needle) {
			return i + 1, truncateLine(strings.TrimSpace(line), 96)
		}
	}
	return 1, ""
}

func firstSnippet(content, prefer string) string {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	fallback := ""
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || trimmed == "---" {
			continue
		}
		if prefer != "" && strings.Contains(strings.ToLower(trimmed), prefer) {
			return truncateLine(trimmed, 96)
		}
		if fallback == "" {
			fallback = trimmed
		}
	}
	return truncateLine(fallback, 96)
}

func truncateLine(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}
