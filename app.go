package main

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/SrChr1s/pluton-sql/internal/config"
	"github.com/SrChr1s/pluton-sql/internal/history"
	"github.com/SrChr1s/pluton-sql/internal/service"
	"github.com/SrChr1s/pluton-sql/internal/session"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// App agrupa los servicios expuestos al frontend.
type App struct {
	ctx         context.Context
	sess        *session.Manager
	Connections *service.ConnectionService
	Workspaces  *service.WorkspaceService
	Schema      *service.SchemaService
	Query       *service.QueryService
	Data        *service.DataService
	Structure   *service.StructureService
	SchemaEdit  *service.SchemaEditService
	History     *service.HistoryService
	Saved       *service.SavedQueryService
	Export      *service.ExportService
	Import      *service.ImportService
	Script      *service.ScriptService
	events      *service.Events
	Dialogs     *service.DialogService
}

func NewApp() (*App, error) {
	store, err := config.NewStore("")
	if err != nil {
		return nil, err
	}
	dir, err := config.Dir()
	if err != nil {
		return nil, err
	}
	wsStore, err := config.NewWorkspaceStore("")
	if err != nil {
		return nil, err
	}
	histStore := history.NewStore(filepath.Join(dir, "history.json"))
	sess := session.NewManager(store)
	events := &service.Events{}
	return &App{
		events:      events,
		Export:      service.NewExportService(sess, events),
		Import:      service.NewImportService(sess, events),
		Script:      service.NewScriptService(sess, events),
		sess:        sess,
		Connections: service.NewConnectionService(store, sess, func(id string) { _ = histStore.Clear(id) }),
		Workspaces:  service.NewWorkspaceService(wsStore, store),
		Schema:      service.NewSchemaService(sess),
		Query:       service.NewQueryService(sess, service.NewHistoryRecorder(histStore)),
		History:     service.NewHistoryService(histStore),
		Saved:       service.NewSavedQueryService(history.NewSavedStore(filepath.Join(dir, "saved_queries.json"))),
		Data:        service.NewDataService(sess),
		Structure:   service.NewStructureService(sess),
		SchemaEdit:  service.NewSchemaEditService(sess),
		Dialogs:     service.NewDialogService(),
	}, nil
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.Dialogs.SetContext(ctx)
	a.Data.SetContext(ctx)
	a.events.SetContext(ctx)
}

func (a *App) shutdown(context.Context) { a.sess.CloseAll() }

// beforeClose avisa si se va a salir con transacciones abiertas (se revertirían). true = no salir.
func (a *App) beforeClose(ctx context.Context) bool {
	n := a.Query.OpenTxCount()
	if n == 0 {
		return false
	}
	msg := "Hay una transacción abierta sin confirmar. Si sales, se revertirá."
	if n > 1 {
		msg = fmt.Sprintf("Hay %d transacciones abiertas sin confirmar. Si sales, se revertirán.", n)
	}
	res, err := wruntime.MessageDialog(ctx, wruntime.MessageDialogOptions{
		Type: wruntime.QuestionDialog, Title: "Transacciones abiertas", Message: msg,
		Buttons: []string{"Salir", "Cancelar"}, DefaultButton: "Cancelar", CancelButton: "Cancelar",
	})
	return err == nil && res != "Salir"
}
