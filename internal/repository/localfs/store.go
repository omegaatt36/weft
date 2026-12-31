package localfs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/omegaatt36/weft/internal/domain"
)

// Store persists a local Markdown vault as plain files on disk.
type Store struct {
	root string
}

// NewStore ensures root exists and returns a filesystem-backed vault store.
func NewStore(root string) (*Store, error) {
	trimmed := strings.TrimSpace(root)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: vault root is empty", domain.ErrInvalidPath)
	}
	absRoot, err := filepath.Abs(trimmed)
	if err != nil {
		return nil, fmt.Errorf("resolve vault root: %w", err)
	}
	if err := os.MkdirAll(absRoot, 0o755); err != nil {
		return nil, fmt.Errorf("create vault root %q: %w", absRoot, err)
	}
	return &Store{root: absRoot}, nil
}

// Root returns the absolute root path of the vault.
func (s *Store) Root() string {
	return s.root
}

// List walks the vault and reads every non-hidden Markdown file.
func (s *Store) List(ctx context.Context) ([]domain.Note, error) {
	var notes []domain.Note
	err := filepath.WalkDir(s.root, func(fullPath string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if fullPath == s.root {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() || !strings.HasSuffix(strings.ToLower(name), ".md") {
			return nil
		}
		rel, err := filepath.Rel(s.root, fullPath)
		if err != nil {
			return fmt.Errorf("relative path for %q: %w", fullPath, err)
		}
		notePath := filepath.ToSlash(rel)
		data, err := os.ReadFile(fullPath)
		if err != nil {
			return fmt.Errorf("read note %q: %w", notePath, err)
		}
		info, err := d.Info()
		if err != nil {
			return fmt.Errorf("stat note %q: %w", notePath, err)
		}
		content := string(data)
		notes = append(notes, domain.Note{
			Path:      notePath,
			Title:     domain.ExtractTitle(notePath, content),
			Content:   content,
			Hash:      domain.ContentHash(content),
			Size:      int64(len(data)),
			UpdatedAt: info.ModTime().UTC(),
			Tags:      domain.ExtractTags(content),
			Links:     domain.ExtractWikiLinks(content),
			Headings:  domain.ExtractHeadings(content),
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk vault %q: %w", s.root, err)
	}
	slices.SortFunc(notes, func(a, b domain.Note) int {
		return strings.Compare(a.Path, b.Path)
	})
	return notes, nil
}

// ListDirs walks the vault and returns all non-hidden relative subdirectories.
func (s *Store) ListDirs(ctx context.Context) ([]string, error) {
	var dirs []string
	err := filepath.WalkDir(s.root, func(fullPath string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if fullPath == s.root || !d.IsDir() {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		rel, err := filepath.Rel(s.root, fullPath)
		if err != nil {
			return fmt.Errorf("relative dir for %q: %w", fullPath, err)
		}
		dirs = append(dirs, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list vault dirs %q: %w", s.root, err)
	}
	slices.Sort(dirs)
	return dirs, nil
}

// Read loads a single Markdown file from the vault.
func (s *Store) Read(ctx context.Context, notePath string) (domain.Note, error) {
	if err := ctx.Err(); err != nil {
		return domain.Note{}, err
	}
	clean, err := domain.NormalizeNotePath(notePath)
	if err != nil {
		return domain.Note{}, err
	}
	fullPath, err := resolveWithin(s.root, clean)
	if err != nil {
		return domain.Note{}, err
	}
	data, err := os.ReadFile(fullPath)
	if errors.Is(err, fs.ErrNotExist) {
		return domain.Note{}, fmt.Errorf("%w: %s", domain.ErrNoteNotFound, clean)
	}
	if err != nil {
		return domain.Note{}, fmt.Errorf("read file %q: %w", clean, err)
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		return domain.Note{}, fmt.Errorf("stat file %q: %w", clean, err)
	}
	content := string(data)
	return domain.Note{
		Path:      clean,
		Title:     domain.ExtractTitle(clean, content),
		Content:   content,
		Hash:      domain.ContentHash(content),
		Size:      int64(len(data)),
		UpdatedAt: info.ModTime().UTC(),
		Tags:      domain.ExtractTags(content),
		Links:     domain.ExtractWikiLinks(content),
		Headings:  domain.ExtractHeadings(content),
	}, nil
}

// Write atomically saves content to notePath inside the vault.
func (s *Store) Write(ctx context.Context, notePath, content string) (domain.Note, error) {
	if err := ctx.Err(); err != nil {
		return domain.Note{}, err
	}
	clean, err := domain.NormalizeNotePath(notePath)
	if err != nil {
		return domain.Note{}, err
	}
	fullPath, err := resolveWithin(s.root, clean)
	if err != nil {
		return domain.Note{}, err
	}
	if err := writeFileAtomic(fullPath, []byte(content), 0o644); err != nil {
		return domain.Note{}, fmt.Errorf("write file %q: %w", clean, err)
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		return domain.Note{}, fmt.Errorf("stat written file %q: %w", clean, err)
	}
	return domain.Note{
		Path:      clean,
		Title:     domain.ExtractTitle(clean, content),
		Content:   content,
		Hash:      domain.ContentHash(content),
		Size:      int64(len(content)),
		UpdatedAt: info.ModTime().UTC(),
		Tags:      domain.ExtractTags(content),
		Links:     domain.ExtractWikiLinks(content),
		Headings:  domain.ExtractHeadings(content),
	}, nil
}

// Delete removes notePath from the vault.
func (s *Store) Delete(ctx context.Context, notePath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	clean, err := domain.NormalizeNotePath(notePath)
	if err != nil {
		return err
	}
	fullPath, err := resolveWithin(s.root, clean)
	if err != nil {
		return err
	}
	err = os.Remove(fullPath)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s", domain.ErrNoteNotFound, clean)
	}
	if err != nil {
		return fmt.Errorf("delete file %q: %w", clean, err)
	}
	return nil
}

// CreateDir creates a relative directory inside the vault.
func (s *Store) CreateDir(ctx context.Context, dirPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	clean, err := domain.NormalizeDirPath(dirPath)
	if err != nil {
		return err
	}
	if clean == "" {
		return nil
	}
	fullPath, err := resolveWithin(s.root, clean)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(fullPath, 0o755); err != nil {
		return fmt.Errorf("create dir %q: %w", clean, err)
	}
	return nil
}

func resolveWithin(root, relPosix string) (string, error) {
	target := filepath.Join(root, filepath.FromSlash(relPosix))
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return "", fmt.Errorf("%w: %v", domain.ErrInvalidPath, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("%w: path escapes vault root", domain.ErrInvalidPath)
	}
	return target, nil
}

func writeFileAtomic(target string, data []byte, perm fs.FileMode) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".weft-tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return err
	}
	keep = true
	return nil
}
