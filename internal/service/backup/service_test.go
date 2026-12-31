package backup

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/omegaatt36/weft/internal/domain"
)

type fakeVaultStore struct {
	notes map[string]domain.Note
}

func newFakeVaultStore() *fakeVaultStore {
	return &fakeVaultStore{notes: make(map[string]domain.Note)}
}

func (f *fakeVaultStore) Manifest(_ context.Context, vaultID string) (domain.VaultManifest, error) {
	var entries []domain.ManifestEntry
	for _, n := range f.notes {
		entries = append(entries, domain.ManifestEntry{Path: n.Path, Hash: n.Hash, Size: n.Size})
	}
	return domain.VaultManifest{VaultID: vaultID, Entries: entries}, nil
}

func (f *fakeVaultStore) ReadNote(_ context.Context, _, path string) (domain.Note, error) {
	n, ok := f.notes[path]
	if !ok {
		return domain.Note{}, domain.ErrNoteNotFound
	}
	return n, nil
}

func (f *fakeVaultStore) WriteNote(_ context.Context, _, path, content, expectedHash string) (domain.Note, error) {
	if cur, ok := f.notes[path]; ok && expectedHash != "" && cur.Hash != expectedHash {
		return domain.Note{}, domain.ErrConflict
	}
	n := domain.Note{Path: path, Content: content, Hash: domain.ContentHash(content), Size: int64(len(content))}
	f.notes[path] = n
	return n, nil
}

func (f *fakeVaultStore) DeleteNote(_ context.Context, _, path string) error {
	delete(f.notes, path)
	return nil
}

type fakeSnapshotStore struct {
	snaps []domain.BackupSnapshot
}

func (f *fakeSnapshotStore) CreateSnapshot(_ context.Context, vaultID, label string) (domain.BackupSnapshot, error) {
	s := domain.BackupSnapshot{ID: "snap-1", VaultID: vaultID, Label: label, CreatedAt: time.Now().UTC()}
	f.snaps = append(f.snaps, s)
	return s, nil
}

func (f *fakeSnapshotStore) ListSnapshots(context.Context, string) ([]domain.BackupSnapshot, error) {
	return f.snaps, nil
}

func TestBackupServiceValidationAndFlow(t *testing.T) {
	svc, err := New(Params{Vaults: newFakeVaultStore(), Snapshots: &fakeSnapshotStore{}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()

	if _, err := svc.Manifest(ctx, "../bad"); !errors.Is(err, domain.ErrInvalidVaultID) {
		t.Fatalf("Manifest invalid vault err = %v, want ErrInvalidVaultID", err)
	}
	if _, err := svc.PutNote(ctx, "main", "../evil.md", "x", ""); !errors.Is(err, domain.ErrInvalidPath) {
		t.Fatalf("PutNote invalid path err = %v, want ErrInvalidPath", err)
	}

	note, err := svc.PutNote(ctx, "main", "Welcome", "# Hello\n", "")
	if err != nil {
		t.Fatalf("PutNote: %v", err)
	}
	if note.Path != "Welcome.md" {
		t.Fatalf("note.Path = %q, want Welcome.md", note.Path)
	}
	snap, err := svc.CreateBackup(ctx, "main", "  daily  ")
	if err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}
	if snap.Label != "daily" {
		t.Fatalf("snap.Label = %q, want daily", snap.Label)
	}
	list, err := svc.ListBackups(ctx, "main")
	if err != nil || len(list) != 1 {
		t.Fatalf("ListBackups = (%+v, %v)", list, err)
	}
}
