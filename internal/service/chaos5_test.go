package service

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SrChr1s/pluton-sql/internal/config"
	"github.com/SrChr1s/pluton-sql/internal/session"
	"github.com/zalando/go-keyring"
)

func connSvc(t *testing.T) (*ConnectionService, *config.Store) {
	t.Helper()
	store, err := config.NewStore(filepath.Join(t.TempDir(), "c.json"))
	if err != nil {
		t.Fatal(err)
	}
	return NewConnectionService(store, session.NewManager(store), nil), store
}

// Con el llavero bloqueado o ausente (sesión sin secret service), el usuario debe poder borrar la conexión.
func TestChaosDeleteWithBrokenKeyring(t *testing.T) {
	keyring.MockInit()
	s, store := connSvc(t)
	p, err := s.Save(config.ConnectionProfile{Name: "x", Driver: "sqlite", FilePath: "/tmp/x.db"}, "")
	if err != nil {
		t.Fatal(err)
	}
	keyring.MockInitWithError(errors.New("el llavero está bloqueado"))
	if err := s.Delete(p.ID); err != nil {
		t.Logf("Delete devolvió: %v", err)
	}
	if ps, _ := store.List(); len(ps) != 0 {
		t.Errorf("BUG con el llavero roto la conexión no se puede borrar: sigue en la lista (%d)", len(ps))
	}
}

// Un perfil inválido no debe guardarse.
func TestChaosSaveValidatesProfile(t *testing.T) {
	keyring.MockInit()
	s, _ := connSvc(t)
	bad := []config.ConnectionProfile{
		{Name: "", Driver: "postgres", Host: "h"},
		{Name: "   ", Driver: "postgres", Host: "h"},
		{Name: "x", Driver: "oracle", Host: "h"},
		{Name: "x", Driver: "", Host: "h"},
		{Name: "x", Driver: "postgres", Host: "h", Port: -1},
		{Name: "x", Driver: "postgres", Host: "h", Port: 70000},
		{Name: "x", Driver: "sqlite", FilePath: ""},
		{Name: strings.Repeat("n", 5000), Driver: "postgres", Host: "h"},
	}
	for i, p := range bad {
		if _, err := s.Save(p, ""); err == nil {
			t.Errorf("BUG el perfil inválido %d se guardó: %+v", i, p)
		}
	}
	if _, err := s.Save(config.ConnectionProfile{Name: "ok", Driver: "postgres", Host: "h", Port: 5432}, ""); err != nil {
		t.Errorf("un perfil válido debe guardarse: %v", err)
	}
}

// Probar una conexión con un servidor que no existe debe acabar pronto con un error claro.
func TestChaosTestUnreachable(t *testing.T) {
	keyring.MockInit()
	s, _ := connSvc(t)
	for _, p := range []config.ConnectionProfile{
		{Name: "x", Driver: "postgres", Host: "127.0.0.1", Port: 1},
		{Name: "x", Driver: "mysql", Host: "127.0.0.1", Port: 1},
		{Name: "x", Driver: "mssql", Host: "127.0.0.1", Port: 1},
		{Name: "x", Driver: "postgres", Host: "no-existe.invalid", Port: 5432},
		{Name: "x", Driver: "sqlite", FilePath: "/no/existe/x.db"},
		{Name: "x", Driver: "sqlite", FilePath: "/tmp"},
	} {
		within(t, 15e9, "Test("+p.Driver+" "+p.Host+")", func() {
			if err := s.Test(p, ""); err == nil {
				t.Errorf("BUG probar %s %s%s debía fallar", p.Driver, p.Host, p.FilePath)
			}
		})
	}
}
