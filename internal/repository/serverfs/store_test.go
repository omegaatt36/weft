package serverfs

import (
	"context"
	"errors"
	"testing"

	"github.com/omegaatt36/weft/internal/domain"
)

func TestStoreOptimisticLockAndSnapshots(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	ctx := context.Background()

	n1, err := store.WriteNote(ctx, "main", "Welcome.md", "v1", "")
	if err != nil {
		t.Fatalf("WriteNote v1: %v", err)
	}
	if _, err := store.WriteNote(ctx, "main", "Welcome.md", "v2-bad", "wrong-hash"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("WriteNote stale hash err = %v, want ErrConflict", err)
	}
	n2, err := store.WriteNote(ctx, "main", "Welcome.md", "v2", n1.Hash)
	if err != nil {
		t.Fatalf("WriteNote v2: %v", err)
	}
	if n2.Content != "v2" {
		t.Fatalf("unexpected content: %q", n2.Content)
	}

	snap1, err := store.CreateSnapshot(ctx, "main", "first")
	if err != nil {
		t.Fatalf("CreateSnapshot 1: %v", err)
	}
	if snap1.NoteCount != 1 || snap1.TotalBytes != 2 {
		t.Fatalf("unexpected snap1: %+v", snap1)
	}

	_, err = store.WriteNote(ctx, "main", "Second.md", "hello", "")
	if err != nil {
		t.Fatalf("WriteNote second: %v", err)
	}
	snap2, err := store.CreateSnapshot(ctx, "main", "second")
	if err != nil {
		t.Fatalf("CreateSnapshot 2: %v", err)
	}
	snaps, err := store.ListSnapshots(ctx, "main")
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	if len(snaps) != 2 || snaps[0].ID != snap2.ID || snaps[1].ID != snap1.ID {
		t.Fatalf("ListSnapshots order unexpected: %+v", snaps)
	}
}
