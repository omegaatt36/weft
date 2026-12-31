package serverfs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/omegaatt36/weft/internal/domain"
)

// Store implements both note storage and snapshot backups on the server filesystem.
type Store struct {
	mu      sync.RWMutex
	dataDir string
}

// NewStore ensures dataDir exists and returns a concurrency-safe server store.
func NewStore(dataDir string) (*Store, error) {
	trimmed := strings.TrimSpace(dataDir)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: server data directory is empty", domain.ErrInvalidConfig)
	}
	absDir, err := filepath.Abs(trimmed)
	if err != nil {
		return nil, fmt.Errorf("resolve server data dir: %w", err)
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return nil, fmt.Errorf("create server data dir %q: %w", absDir, err)
	}
	return &Store{dataDir: absDir}, nil
}

func (s *Store) notesRoot(vaultID string) string {
	return filepath.Join(s.dataDir, "vaults", vaultID, "notes")
}

func (s *Store) backupsRoot(vaultID string) string {
	return filepath.Join(s.dataDir, "vaults", vaultID, "backups")
}

// Manifest returns all note entries currently stored under vaultID.
func (s *Store) Manifest(ctx context.Context, vaultID string) (domain.VaultManifest, error) {
	if err := ctx.Err(); err != nil {
		return domain.VaultManifest{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	root := s.notesRoot(vaultID)
	entries, err := s.scanNotesLocked(ctx, root)
	if err != nil {
		return domain.VaultManifest{}, err
	}
	return domain.VaultManifest{
		VaultID:     vaultID,
		GeneratedAt: time.Now().UTC(),
		Entries:     entries,
	}, nil
}

func (s *Store) scanNotesLocked(ctx context.Context, root string) ([]domain.ManifestEntry, error) {
	rootFS, err := os.OpenRoot(root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("open server vault %q: %w", root, err)
	}
	defer func() { _ = rootFS.Close() }()

	var entries []domain.ManifestEntry
	err = fs.WalkDir(rootFS.FS(), ".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, fs.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == "." || d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			return nil
		}
		data, err := fs.ReadFile(rootFS.FS(), path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		entries = append(entries, domain.ManifestEntry{
			Path:      path,
			Hash:      domain.ContentHash(string(data)),
			UpdatedAt: info.ModTime().UTC(),
			Size:      int64(len(data)),
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan server vault: %w", err)
	}
	slices.SortFunc(entries, func(a, b domain.ManifestEntry) int {
		return strings.Compare(a.Path, b.Path)
	})
	return entries, nil
}

// ReadNote loads a note from vaultID.
func (s *Store) ReadNote(ctx context.Context, vaultID, notePath string) (domain.Note, error) {
	if err := ctx.Err(); err != nil {
		return domain.Note{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	root := s.notesRoot(vaultID)
	fullPath, err := resolveWithin(root, notePath)
	if err != nil {
		return domain.Note{}, err
	}
	data, err := os.ReadFile(fullPath)
	if errors.Is(err, fs.ErrNotExist) {
		return domain.Note{}, fmt.Errorf("%w: %s", domain.ErrNoteNotFound, notePath)
	}
	if err != nil {
		return domain.Note{}, fmt.Errorf("read server note %q: %w", notePath, err)
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		return domain.Note{}, fmt.Errorf("stat server note %q: %w", notePath, err)
	}
	content := string(data)
	return domain.Note{
		Path:      notePath,
		Title:     domain.ExtractTitle(notePath, content),
		Content:   content,
		Hash:      domain.ContentHash(content),
		Size:      int64(len(data)),
		UpdatedAt: info.ModTime().UTC(),
	}, nil
}

// WriteNote stores a note in vaultID. When expectedHash is non-empty, it must
// match the current stored hash or ErrConflict is returned.
func (s *Store) WriteNote(ctx context.Context, vaultID, notePath, content, expectedHash string) (domain.Note, error) {
	if err := ctx.Err(); err != nil {
		return domain.Note{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	root := s.notesRoot(vaultID)
	fullPath, err := resolveWithin(root, notePath)
	if err != nil {
		return domain.Note{}, err
	}
	if expectedHash != "" {
		existing, err := os.ReadFile(fullPath)
		currentHash := ""
		if err == nil {
			currentHash = domain.ContentHash(string(existing))
		} else if !errors.Is(err, fs.ErrNotExist) {
			return domain.Note{}, fmt.Errorf("check existing note hash: %w", err)
		}
		if currentHash != expectedHash {
			return domain.Note{}, fmt.Errorf("%w: note %q hash mismatch", domain.ErrConflict, notePath)
		}
	}

	if err := writeFileAtomic(fullPath, []byte(content), 0o644); err != nil {
		return domain.Note{}, fmt.Errorf("write server note %q: %w", notePath, err)
	}
	info, err := os.Stat(fullPath)
	if err != nil {
		return domain.Note{}, fmt.Errorf("stat server note %q: %w", notePath, err)
	}
	return domain.Note{
		Path:      notePath,
		Title:     domain.ExtractTitle(notePath, content),
		Content:   content,
		Hash:      domain.ContentHash(content),
		Size:      int64(len(content)),
		UpdatedAt: info.ModTime().UTC(),
	}, nil
}

// DeleteNote removes a note from vaultID.
func (s *Store) DeleteNote(ctx context.Context, vaultID, notePath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	root := s.notesRoot(vaultID)
	fullPath, err := resolveWithin(root, notePath)
	if err != nil {
		return err
	}
	err = os.Remove(fullPath)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s", domain.ErrNoteNotFound, notePath)
	}
	if err != nil {
		return fmt.Errorf("delete server note %q: %w", notePath, err)
	}
	return nil
}

// CreateSnapshot copies every Markdown note in vaultID into an immutable snapshot folder.
func (s *Store) CreateSnapshot(ctx context.Context, vaultID, label string) (domain.BackupSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return domain.BackupSnapshot{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UTC()
	shortID, err := randomHex(4)
	if err != nil {
		return domain.BackupSnapshot{}, fmt.Errorf("generate snapshot id: %w", err)
	}
	snapID := now.Format("20060102T150405Z") + "-" + shortID
	notesRoot := s.notesRoot(vaultID)
	snapDir := filepath.Join(s.backupsRoot(vaultID), snapID)
	if err := os.MkdirAll(snapDir, 0o755); err != nil {
		return domain.BackupSnapshot{}, fmt.Errorf("create snapshot dir: %w", err)
	}

	entries, err := s.scanNotesLocked(ctx, notesRoot)
	if err != nil {
		return domain.BackupSnapshot{}, err
	}
	var totalBytes int64
	for _, entry := range entries {
		src, err := resolveWithin(notesRoot, entry.Path)
		if err != nil {
			return domain.BackupSnapshot{}, err
		}
		dst, err := resolveWithin(snapDir, entry.Path)
		if err != nil {
			return domain.BackupSnapshot{}, err
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return domain.BackupSnapshot{}, fmt.Errorf("read note for snapshot %q: %w", entry.Path, err)
		}
		if err := writeFileAtomic(dst, data, 0o644); err != nil {
			return domain.BackupSnapshot{}, fmt.Errorf("copy note into snapshot %q: %w", entry.Path, err)
		}
		totalBytes += int64(len(data))
	}

	snap := domain.BackupSnapshot{
		ID:         snapID,
		VaultID:    vaultID,
		NoteCount:  len(entries),
		TotalBytes: totalBytes,
		CreatedAt:  now,
		Label:      label,
	}
	meta, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return domain.BackupSnapshot{}, fmt.Errorf("encode snapshot metadata: %w", err)
	}
	if err := writeFileAtomic(filepath.Join(snapDir, "snapshot.json"), meta, 0o644); err != nil {
		return domain.BackupSnapshot{}, fmt.Errorf("write snapshot metadata: %w", err)
	}
	return snap, nil
}

// ListSnapshots returns backup snapshot metadata for vaultID newest first.
func (s *Store) ListSnapshots(ctx context.Context, vaultID string) ([]domain.BackupSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	root := s.backupsRoot(vaultID)
	items, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read backups dir: %w", err)
	}

	var snaps []domain.BackupSnapshot
	for _, item := range items {
		if !item.IsDir() {
			continue
		}
		metaPath := filepath.Join(root, item.Name(), "snapshot.json")
		data, err := os.ReadFile(metaPath)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("read snapshot metadata %q: %w", item.Name(), err)
		}
		var snap domain.BackupSnapshot
		if err := json.Unmarshal(data, &snap); err != nil {
			return nil, fmt.Errorf("decode snapshot metadata %q: %w", item.Name(), err)
		}
		snaps = append(snaps, snap)
	}
	slices.SortFunc(snaps, func(a, b domain.BackupSnapshot) int {
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(b.ID, a.ID)
	})
	return snaps, nil
}

func resolveWithin(root, relPosix string) (string, error) {
	target := filepath.Join(root, filepath.FromSlash(relPosix))
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return "", fmt.Errorf("%w: %w", domain.ErrInvalidPath, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("%w: path escapes root", domain.ErrInvalidPath)
	}
	return target, nil
}

func writeFileAtomic(target string, data []byte, perm fs.FileMode) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".weft-srv-*")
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

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
