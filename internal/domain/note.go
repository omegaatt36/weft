package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode"
)

// Note represents a single Markdown document inside a vault.
type Note struct {
	Path      string
	Title     string
	Content   string
	Hash      string
	Size      int64
	UpdatedAt time.Time
	Tags      []string
	Links     []WikiLink
	Headings  []Heading
}

// NoteSummary holds lightweight metadata for listing and navigation.
type NoteSummary struct {
	Path      string
	Title     string
	Folder    string
	Hash      string
	Size      int64
	UpdatedAt time.Time
	Tags      []string
}

// Heading represents an ATX Markdown heading extracted from a note.
type Heading struct {
	Level int
	Text  string
	Line  int
}

// WikiLink represents an Obsidian-style [[Target#Section|Alias]] link.
type WikiLink struct {
	Target  string
	Section string
	Alias   string
	Raw     string
	Line    int
}

// Backlink describes another note referencing the active note.
type Backlink struct {
	SourcePath  string
	SourceTitle string
	Snippet     string
	Line        int
}

// OutgoingLink describes a wiki-link leaving a note and whether it resolves.
type OutgoingLink struct {
	Target       string
	Alias        string
	ResolvedPath string
	Exists       bool
}

// SearchResult represents a note hit returned by vault search.
type SearchResult struct {
	Path       string
	Title      string
	Snippet    string
	Line       int
	MatchCount int
}

// TagCount reports how many notes carry a given tag.
type TagCount struct {
	Tag   string
	Count int
}

// GraphNode represents a note in the vault link graph.
type GraphNode struct {
	ID         string
	Title      string
	Folder     string
	Degree     int
	Unresolved bool
}

// GraphEdge represents a directed wiki-link between two notes.
type GraphEdge struct {
	From string
	To   string
}

// VaultGraph is the note connectivity graph for a vault.
type VaultGraph struct {
	Nodes []GraphNode
	Edges []GraphEdge
}

// ManifestEntry summarizes a note for client/server delta synchronization.
type ManifestEntry struct {
	Path      string
	Hash      string
	UpdatedAt time.Time
	Size      int64
}

// VaultManifest lists the server or client state of every note in a vault.
type VaultManifest struct {
	VaultID     string
	GeneratedAt time.Time
	Entries     []ManifestEntry
}

// SyncConfig configures the optional remote sync and backup server.
type SyncConfig struct {
	ServerURL string `json:"server_url"`
	VaultID   string `json:"vault_id"`
	Token     string `json:"token,omitempty"`
	AutoSync  bool   `json:"auto_sync"`
}

// SyncReport summarizes the outcome of a 3-way vault synchronization.
type SyncReport struct {
	Pushed        int
	Pulled        int
	DeletedLocal  int
	DeletedRemote int
	Conflicts     []string
	SyncedAt      time.Time
}

// BackupSnapshot describes a point-in-time server backup archive.
type BackupSnapshot struct {
	ID         string
	VaultID    string
	NoteCount  int
	TotalBytes int64
	CreatedAt  time.Time
	Label      string
}

// NormalizeNotePath validates and converts raw into a clean POSIX-style relative
// Markdown path ending in ".md". Hidden segments (starting with ".") and traversal
// segments are rejected.
func NormalizeNotePath(raw string) (string, error) {
	cleaned, err := normalizeRelativePath(raw, false)
	if err != nil {
		return "", err
	}
	if !strings.HasSuffix(strings.ToLower(cleaned), ".md") {
		cleaned += ".md"
	}
	return cleaned, nil
}

// NormalizeDirPath validates and converts raw into a clean POSIX-style relative
// folder path. An empty string represents the vault root.
func NormalizeDirPath(raw string) (string, error) {
	return normalizeRelativePath(raw, true)
}

func normalizeRelativePath(raw string, allowEmpty bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		if allowEmpty {
			return "", nil
		}
		return "", fmt.Errorf("%w: empty path", ErrInvalidPath)
	}
	for _, r := range trimmed {
		if r == 0 || unicode.IsControl(r) {
			return "", fmt.Errorf("%w: control character in path", ErrInvalidPath)
		}
	}

	slashed := strings.ReplaceAll(trimmed, "\\", "/")
	if strings.HasPrefix(slashed, "/") {
		return "", fmt.Errorf("%w: absolute path not allowed", ErrInvalidPath)
	}
	if len(slashed) >= 2 && slashed[1] == ':' && unicode.IsLetter(rune(slashed[0])) {
		return "", fmt.Errorf("%w: drive-prefixed path not allowed", ErrInvalidPath)
	}

	cleaned := path.Clean(slashed)
	if cleaned == "." {
		if allowEmpty {
			return "", nil
		}
		return "", fmt.Errorf("%w: empty path", ErrInvalidPath)
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("%w: path escapes vault root", ErrInvalidPath)
	}
	for seg := range strings.SplitSeq(cleaned, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return "", fmt.Errorf("%w: forbidden segment %q", ErrInvalidPath, seg)
		}
	}
	return cleaned, nil
}

// ValidateVaultID checks that id contains only ASCII letters, digits, hyphens,
// or underscores and is between 1 and 64 characters long.
func ValidateVaultID(id string) error {
	if len(id) == 0 || len(id) > 64 {
		return fmt.Errorf("%w: length must be 1..64", ErrInvalidVaultID)
	}
	for _, r := range id {
		isAlphaNum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !isAlphaNum && r != '-' && r != '_' {
			return fmt.Errorf("%w: disallowed character %q", ErrInvalidVaultID, r)
		}
	}
	return nil
}

// ContentHash returns the lowercase SHA-256 hex digest of content.
func ContentHash(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// NoteFolder returns the POSIX directory containing notePath, or "" at vault root.
func NoteFolder(notePath string) string {
	dir := path.Dir(notePath)
	if dir == "." {
		return ""
	}
	return dir
}

// NoteStem returns the filename without its ".md" extension.
func NoteStem(notePath string) string {
	base := path.Base(notePath)
	if len(base) >= 3 && strings.EqualFold(base[len(base)-3:], ".md") {
		return base[:len(base)-3]
	}
	return base
}
