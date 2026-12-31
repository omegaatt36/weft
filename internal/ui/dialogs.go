package ui

import (
	"context"
	"fmt"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/omegaatt36/weft/internal/domain"
)

func (ws *Workspace) buildDialogs() []fluidui.Element {
	cmdPalette := fluidui.NewDialog(fluidui.DialogProps{
		Title:       "Command Palette",
		Description: "Jump to a note or run a workspace action.",
		OnOpenChange: func(open bool) {
			ws.cmdOpen.Set(open)
		},
	},
		fluidui.NewCommand(fluidui.CommandProps{
			Options: fluidui.CommandOptions{
				Placeholder: "Search notes or commands...",
				EmptyText:   "No matching notes or commands.",
				Groups: []fluidui.CommandGroup{
					{ID: "notes", Heading: "Notes"},
					{ID: "commands", Heading: "Commands", SeparatorBefore: true},
				},
			},
			OnSelect: ws.handleCommandSelect,
		}).ID(idCommandPalette).Height(fluidui.Px(320)).Fluid(),
	).ID(idCommandDialog).BindOpen(ws.cmdOpen)

	newNoteDialog := fluidui.Dialog(
		fluidui.FlexColumn(
			fluidui.Input().ID(idNewNoteInput).Placeholder("Folder/My Note").BindValue(ws.newNotePath).Fluid(),
			fluidui.FlexRow(
				fluidui.Button("Cancel").ID(idNewNoteCancel).Variant(fluidui.Outline).CloseTarget(idNewNoteDialog),
				fluidui.Button("Create").Variant(fluidui.Default).Do(func() error {
					return ws.CreateNote(context.Background(), ws.newNotePath.Get())
				}),
			).Gap(8).Justify(fluidui.JustifyEnd),
		).Gap(12),
	).ID(idNewNoteDialog).Title("New Note").Description("Enter a relative path inside the vault.").BindOpen(ws.newNoteOpen)

	newFolderDialog := fluidui.Dialog(
		fluidui.FlexColumn(
			fluidui.Input().ID(idNewFolderInput).Placeholder("Projects/2026").BindValue(ws.newFolderPath).Fluid(),
			fluidui.FlexRow(
				fluidui.Button("Cancel").ID(idNewFolderCancel).Variant(fluidui.Outline).CloseTarget(idNewFolderDialog),
				fluidui.Button("Create").Variant(fluidui.Default).Do(func() error {
					return ws.CreateFolder(context.Background(), ws.newFolderPath.Get())
				}),
			).Gap(8).Justify(fluidui.JustifyEnd),
		).Gap(12),
	).ID(idNewFolderDialog).Title("New Folder").Description("Enter a folder path inside the vault.").BindOpen(ws.newFolderOpen)

	deleteDialog := fluidui.AlertDialog(
		fluidui.FlexRow(
			fluidui.Button("Keep").ID(idDeleteKeep).Variant(fluidui.Outline).CloseTarget(idDeleteDialog),
			fluidui.Button("Delete").Variant(fluidui.Destructive).CloseTarget(idDeleteDialog).Do(func() error {
				return ws.DeleteCurrent(context.Background())
			}),
		).Gap(8),
	).ID(idDeleteDialog).
		Title("Delete this note?").
		Description("This removes the Markdown file from your local vault.").
		CancelID(idDeleteKeep).
		BindOpen(ws.deleteOpen)

	settingsDialog := fluidui.Dialog(
		fluidui.FlexColumn(
			fluidui.Text("Server URL").FontSize(12).Weight(600),
			fluidui.Input().ID(idCfgServerURL).Placeholder("http://127.0.0.1:8080").BindValue(ws.cfgServerURL).Fluid(),
			fluidui.Text("Vault ID").FontSize(12).Weight(600),
			fluidui.Input().ID(idCfgVaultID).Placeholder("default").BindValue(ws.cfgVaultID).Fluid(),
			fluidui.Text("Bearer Token (optional)").FontSize(12).Weight(600),
			fluidui.Input().ID(idCfgToken).Placeholder("Leave empty if server has no token").BindValue(ws.cfgToken).Fluid(),
			fluidui.NewProgress(0).ID(idSyncProgress).BindNumber(ws.syncJob.Progress).Fluid(),
			fluidui.FlexRow(
				fluidui.Button("Save & Test").Variant(fluidui.Outline).Do(func() error {
					return ws.TestConnection(context.Background())
				}),
				fluidui.Button("Sync Now").Variant(fluidui.Default).Do(ws.syncJob.Run(ws.RunSync)),
				fluidui.Button("Cancel Sync").Variant(fluidui.Outline).OnClick(ws.syncJob.Cancel).BindEnabled(ws.syncJob.Running),
			).Gap(8),
			fluidui.NewSeparator().Margin(4, 0),
			fluidui.Text("Server Backup Snapshots").FontSize(12).Weight(600),
			fluidui.FlexRow(
				fluidui.Input().ID(idBackupLabel).Placeholder("Snapshot label (optional)").BindValue(ws.backupLabel).Grow(1),
				fluidui.Button("Create Backup").Variant(fluidui.Secondary).Do(func() error {
					return ws.RunBackup(context.Background())
				}).BindEnabled(ws.syncConfigured),
			).Gap(8),
			fluidui.List(ws.backups, func(snap domain.BackupSnapshot) fluidui.Element {
				label := snap.Label
				if label == "" {
					label = snap.ID
				}
				return fluidui.FlexRow(
					fluidui.Text(label).FontSize(12).Weight(600).Truncate().Grow(1),
					fluidui.Text(fmt.Sprintf("%d notes · %s", snap.NoteCount, snap.CreatedAt.Local().Format("2006-01-02 15:04"))).FontSize(11).Muted(),
				).Gap(8).Align(fluidui.AlignCenter)
			}).Key(func(s domain.BackupSnapshot) string { return s.ID }).
				ID(idBackupsList).Height(fluidui.Px(140)).Fluid(),
			fluidui.FlexRow(
				fluidui.Button("Close").ID(idSettingsClose).Variant(fluidui.Outline).CloseTarget(idSettingsDialog),
			).Justify(fluidui.JustifyEnd),
		).Gap(8).Width(fluidui.Px(460)),
	).ID(idSettingsDialog).
		Title("Client / Server Sync & Backups").
		Description("Connect Weft to your weft-server for 3-way sync and snapshots.").
		BindOpen(ws.settingsOpen)

	return []fluidui.Element{
		cmdPalette,
		newNoteDialog,
		newFolderDialog,
		deleteDialog,
		settingsDialog,
	}
}
