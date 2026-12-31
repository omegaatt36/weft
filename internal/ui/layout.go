package ui

import (
	"context"
	"fmt"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/omegaatt36/weft/internal/domain"
)

// Element constructs the full Obsidian-like 3-pane FluidUI layout tree.
func (ws *Workspace) Element() fluidui.Element {
	leftPane := ws.buildLeftPane()
	centerPane := ws.buildCenterPane()
	rightPane := ws.buildRightPane()

	mainSplit := fluidui.NewResizable(fluidui.ResizableProps{
		Options: fluidui.ResizableOptions{
			WithHandle: true,
			Panels: map[string]fluidui.ResizablePanelOptions{
				idLeftPane: {
					Size:          22,
					MinSize:       14,
					MaxSize:       40,
					Collapsible:   true,
					CollapsedSize: 0,
				},
				idCenterPane: {
					Size:    56,
					MinSize: 30,
					MaxSize: 100,
				},
				idRightPane: {
					Size:          22,
					MinSize:       14,
					MaxSize:       40,
					Collapsible:   true,
					CollapsedSize: 0,
				},
			},
		},
	}, leftPane, centerPane, rightPane).ID(idMainSplit).Grow(1).Fill()

	statusBar := ws.buildStatusBar()
	toaster := fluidui.NewToaster(fluidui.ToasterOptions{MaxVisible: 4}).ID(idToaster).Into(&ws.toaster)

	children := []fluidui.Element{mainSplit, statusBar}
	children = append(children, ws.buildDialogs()...)
	children = append(children, toaster)

	return fluidui.FlexColumn(children...).ID(idRoot).Fill()
}

func (ws *Workspace) buildLeftPane() fluidui.Element {
	header := fluidui.FlexRow(
		fluidui.Text("").BindText(ws.vaultName).Weight(600).FontSize(13).Truncate().Grow(1),
		fluidui.NewButton("New Note", fluidui.ButtonProps{
			IconOnly: true,
			Variant:  fluidui.Ghost,
			Icons:    fluidui.IconSlots{Leading: lucide.FilePlus},
			OnClick:  func() { ws.newNoteOpen.Set(true) },
		}).ID(idBtnNewNote),
		fluidui.NewButton("New Folder", fluidui.ButtonProps{
			IconOnly: true,
			Variant:  fluidui.Ghost,
			Icons:    fluidui.IconSlots{Leading: lucide.FolderPlus},
			OnClick:  func() { ws.newFolderOpen.Set(true) },
		}).ID(idBtnNewFolder),
		fluidui.NewButton("Open Vault Folder", fluidui.ButtonProps{
			IconOnly: true,
			Variant:  fluidui.Ghost,
			Icons:    fluidui.IconSlots{Leading: lucide.FolderOpen},
		}).ID(idBtnOpenVault).Do(func() error { return ws.SwitchVault(context.Background()) }),
		fluidui.NewButton("Sync & Backup Settings", fluidui.ButtonProps{
			IconOnly: true,
			Variant:  fluidui.Ghost,
			Icons:    fluidui.IconSlots{Leading: lucide.Settings},
			OnClick:  func() { ws.settingsOpen.Set(true) },
		}).ID(idBtnSettings),
	).Gap(2).Padding(8, 8, 4, 10).Align(fluidui.AlignCenter).NoShrink()

	filesTab := fluidui.FlexColumn(
		fluidui.Input().ID(idFilterInput).Placeholder("Filter files...").BindValue(ws.filterQuery).
			OnChange(func(string) { ws.refreshTreeOnUI() }).Fluid().NoShrink(),
		fluidui.NewTreeView(fluidui.TreeViewOptions{
			Guides:    true,
			RowHeight: 28,
			TextSize:  13,
			OnSelect: func(id string) {
				if id == "" || strings.HasPrefix(id, "dir:") {
					return
				}
				go func() {
					if err := ws.OpenNote(context.Background(), id); err != nil {
						ws.toast("Open failed", userFacingError(err), fluidui.Destructive)
					}
				}()
			},
		}).ID(idTreeView).Into(&ws.treeView).Grow(1).Fill(),
	).Gap(6).Padding(6).Grow(1).Fill()

	searchTab := fluidui.FlexColumn(
		fluidui.Input().ID(idSearchInput).Placeholder("Search notes or #tag...").BindValue(ws.searchQuery).
			OnChange(func(q string) {
				go func() {
					if err := ws.RunSearch(context.Background(), q); err != nil {
						ws.toast("Search failed", userFacingError(err), fluidui.Destructive)
					}
				}()
			}).Fluid().NoShrink(),
		fluidui.List(ws.searchResults, func(res domain.SearchResult) fluidui.Element {
			return fluidui.FlexColumn(
				fluidui.Text(res.Title).Weight(600).FontSize(12).Truncate(),
				fluidui.Text(res.Snippet).FontSize(11).Muted().Truncate(),
			).Gap(2).Padding(2, 0)
		}).Key(func(r domain.SearchResult) string { return r.Path }).
			OnRow(func(r domain.SearchResult) error { return ws.OpenNote(context.Background(), r.Path) }).
			ID(idSearchList).Grow(1).Fill(),
	).Gap(6).Padding(6).Grow(1).Fill()

	tagsTab := fluidui.FlexColumn(
		fluidui.List(ws.tagCounts, func(tc domain.TagCount) fluidui.Element {
			return fluidui.FlexRow(
				fluidui.Text("#"+tc.Tag).FontSize(12).Truncate().Grow(1),
				fluidui.NewBadge(fmt.Sprintf("%d", tc.Count), fluidui.Secondary),
			).Gap(6).Align(fluidui.AlignCenter).Padding(2, 0)
		}).Key(func(tc domain.TagCount) string { return tc.Tag }).
			OnRow(func(tc domain.TagCount) error {
				query := "#" + tc.Tag
				ws.searchQuery.Set(query)
				return ws.RunSearch(context.Background(), query)
			}).ID(idTagsList).Grow(1).Fill(),
	).Gap(6).Padding(6).Grow(1).Fill()

	tabs := fluidui.Tabs().ID(idLeftTabs).
		Tab("files", "Files", filesTab).
		Tab("search", "Search", searchTab).
		Tab("tags", "Tags", tagsTab).
		Grow(1).Fill()

	return fluidui.FlexColumn(header, tabs).
		ID(idLeftPane).
		Background(fluidui.Solid(fluidui.ColorSidebar)).
		ClipContent().
		Fill()
}

