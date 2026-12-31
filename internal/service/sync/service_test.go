package sync

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/omegaatt36/weft/internal/domain"
)

type fakeLocalVault struct {
	notes map[string]domain.Note
}

func newFakeLocalVault(initial map[string]string) *fakeLocalVault {
	f := &fakeLocalVault{notes: make(map[string]domain.Note, len(initial))}
	for p, c := range initial {
		f.notes[p] = domain.Note{Path: p, Content: c, Hash: domain.ContentHash(c)}
	}
	return f
}

func (f *fakeLocalVault) List(context.Context) ([]domain.Note, error) {
	return slices.Collect(maps.Values(f.notes)), nil
}

func (f *fakeLocalVault) Read(_ context.Context, path string) (domain.Note, error) {
	n, ok := f.notes[path]
	if !ok {
		return domain.Note{}, domain.ErrNoteNotFound
	}
	return n, nil
}

func (f *fakeLocalVault) Write(_ context.Context, path, content string) (domain.Note, error) {
	n := domain.Note{Path: path, Content: content, Hash: domain.ContentHash(content)}
	f.notes[path] = n
	return n, nil
}

func (f *fakeLocalVault) Delete(_ context.Context, path string) error {
	delete(f.notes, path)
	return nil
}

type fakeRemoteClient struct {
	notes         map[string]domain.Note
	conflictOnPut map[string]bool
	backups       []domain.BackupSnapshot
	healthErr     error
}

func newFakeRemoteClient(initial map[string]string) *fakeRemoteClient {
	f := &fakeRemoteClient{
		notes:         make(map[string]domain.Note, len(initial)),
		conflictOnPut: make(map[string]bool),
	}
	for p, c := range initial {
		f.notes[p] = domain.Note{Path: p, Content: c, Hash: domain.ContentHash(c)}
	}
	return f
}

func (f *fakeRemoteClient) Health(context.Context) error { return f.healthErr }

func (f *fakeRemoteClient) Manifest(_ context.Context, vaultID string) (domain.VaultManifest, error) {
	var entries []domain.ManifestEntry
	for _, n := range f.notes {
		entries = append(entries, domain.ManifestEntry{Path: n.Path, Hash: n.Hash, Size: int64(len(n.Content))})
	}
	return domain.VaultManifest{VaultID: vaultID, Entries: entries}, nil
}

func (f *fakeRemoteClient) GetNote(_ context.Context, _, path string) (domain.Note, error) {
	n, ok := f.notes[path]
	if !ok {
		return domain.Note{}, domain.ErrNoteNotFound
	}
	return n, nil
}

func (f *fakeRemoteClient) PutNote(_ context.Context, _, path, content, expectedHash string) (domain.Note, error) {
	if f.conflictOnPut[path] {
		return domain.Note{}, domain.ErrConflict
	}
	if cur, ok := f.notes[path]; ok && expectedHash != "" && cur.Hash != expectedHash {
		return domain.Note{}, domain.ErrConflict
	}
	n := domain.Note{Path: path, Content: content, Hash: domain.ContentHash(content)}
	f.notes[path] = n
	return n, nil
}

func (f *fakeRemoteClient) DeleteNote(_ context.Context, _, path string) error {
	delete(f.notes, path)
	return nil
}

func (f *fakeRemoteClient) CreateBackup(_ context.Context, vaultID, label string) (domain.BackupSnapshot, error) {
	snap := domain.BackupSnapshot{ID: "snap-1", VaultID: vaultID, NoteCount: len(f.notes), Label: label}
	f.backups = append(f.backups, snap)
	return snap, nil
}

func (f *fakeRemoteClient) ListBackups(context.Context, string) ([]domain.BackupSnapshot, error) {
	return slices.Clone(f.backups), nil
}

type fakeStateStore struct {
	state State
}

func (f *fakeStateStore) Load(context.Context) (State, error) {
	cp := f.state
	cp.SyncedHashes = maps.Clone(f.state.SyncedHashes)
	return cp, nil
}

