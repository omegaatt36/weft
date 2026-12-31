package localfs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/omegaatt36/weft/internal/domain"
	syncsvc "github.com/omegaatt36/weft/internal/service/sync"
)

func TestStoreCRUDAndHiddenExclusion(t *testing.T) {
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	ctx := context.Background()

	if err := store.CreateDir(ctx, "Projects/2026"); err != nil {
		t.Fatalf("CreateDir: %v", err)
	}
	written, err := store.Write(ctx, "Projects/2026/Plan.md", "# Plan\nHello #go\n")
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if written.Title != "Plan" || !slices.Equal(written.Tags, []string{"go"}) {
		t.Fatalf("unexpected written note: %+v", written)
	}

	hiddenDir := filepath.Join(root, ".weft")
	if err := os.MkdirAll(hiddenDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hiddenDir, "ignored.md"), []byte("# Hidden"), 0o600); err != nil {
		t.Fatal(err)
	}

	notes, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(notes) != 1 || notes[0].Path != "Projects/2026/Plan.md" {
		t.Fatalf("List = %+v, want only Plan.md", notes)
	}

	dirs, err := store.ListDirs(ctx)
	if err != nil {
		t.Fatalf("ListDirs: %v", err)
	}
	if !slices.Equal(dirs, []string{"Projects", "Projects/2026"}) {
		t.Fatalf("ListDirs = %v", dirs)
	}

	if _, err := store.Read(ctx, "../escape.md"); !errors.Is(err, domain.ErrInvalidPath) {
		t.Fatalf("Read traversal err = %v, want ErrInvalidPath", err)
	}
	if err := store.Delete(ctx, "Projects/2026/Plan.md"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := store.Read(ctx, "Projects/2026/Plan.md"); !errors.Is(err, domain.ErrNoteNotFound) {
		t.Fatalf("Read deleted err = %v, want ErrNoteNotFound", err)
	}
}

func TestSyncStateStoreRoundTrip(t *testing.T) {
	store := NewSyncStateStore(t.TempDir())
	ctx := context.Background()

	empty, err := store.Load(ctx)
	if err != nil {
		t.Fatalf("Load empty: %v", err)
	}
	if empty.SyncedHashes == nil || len(empty.SyncedHashes) != 0 {
		t.Fatalf("expected empty map, got %+v", empty)
	}

	want := syncsvc.State{
		VaultID:      "personal",
		SyncedHashes: map[string]string{"Welcome.md": "abc123"},
	}
	if err := store.Save(ctx, want); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := store.Load(ctx)
	if err != nil {
		t.Fatalf("Load saved: %v", err)
	}
	if got.VaultID != want.VaultID || got.SyncedHashes["Welcome.md"] != "abc123" {
		t.Fatalf("Load = %+v, want %+v", got, want)
	}
}