func (ws *Workspace) buildCenterPane() fluidui.Element {
	toolbar := fluidui.FlexRow(
		fluidui.NewButton("Toggle Sidebar", fluidui.ButtonProps{
			IconOnly: true,
			Variant:  fluidui.Ghost,
			Icons:    fluidui.IconSlots{Leading: lucide.PanelLeft},
			OnClick:  ws.ToggleLeftPanel,
		}).ID(idBtnToggleLeft),
		fluidui.NewPathBar(ws.pathBar).ID(idPathBar).Grow(1),
		fluidui.Text("").BindText(ws.dirtyLabel).FontSize(11).Muted().NoShrink(),
		fluidui.NewButton("Edit", fluidui.ButtonProps{
			Variant: fluidui.Ghost,
			OnClick: func() { ws.SetViewMode(ViewEdit) },
		}).ID(idModeEdit),
		fluidui.NewButton("Split", fluidui.ButtonProps{
			Variant: fluidui.Ghost,
			OnClick: func() { ws.SetViewMode(ViewSplit) },
		}).ID(idModeSplit),
		fluidui.NewButton("Preview", fluidui.ButtonProps{
			Variant: fluidui.Ghost,
			OnClick: func() { ws.SetViewMode(ViewPreview) },
		}).ID(idModePreview),
		fluidui.NewButton("Graph", fluidui.ButtonProps{
			Variant: fluidui.Ghost,
			OnClick: func() { ws.SetViewMode(ViewGraph) },
		}).ID(idModeGraph),
		fluidui.NewButton("Save Note", fluidui.ButtonProps{
			IconOnly: true,
			Variant:  fluidui.Ghost,
			Icons:    fluidui.IconSlots{Leading: lucide.Save},
		}).ID(idBtnSave).Do(func() error { return ws.SaveCurrent(context.Background()) }),
		fluidui.NewButton("Delete Note", fluidui.ButtonProps{
			IconOnly: true,
			Variant:  fluidui.Ghost,
			Icons:    fluidui.IconSlots{Leading: lucide.Trash},
			OnClick:  func() { ws.deleteOpen.Set(true) },
		}).ID(idBtnDelete),
		fluidui.NewButton("Command Palette", fluidui.ButtonProps{
			IconOnly: true,
			Variant:  fluidui.Ghost,
			Icons:    fluidui.IconSlots{Leading: lucide.Command},
			OnClick:  ws.OpenCommandPalette,
		}).ID(idBtnCmdPalette),
		fluidui.NewButton("Toggle Inspector", fluidui.ButtonProps{
			IconOnly: true,
			Variant:  fluidui.Ghost,
			Icons:    fluidui.IconSlots{Leading: lucide.PanelRight},
			OnClick:  ws.ToggleRightPanel,
		}).ID(idBtnToggleRgt),
	).Gap(4).Padding(6, 8).Align(fluidui.AlignCenter).
		Border(1, fluidui.Solid(fluidui.ColorBorder)).NoShrink()

	editor := fluidui.NewTextarea(fluidui.TextareaProps{
		LineNumbers: true,
		Placeholder: "Write Markdown with [[WikiLinks]] and #tags...",
	}).ID(idEditorTextarea).
		WithFontFamily(fluidui.MonospaceFont).
		BindValue(ws.editorContent).
		OnChange(ws.OnEditorChange).
		BindVisible(ws.showEditor).
		Grow(1).Fill()

	divider := fluidui.FlexColumn().ID(idSplitDivider).
		Width(fluidui.Px(1)).
		Background(fluidui.Solid(fluidui.ColorBorder)).
		BindVisible(ws.showSplitDivider).
		NoShrink()

	preview := fluidui.NewMarkdownView(fluidui.MarkdownViewOptions{
		Text: "",
		Images: fluidui.MarkdownImageOptions{
			BaseDir: ws.currentVault().Root(),
		},
		OnLink: ws.HandleMarkdownLink,
	}).ID(idPreviewView).Into(&ws.markdownView).
		BindVisible(ws.showPreview).
		Grow(1).Fill()

	editorPage := fluidui.FlexRow(editor, divider, preview).
		ID(idEditorRow).Grow(1).Fill()

	fg := fluidui.NewForceGraph(idForceGraph, fluidui.ForceGraphProps{
		Label:       "Vault Link Graph",
		Description: "Click a node to select, press Enter or double-click to open the note.",
		OnActivate: func(id string) {
			go func() {
				if err := ws.OpenNote(context.Background(), id); err != nil {
					ws.toast("Open note failed", userFacingError(err), fluidui.Destructive)
					return
				}
				ws.SetViewMode(ViewSplit)
			}()
		},
	})
	ws.forceGraph = fg

	graphPage := fluidui.FlexColumn(
		fluidui.FlexRow(
			fluidui.Text("Link Graph").Weight(600).FontSize(14),
			fluidui.Text("").BindText(ws.graphSummary).FontSize(12).Muted().Grow(1),
			fluidui.Button("Reset View").Variant(fluidui.Outline).OnClick(fg.ResetView),
			fluidui.Button("Back to Editor").Variant(fluidui.Default).OnClick(func() { ws.SetViewMode(ViewSplit) }),
		).Gap(8).Padding(10, 14).Align(fluidui.AlignCenter).NoShrink(),
		fg.Element.Grow(1).Fill(),
	).Fill()

	pages := fluidui.Pages(ws.centerPage).ID(idCenterPages).
		Page(pageEditor, editorPage).
		Page(pageGraph, graphPage).
		Grow(1).Fill()

	return fluidui.FlexColumn(toolbar, pages).
		ID(idCenterPane).
		Background(fluidui.Solid(fluidui.ColorCard)).
		ClipContent().
		Fill()
}