func (f *fakeStateStore) Save(_ context.Context, state State) error {
	state.SyncedHashes = maps.Clone(state.SyncedHashes)
	f.state = state
	return nil
}

func TestSyncAllThreeWayBranches(t *testing.T) {
	fixedTime := time.Date(2026, 12, 31, 4, 0, 0, 0, time.UTC)

	local := newFakeLocalVault(map[string]string{
		"push.md":     "local updated",
		"pull.md":     "base",
		"del-rem.md":  "", // replaced below by deleting
		"del-loc.md":  "base",
		"conflict.md": "local edit",
	})
	delete(local.notes, "del-rem.md")

	remote := newFakeRemoteClient(map[string]string{
		"push.md":     "base",
		"pull.md":     "remote updated",
		"del-rem.md":  "base",
		"conflict.md": "remote edit",
	})

	state := &fakeStateStore{state: State{
		VaultID: "main",
		SyncedHashes: map[string]string{
			"push.md":     domain.ContentHash("base"),
			"pull.md":     domain.ContentHash("base"),
			"del-rem.md":  domain.ContentHash("base"),
			"del-loc.md":  domain.ContentHash("base"),
			"conflict.md": domain.ContentHash("base"),
		},
	}}

	svc, err := New(Params{
		Local:  local,
		Remote: remote,
		State:  state,
		Now:    func() time.Time { return fixedTime },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	var lastProgress float64
	report, err := svc.Sync(context.Background(), "main", func(p float64) { lastProgress = p })
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}

	if report.Pushed != 1 || report.Pulled != 1 || report.DeletedRemote != 1 || report.DeletedLocal != 1 || len(report.Conflicts) != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if lastProgress != 1 {
		t.Fatalf("last progress = %v, want 1", lastProgress)
	}
	if remote.notes["push.md"].Content != "local updated" {
		t.Fatalf("push.md not updated on remote")
	}
	if local.notes["pull.md"].Content != "remote updated" {
		t.Fatalf("pull.md not updated locally")
	}
	if _, ok := remote.notes["del-rem.md"]; ok {
		t.Fatalf("del-rem.md should be deleted remotely")
	}
	if _, ok := local.notes["del-loc.md"]; ok {
		t.Fatalf("del-loc.md should be deleted locally")
	}
	if local.notes["conflict.md"].Content != "local edit" {
		t.Fatalf("local conflict note must be preserved")
	}
	conflictPath := report.Conflicts[0]
	if !strings.HasPrefix(conflictPath, "conflict.conflict-20261231-040000") {
		t.Fatalf("unexpected conflict path: %q", conflictPath)
	}
	if local.notes[conflictPath].Content != "remote edit" {
		t.Fatalf("conflict copy missing remote content")
	}
}

func TestSyncOptimisticLockConflict(t *testing.T) {
	fixedTime := time.Date(2026, 12, 31, 4, 5, 0, 0, time.UTC)
	local := newFakeLocalVault(map[string]string{"a.md": "local v2"})
	remote := newFakeRemoteClient(map[string]string{"a.md": "remote race"})
	remote.conflictOnPut["a.md"] = true
	state := &fakeStateStore{state: State{
		VaultID:      "main",
		SyncedHashes: map[string]string{"a.md": domain.ContentHash("v1")},
	}}

	svc, err := New(Params{Local: local, Remote: remote, State: state, Now: func() time.Time { return fixedTime }})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	report, err := svc.Sync(context.Background(), "main", nil)
	if err != nil {
		t.Fatalf("Sync: %v", err)
	}
	if len(report.Conflicts) != 1 || report.Pushed != 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if local.notes["a.md"].Content != "local v2" {
		t.Fatalf("local file should stay untouched")
	}
}

func TestSyncCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	svc, err := New(Params{
		Local:  newFakeLocalVault(map[string]string{"a.md": "1"}),
		Remote: newFakeRemoteClient(nil),
		State:  &fakeStateStore{},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := svc.Sync(ctx, "main", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("Sync err = %v, want context.Canceled", err)
	}
}
