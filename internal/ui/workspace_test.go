package ui

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/omegaatt36/weft/internal/domain"
	"github.com/omegaatt36/weft/internal/repository/localfs"
	"github.com/omegaatt36/weft/internal/service/vault"
)

func newTestWorkspace(t *testing.T) (*Workspace, *fluidui.UI, *vault.Service) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	store, err := localfs.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	vs, err := vault.New(store, logger)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vs.SeedIfEmpty(context.Background()); err != nil {
		t.Fatal(err)
	}
	ws, err := NewWorkspace(Params{
		Vault:  vs,
		Config: DefaultConfig(store.Root()),
		Logger: logger,
	})
	if err != nil {
		t.Fatal(err)
	}
	ui := fluidui.NewUI()
	if err := ui.AddTree(ws.Element()); err != nil {
		t.Fatalf("AddTree: %v", err)
	}
	if err := ui.Layout(fluidui.Rect{W: 1280, H: 800}); err != nil {
		t.Fatalf("Layout: %v", err)
	}
	ws.AttachUI(ui)
	ui.Flush()
	return ws, ui, vs
}

func TestWorkspaceMountEditSaveAndWikiLinks(t *testing.T) {
	ws, ui, _ := newTestWorkspace(t)
	ctx := context.Background()

	if err := ws.Initialize(ctx); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	ui.Flush()

	if ws.activePath.Get() != "Welcome.md" {
		t.Fatalf("initial activePath = %q, want Welcome.md", ws.activePath.Get())
	}
	if got := ws.markdownView.Text(); !strings.Contains(got, "#wikilink/") {
		t.Fatalf("preview should contain rewritten wikilink hrefs: %q", got)
	}
	if strings.Contains(ws.markdownView.Text(), "title: Welcome to Weft") {
		t.Fatalf("preview should strip frontmatter")
	}

	ws.OnEditorChange("# Updated\n\nLive preview check [[Roadmap]]\n")
	if !ws.isDirty.Get() {
		t.Fatalf("expected dirty state after edit")
	}
	if !strings.Contains(ws.markdownView.Text(), "[Roadmap](#wikilink/Roadmap)") {
		t.Fatalf("preview did not update live: %q", ws.markdownView.Text())
	}

	ws.editorContent.Set("# Updated\n\nLive preview check [[Roadmap]]\n")
	if err := ws.SaveCurrent(ctx); err != nil {
		t.Fatalf("SaveCurrent: %v", err)
	}
	ui.Flush()
	if ws.isDirty.Get() {
		t.Fatalf("expected clean state after save")
	}

	if err := ws.FollowWikiLink(ctx, "Roadmap"); err != nil {
		t.Fatalf("FollowWikiLink(Roadmap): %v", err)
	}
	ui.Flush()
	if ws.activePath.Get() != "Roadmap.md" {
		t.Fatalf("FollowWikiLink should create and open Roadmap.md, got %q", ws.activePath.Get())
	}
}

func TestWorkspaceViewModesSearchAndCommandPalette(t *testing.T) {
	ws, ui, _ := newTestWorkspace(t)
	ctx := context.Background()
	if err := ws.Initialize(ctx); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	ui.Flush()

	ws.SetViewMode(ViewEdit)
	if !ws.showEditor.Get() || ws.showPreview.Get() || ws.centerPage.Get() != pageEditor {
		t.Fatalf("unexpected edit mode flags")
	}
	ws.SetViewMode(ViewPreview)
	if ws.showEditor.Get() || !ws.showPreview.Get() {
		t.Fatalf("unexpected preview mode flags")
	}
	ws.SetViewMode(ViewGraph)
	if ws.centerPage.Get() != pageGraph {
		t.Fatalf("expected graph page")
	}
	if ws.forceGraph.State().Nodes < 3 || ws.forceGraph.State().Edges < 2 {
		t.Fatalf("unexpected force graph state: %+v", ws.forceGraph.State())
	}

	if err := ws.RunSearch(ctx, "#sync"); err != nil {
		t.Fatalf("RunSearch: %v", err)
	}
	if hits := ws.searchResults.Get(); len(hits) != 1 || hits[0].Path != "Architecture/Client-Server Sync.md" {
		t.Fatalf("unexpected search hits: %+v", hits)
	}

	ws.OpenCommandPalette()
	ui.Flush()
	if !ws.cmdOpen.Get() {
		t.Fatalf("command palette should be open")
	}
	state, err := ui.CommandState(idCommandPalette)
	if err != nil {
		t.Fatalf("CommandState: %v", err)
	}
	if len(state.VisibleIDs) < 5 {
		t.Fatalf("expected note + command items in palette, got %v", state.VisibleIDs)
	}
}

func TestBuildTreeNodesInvariants(t *testing.T) {
	notes := []domain.NoteSummary{
		{Path: "A/B/Note.md", Title: "Note", Folder: "A/B"},
		{Path: "Root.md", Title: "Root"},
	}
	nodes, expanded := buildTreeNodes(notes, []string{"Empty/Child"}, "")
	ids := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		if n.ID == "" || ids[n.ID] {
			t.Fatalf("invalid or duplicate tree node id %q", n.ID)
		}
		ids[n.ID] = true
		if n.Parent != "" && !ids[n.Parent] {
			t.Fatalf("parent %q must precede child %q", n.Parent, n.ID)
		}
	}
	if len(expanded) == 0 {
		t.Fatalf("expected directories to be expanded")
	}
}
