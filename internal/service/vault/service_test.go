package vault

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/omegaatt36/weft/internal/domain"
)

type fakeNoteStore struct {
	notes map[string]domain.Note
	dirs  map[string]struct{}
	root  string
}

func newFakeNoteStore() *fakeNoteStore {
	return &fakeNoteStore{
		notes: make(map[string]domain.Note),
		dirs:  make(map[string]struct{}),
		root:  "/fake-vault",
	}
}

func (f *fakeNoteStore) Root() string { return f.root }

func (f *fakeNoteStore) List(context.Context) ([]domain.Note, error) {
	out := make([]domain.Note, 0, len(f.notes))
	for _, n := range f.notes {
		out = append(out, n)
	}
	return out, nil
}

func (f *fakeNoteStore) ListDirs(context.Context) ([]string, error) {
	out := slices.Collect(maps.Keys(f.dirs))
	slices.Sort(out)
	return out, nil
}

func (f *fakeNoteStore) Read(_ context.Context, path string) (domain.Note, error) {
	n, ok := f.notes[path]
	if !ok {
		return domain.Note{}, domain.ErrNoteNotFound
	}
	return n, nil
}

func (f *fakeNoteStore) Write(_ context.Context, path, content string) (domain.Note, error) {
	n := domain.Note{
		Path:      path,
		Content:   content,
		Hash:      domain.ContentHash(content),
		Size:      int64(len(content)),
		UpdatedAt: time.Unix(1700000000, 0).UTC(),
	}
	f.notes[path] = n
	if dir := domain.NoteFolder(path); dir != "" {
		f.dirs[dir] = struct{}{}
	}
	return n, nil
}

func (f *fakeNoteStore) Delete(_ context.Context, path string) error {
	if _, ok := f.notes[path]; !ok {
		return domain.ErrNoteNotFound
	}
	delete(f.notes, path)
	return nil
}

func (f *fakeNoteStore) CreateDir(_ context.Context, dirPath string) error {
	f.dirs[dirPath] = struct{}{}
	return nil
}

func TestVaultServiceSeedAndIdempotency(t *testing.T) {
	store := newFakeNoteStore()
	svc, err := New(store, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	ctx := context.Background()
	seeded, err := svc.SeedIfEmpty(ctx)
	if err != nil || !seeded {
		t.Fatalf("SeedIfEmpty() = (%v, %v), want (true, nil)", seeded, err)
	}
	notes, err := svc.ListNotes(ctx)
	if err != nil {
		t.Fatalf("ListNotes: %v", err)
	}
	if len(notes) != 3 {
		t.Fatalf("len(notes) = %d, want 3", len(notes))
	}

	seededAgain, err := svc.SeedIfEmpty(ctx)
	if err != nil || seededAgain {
		t.Fatalf("second SeedIfEmpty() = (%v, %v), want (false, nil)", seededAgain, err)
	}
}

func TestVaultServiceCRUDAndRename(t *testing.T) {
	svc, err := New(newFakeNoteStore(), nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()

	note, err := svc.CreateNote(ctx, "Ideas/First Note", "")
	if err != nil {
		t.Fatalf("CreateNote: %v", err)
	}
	if note.Path != "Ideas/First Note.md" || note.Title != "First Note" {
		t.Fatalf("unexpected note: %+v", note)
	}

	if _, err := svc.CreateNote(ctx, "Ideas/First Note", "dup"); !errors.Is(err, domain.ErrNoteAlreadyExists) {
		t.Fatalf("duplicate CreateNote err = %v, want ErrNoteAlreadyExists", err)
	}

	saved, err := svc.SaveNote(ctx, note.Path, "# Updated Title\n\nBody #alpha\n")
	if err != nil {
		t.Fatalf("SaveNote: %v", err)
	}
	if saved.Title != "Updated Title" || !slices.Equal(saved.Tags, []string{"alpha"}) {
		t.Fatalf("unexpected saved note: %+v", saved)
	}

	renamed, err := svc.RenameNote(ctx, note.Path, "Archive/Renamed")
	if err != nil {
		t.Fatalf("RenameNote: %v", err)
	}
	if renamed.Path != "Archive/Renamed.md" {
		t.Fatalf("renamed path = %q", renamed.Path)
	}
	if _, err := svc.OpenNote(ctx, note.Path); !errors.Is(err, domain.ErrNoteNotFound) {
		t.Fatalf("old path should not exist, err = %v", err)
	}
	if err := svc.DeleteNote(ctx, renamed.Path); err != nil {
		t.Fatalf("DeleteNote: %v", err)
	}
}

func TestVaultServiceLinksBacklinksSearchTagsAndGraph(t *testing.T) {
	svc, err := New(newFakeNoteStore(), nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx := context.Background()

	_, _ = svc.CreateNote(ctx, "Hub.md", "# Hub\nLinks to [[Sub/Target|T]] and [[Missing]]. #index #go\n")
	_, _ = svc.CreateNote(ctx, "Sub/Target.md", "# Target\nBack to [[hub]]. #go\n")

	resolved, exists, err := svc.ResolveWikiLink(ctx, "Target")
	if err != nil || !exists || resolved != "Sub/Target.md" {
		t.Fatalf("ResolveWikiLink(Target) = (%q, %v, %v)", resolved, exists, err)
	}
	missing, exists, err := svc.ResolveWikiLink(ctx, "Missing")
	if err != nil || exists || missing != "Missing.md" {
		t.Fatalf("ResolveWikiLink(Missing) = (%q, %v, %v)", missing, exists, err)
	}

	backlinks, err := svc.Backlinks(ctx, "Sub/Target.md")
	if err != nil || len(backlinks) != 1 || backlinks[0].SourcePath != "Hub.md" {
		t.Fatalf("Backlinks = %+v, err=%v", backlinks, err)
	}

	outgoing, err := svc.OutgoingLinks(ctx, "Hub.md")
	if err != nil || len(outgoing) != 2 {
		t.Fatalf("OutgoingLinks = %+v, err=%v", outgoing, err)
	}

	tags, err := svc.ListTags(ctx)
	if err != nil || len(tags) != 2 || tags[0].Tag != "go" || tags[0].Count != 2 {
		t.Fatalf("ListTags = %+v, err=%v", tags, err)
	}

	tagHits, err := svc.Search(ctx, "#index")
	if err != nil || len(tagHits) != 1 || tagHits[0].Path != "Hub.md" {
		t.Fatalf("Search(#index) = %+v, err=%v", tagHits, err)
	}

	textHits, err := svc.Search(ctx, "target")
	if err != nil || len(textHits) != 2 {
		t.Fatalf("Search(target) = %+v, err=%v", textHits, err)
	}

	graph, err := svc.BuildGraph(ctx)
	if err != nil {
		t.Fatalf("BuildGraph: %v", err)
	}
	if len(graph.Nodes) != 2 || len(graph.Edges) != 2 {
		t.Fatalf("unexpected graph: %+v", graph)
	}
	for _, node := range graph.Nodes {
		if node.Degree != 2 {
			t.Fatalf("node %q degree = %d, want 2", node.ID, node.Degree)
		}
	}
}