func (ws *Workspace) buildRightPane() fluidui.Element {
	outlineTab := fluidui.FlexColumn(
		fluidui.List(ws.headings, func(h domain.Heading) fluidui.Element {
			indent := float64(max(0, h.Level-1)) * 10
			return fluidui.FlexRow(
				fluidui.Text(fmt.Sprintf("H%d", h.Level)).FontSize(10).Muted().Width(fluidui.Px(18)).NoShrink(),
				fluidui.Text(h.Text).FontSize(12).Truncate().Grow(1),
			).Padding(2, 4, 2, 4+indent).Gap(4).Align(fluidui.AlignCenter)
		}).Key(func(h domain.Heading) string { return fmt.Sprintf("%d:%d:%s", h.Line, h.Level, h.Text) }).
			ID(idOutlineList).Grow(1).Fill(),
	).Padding(6).Fill()

	linksTab := fluidui.FlexColumn(
		fluidui.Text("Backlinks").Weight(600).FontSize(12).Padding(2, 4).NoShrink(),
		fluidui.List(ws.backlinks, func(b domain.Backlink) fluidui.Element {
			return fluidui.FlexColumn(
				fluidui.Text(b.SourceTitle).Weight(600).FontSize(12).Truncate(),
				fluidui.Text(b.Snippet).FontSize(11).Muted().Truncate(),
			).Gap(2).Padding(2, 0)
		}).Key(func(b domain.Backlink) string { return b.SourcePath }).
			OnRow(func(b domain.Backlink) error { return ws.OpenNote(context.Background(), b.SourcePath) }).
			ID(idBacklinksList).Grow(1).Fill(),
		fluidui.NewSeparator().Margin(4, 0),
		fluidui.Text("Outgoing Links").Weight(600).FontSize(12).Padding(2, 4).NoShrink(),
		fluidui.List(ws.outgoingLinks, func(o domain.OutgoingLink) fluidui.Element {
			label := "Missing"
			variant := fluidui.Outline
			if o.Exists {
				label = "Open"
				variant = fluidui.Secondary
			}
			return fluidui.FlexRow(
				fluidui.Text(o.Target).FontSize(12).Truncate().Grow(1),
				fluidui.NewBadge(label, variant),
			).Gap(6).Align(fluidui.AlignCenter).Padding(2, 0)
		}).Key(func(o domain.OutgoingLink) string { return o.Target }).
			OnRow(func(o domain.OutgoingLink) error { return ws.FollowWikiLink(context.Background(), o.Target) }).
			ID(idOutgoingList).Grow(1).Fill(),
	).Gap(4).Padding(6).Fill()

	infoTab := fluidui.FlexColumn(
		fluidui.Text("").BindText(ws.activeTitle).Weight(600).FontSize(14),
		fluidui.NewSeparator().Margin(4, 0),
		fluidui.Text("").BindText(ws.noteMeta).FontSize(12).Muted(),
		fluidui.NewSeparator().Margin(8, 0),
		fluidui.Text("Client / Server Backup").Weight(600).FontSize(12),
		fluidui.Text("").BindText(ws.syncStatus).FontSize(12).Muted(),
		fluidui.FlexRow(
			fluidui.Button("Sync Now").ID(idBtnSyncNow).Variant(fluidui.Default).
				Do(ws.syncJob.Run(ws.RunSync)).BindEnabled(ws.syncConfigured),
			fluidui.Button("Settings").Variant(fluidui.Outline).OnClick(func() { ws.settingsOpen.Set(true) }),
		).Gap(6),
	).Gap(8).Padding(12).Fill()

	tabs := fluidui.Tabs().ID(idRightTabs).
		Tab("outline", "Outline", outlineTab).
		Tab("links", "Links", linksTab).
		Tab("info", "Info", infoTab).
		Grow(1).Fill()

	return fluidui.FlexColumn(tabs).
		ID(idRightPane).
		Background(fluidui.Solid(fluidui.ColorSidebar)).
		ClipContent().
		Fill()
}

func (ws *Workspace) buildStatusBar() fluidui.Element {
	dot := fluidui.NewStatusDot(fluidui.StatusDotProps{
		Tone:  fluidui.ToneMuted,
		Label: "Local only",
	}).ID(idSyncDot).Into(&ws.syncDot)

	return fluidui.FlexRow(
		fluidui.Text("").BindText(ws.vaultCount).FontSize(11).Muted(),
		fluidui.NewSeparator(),
		fluidui.Text("").BindText(ws.wordStats).FontSize(11).Muted().Grow(1),
		dot,
		fluidui.Text("").BindText(ws.syncStatus).FontSize(11).Muted(),
		fluidui.NewButton("Sync", fluidui.ButtonProps{
			Variant: fluidui.Ghost,
		}).ID(idBtnStatusSync).Do(ws.syncJob.Run(ws.RunSync)).BindEnabled(ws.syncConfigured),
	).ID(idStatusBar).Gap(10).Padding(4, 12).
		Align(fluidui.AlignCenter).
		Background(fluidui.Solid(fluidui.ColorMuted)).
		Border(1, fluidui.Solid(fluidui.ColorBorder)).
		NoShrink()
}
