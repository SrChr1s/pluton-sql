package session

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/SrChr1s/pluton-sql/internal/config"
	"github.com/zalando/go-keyring"
)

// Un servidor que acepta la conexión y nunca responde.
func blackhole(t *testing.T) (host string, port int) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		l.Close()
		mu.Lock()
		for _, c := range conns {
			c.Close()
		}
		mu.Unlock()
	})
	a := l.Addr().(*net.TCPAddr)
	return "127.0.0.1", a.Port
}

func sqliteProfile(t *testing.T, store *config.Store, name string) config.ConnectionProfile {
	path := filepath.Join(t.TempDir(), name+".db")
	os.WriteFile(path, nil, 0o644)
	p, err := store.Save(config.ConnectionProfile{Name: name, Driver: "sqlite", FilePath: path})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Conectar a un servidor que no contesta no debe bloquear a las demás conexiones.
func TestChaosSlowConnectDoesNotBlockOthers(t *testing.T) {
	keyring.MockInit()
	store, _ := config.NewStore(filepath.Join(t.TempDir(), "c.json"))
	m := NewManager(store)
	t.Cleanup(m.CloseAll)
	host, port := blackhole(t)
	slow, _ := store.Save(config.ConnectionProfile{Name: "lento", Driver: "postgres", Host: host, Port: port, User: "u", Database: "d", SSLMode: "disable"})
	fast := sqliteProfile(t, store, "rapida")
	if _, _, err := m.Get(context.Background(), fast.ID, ""); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	started := make(chan struct{})
	go func() { close(started); m.Get(ctx, slow.ID, "") }()
	<-started
	time.Sleep(200 * time.Millisecond)

	t0 := time.Now()
	if _, _, err := m.Get(context.Background(), fast.ID, ""); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(t0); d > 500*time.Millisecond {
		t.Errorf("BUG obtener un pool ya abierto tardó %v mientras otra conexión se estaba abriendo: el gestor mantiene un candado global durante la conexión de red", d)
	}
	cancel()
}

// Desconectar con una consulta en curso no debe congelar al resto ni esperar a que termine.
func TestChaosDisconnectDuringQueryDoesNotBlock(t *testing.T) {
	keyring.MockInit()
	store, _ := config.NewStore(filepath.Join(t.TempDir(), "c.json"))
	m := NewManager(store)
	t.Cleanup(m.CloseAll)
	busy := sqliteProfile(t, store, "ocupada")
	other := sqliteProfile(t, store, "otra")
	db, _, err := m.Get(context.Background(), busy.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Get(context.Background(), other.ID, ""); err != nil {
		t.Fatal(err)
	}
	go db.Exec(`WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c WHERE x < 400000000) SELECT count(*) FROM c`)
	time.Sleep(300 * time.Millisecond)

	closed := make(chan time.Duration, 1)
	t0 := time.Now()
	go func() { m.Close(busy.ID); closed <- time.Since(t0) }()
	time.Sleep(200 * time.Millisecond)
	t1 := time.Now()
	if _, _, err := m.Get(context.Background(), other.ID, ""); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(t1); d > 500*time.Millisecond {
		t.Errorf("BUG mientras se cierra un pool con una consulta en curso, obtener otro pool tardó %v (candado global)", d)
	}
	select {
	case d := <-closed:
		t.Logf("Close tardó %v", d)
	case <-time.After(3 * time.Second):
		t.Errorf("BUG Desconectar espera a que termine la consulta en curso (más de 3 s): la interfaz queda colgada")
	}
}

// Muchas peticiones simultáneas del mismo pool abren una sola conexión.
func TestChaosConcurrentGetSharesOnePool(t *testing.T) {
	keyring.MockInit()
	store, _ := config.NewStore(filepath.Join(t.TempDir(), "c.json"))
	m := NewManager(store)
	t.Cleanup(m.CloseAll)
	p := sqliteProfile(t, store, "una")
	var wg sync.WaitGroup
	dbs := make([]any, 40)
	for i := range dbs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			db, _, err := m.Get(context.Background(), p.ID, "")
			if err == nil {
				dbs[i] = db
			}
		}()
	}
	wg.Wait()
	for i, d := range dbs {
		if d == nil || d != dbs[0] {
			t.Fatalf("BUG la petición %d recibió otro pool (%v) en vez del compartido", i, d)
		}
	}
}

// Cerrar un perfil mientras se está abriendo no deja registrado un pool con datos viejos.
func TestChaosCloseDuringOpenDropsStalePool(t *testing.T) {
	keyring.MockInit()
	store, _ := config.NewStore(filepath.Join(t.TempDir(), "c.json"))
	m := NewManager(store)
	t.Cleanup(m.CloseAll)
	host, port := blackhole(t)
	slow, _ := store.Save(config.ConnectionProfile{Name: "lento", Driver: "postgres", Host: host, Port: port, User: "u", Database: "d", SSLMode: "disable"})
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	res := make(chan error, 1)
	go func() { _, _, err := m.Get(ctx, slow.ID, ""); res <- err }()
	time.Sleep(300 * time.Millisecond)
	m.Close(slow.ID)
	if err := <-res; err == nil {
		t.Errorf("la apertura debía fallar")
	}
	m.mu.Lock()
	n := len(m.pools) + len(m.opening)
	m.mu.Unlock()
	if n != 0 {
		t.Errorf("BUG quedó registrado un pool o una apertura pendiente: %d", n)
	}
}
