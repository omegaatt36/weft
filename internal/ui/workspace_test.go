package ui

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	ws, ui, vs := newTestWorkspace(t)
	ctx := context.Background()
	if err := ws.Initialize(ctx); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	ui.Flush()

	ws.SetViewMode(ViewEdit)
	if !ws.showEditor.Get() || ws.showPreview.Get() || ws.showSplitDivider.Get() {
		t.Fatalf("unexpected edit mode flags")
	}
	ws.SetViewMode(ViewPreview)
	if ws.showEditor.Get() || !ws.showPreview.Get() || ws.showSplitDivider.Get() {
		t.Fatalf("unexpected preview mode flags")
	}
	ws.SetViewMode(ViewSplit)
	if !ws.showEditor.Get() || !ws.showPreview.Get() || !ws.showSplitDivider.Get() {
		t.Fatalf("unexpected split mode flags")
	}
	ws.SetViewMode("graph")
	if ws.viewMode.Get() != ViewSplit {
		t.Fatalf("removed graph mode should be ignored, got %q", ws.viewMode.Get())
	}
	legacyWS, err := NewWorkspace(Params{
		Vault:  vs,
		Config: AppConfig{VaultPath: vs.Root(), ViewMode: "graph"},
	})
	if err != nil {
		t.Fatalf("NewWorkspace legacy graph mode: %v", err)
	}
	if legacyWS.viewMode.Get() != ViewSplit {
		t.Fatalf("legacy graph viewMode = %q, want %q", legacyWS.viewMode.Get(), ViewSplit)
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

func TestOpenVaultButtonClickSwitchesVault(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()

	initialDir := t.TempDir()
	secondDir := t.TempDir()
	emptyDir := t.TempDir()

	initialStore, err := localfs.NewStore(initialDir)
	if err != nil {
		t.Fatal(err)
	}
	initialVault, err := vault.New(initialStore, logger)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := initialVault.SeedIfEmpty(ctx); err != nil {
		t.Fatal(err)
	}

	secondStore, err := localfs.NewStore(secondDir)
	if err != nil {
		t.Fatal(err)
	}
	secondVault, err := vault.New(secondStore, logger)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := secondVault.CreateNote(ctx, "Second.md", "# Second Vault\n"); err != nil {
		t.Fatal(err)
	}

	pickResult := make(chan string, 1)
	pickerStarted := make(chan struct{}, 2)
	releasePicker := make(chan struct{})
	blockPicker := false

	ws, err := NewWorkspace(Params{
		Vault:  initialVault,
		Config: DefaultConfig(initialStore.Root()),
		SwitchVault: func(dir string) (VaultService, SyncService, error) {
			store, err := localfs.NewStore(dir)
			if err != nil {
				return nil, nil, err
			}
			svc, err := vault.New(store, logger)
			if err != nil {
				return nil, nil, err
			}
			return svc, nil, nil
		},
		Host: HostActions{
			PickFolder: func() (string, error) {
				pickerStarted <- struct{}{}
				if blockPicker {
					<-releasePicker
				}
				return <-pickResult, nil
			},
		},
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
	if err := ws.Initialize(ctx); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	ui.Flush()

	btn, ok := ui.Lookup(idBtnOpenVault)
	if !ok {
		t.Fatalf("button %q not found", idBtnOpenVault)
	}
	cx := btn.Bounds.X + btn.Bounds.W/2
	cy := btn.Bounds.Y + btn.Bounds.H/2
	// Click via pointer events to verify the button's OnClick wiring end-to-end.
	waitSwitch := func(wantRoot string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			ui.Flush()
			if ws.CurrentVaultRoot() == wantRoot && !ws.vaultPicking.Load() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for vault root %q, got %q", wantRoot, ws.CurrentVaultRoot())
	}

	// 1. Clicking Open Vault switches to secondDir.
	pickResult <- secondDir
	ui.PointerMove(cx, cy)
	ui.PointerDown(cx, cy)
	ui.PointerUp(cx, cy)
	select {
	case <-pickerStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("clicking Open Vault did not invoke PickFolder")
	}
	waitSwitch(secondStore.Root())
	ui.Flush()

	if got := ws.vaultName.Get(); got != filepath.Base(secondStore.Root()) {
		t.Fatalf("vaultName = %q, want %q", got, filepath.Base(secondStore.Root()))
	}
	if got := ws.activePath.Get(); got != "Second.md" {
		t.Fatalf("activePath = %q, want Second.md", got)
	}

	// 2. Cancelling keeps the current vault intact.
	pickResult <- ""
	if err := ws.SwitchVault(ctx); err != nil {
		t.Fatalf("SwitchVault cancel: %v", err)
	}
	<-pickerStarted
	if ws.CurrentVaultRoot() != secondStore.Root() {
		t.Fatalf("cancel changed vault root to %q", ws.CurrentVaultRoot())
	}
	if ws.activePath.Get() != "Second.md" {
		t.Fatalf("cancel changed activePath to %q", ws.activePath.Get())
	}

	// 3. Re-entrancy guard ignores a second concurrent SwitchVault call.
	blockPicker = true
	firstDone := make(chan error, 1)
	go func() { firstDone <- ws.SwitchVault(ctx) }()
	<-pickerStarted

	if err := ws.SwitchVault(ctx); err != nil {
		t.Fatalf("concurrent SwitchVault returned error: %v", err)
	}
	select {
	case <-pickerStarted:
		t.Fatal("concurrent SwitchVault bypassed re-entrancy guard")
	default:
	}

	pickResult <- ""
	close(releasePicker)
	if err := <-firstDone; err != nil {
		t.Fatalf("first SwitchVault failed: %v", err)
	}
	blockPicker = false

	// 4. Switching to an empty vault clears active note state.
	emptyStore, err := localfs.NewStore(emptyDir)
	if err != nil {
		t.Fatal(err)
	}
	pickResult <- emptyDir
	if err := ws.SwitchVault(ctx); err != nil {
		t.Fatalf("SwitchVault empty: %v", err)
	}
	<-pickerStarted
	waitSwitch(emptyStore.Root())
	ui.Flush()

	if ws.activePath.Get() != "" {
		t.Fatalf("empty vault activePath = %q, want empty", ws.activePath.Get())
	}
	if ws.activeTitle.Get() != "No note open" {
		t.Fatalf("empty vault activeTitle = %q, want %q", ws.activeTitle.Get(), "No note open")
	}
	if ws.editorContent.Get() != "" {
		t.Fatalf("empty vault editorContent = %q, want empty", ws.editorContent.Get())
	}
}
