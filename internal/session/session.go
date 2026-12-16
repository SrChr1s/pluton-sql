// Package session mantiene los pools *sql.DB abiertos por perfil y base de datos.
package session

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"time"

	"github.com/SrChr1s/pluton-sql/internal/config"
	"github.com/SrChr1s/pluton-sql/internal/driver"
	"github.com/SrChr1s/pluton-sql/internal/secrets"
)

type entry struct {
	db      *sql.DB
	dialect driver.Dialect
}

// opening es una apertura de pool en curso: quien pide el mismo pool espera a esta en vez de abrir otra.
type opening struct {
	done chan struct{}
	db   *sql.DB
	d    driver.Dialect
	err  error
}

// Manager abre y reutiliza pools. Es seguro para uso concurrente.
//
// El candado solo protege los mapas: nunca se mantiene durante una operación de red (abrir una conexión puede
// tardar 10 s si el servidor no contesta, y cerrar un pool espera a sus consultas en curso), para que una
// conexión lenta no congele a las demás.
type Manager struct {
	store   *config.Store
	mu      sync.Mutex
	pools   map[string]entry
	opening map[string]*opening
	gen     map[string]int // por perfil: cuántas veces se cerró; una apertura que ve cambiar el número es obsoleta
	epoch   int            // cuántas veces se cerró todo (CloseAll)
	// beforeClose se llama antes de cerrar pools, para soltar lo que los use (p. ej. transacciones abiertas).
	// profileID == "" son todos los perfiles; databases vacío son todas las bases del perfil (si no, las
	// que se cierran, con "" para la base por defecto del perfil).
	beforeClose func(profileID string, databases []string)
}

// SetCloseHook registra la función que se llama antes de cerrar pools, fuera de m.mu.
func (m *Manager) SetCloseHook(fn func(profileID string, databases []string)) { m.beforeClose = fn }

func (m *Manager) notifyClose(profileID string, databases ...string) {
	if m.beforeClose != nil {
		m.beforeClose(profileID, databases)
	}
}

// closeDBs cierra los pools fuera del candado. db.Close espera a las consultas en curso; si tardan más de unos
// segundos se sigue sin esperarlas (el cierre termina solo cuando acaben).
func closeDBs(dbs []*sql.DB) {
	for _, db := range dbs {
		done := make(chan struct{})
		go func() { db.Close(); close(done) }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
}

func NewManager(store *config.Store) *Manager {
	return &Manager{store: store, pools: map[string]entry{}, opening: map[string]*opening{}, gen: map[string]int{}}
}

func key(profileID, database string) string { return profileID + "\x00" + database }

// Get devuelve el pool del perfil para database (vacío = la del perfil).
func (m *Manager) Get(ctx context.Context, profileID, database string) (*sql.DB, driver.Dialect, error) {
	k := key(profileID, database)
	m.mu.Lock()
	if e, ok := m.pools[k]; ok {
		m.mu.Unlock()
		return e.db, e.dialect, nil
	}
	if o, ok := m.opening[k]; ok { // ya se está abriendo: esperar a ese resultado
		m.mu.Unlock()
		select {
		case <-o.done:
			return o.db, o.d, o.err
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}
	o := &opening{done: make(chan struct{})}
	m.opening[k] = o
	gen, epoch := m.gen[profileID], m.epoch
	m.mu.Unlock()

	o.db, o.d, o.err = m.open(ctx, profileID, database)

	m.mu.Lock()
	delete(m.opening, k)
	if o.err == nil && (m.gen[profileID] != gen || m.epoch != epoch) { // el perfil se cerró o editó mientras se abría: este pool ya es de datos viejos
		stale := o.db
		o.db, o.d, o.err = nil, nil, fmt.Errorf("la conexión se cerró mientras se abría; vuelve a intentarlo")
		m.mu.Unlock()
		closeDBs([]*sql.DB{stale})
		close(o.done)
		return nil, nil, o.err
	}
	if o.err == nil {
		m.pools[k] = entry{o.db, o.d}
	}
	m.mu.Unlock()
	close(o.done)
	return o.db, o.d, o.err
}

func (m *Manager) open(ctx context.Context, profileID, database string) (*sql.DB, driver.Dialect, error) {
	p, err := m.store.Get(profileID)
	if err != nil {
		return nil, nil, err
	}
	pw, err := secrets.Get(profileID)
	if err != nil {
		return nil, nil, fmt.Errorf("leyendo contraseña del llavero: %w", err)
	}
	return Open(ctx, p, pw, database)
}

// Open abre un pool nuevo y verifica la conexión con Ping.
func Open(ctx context.Context, p config.ConnectionProfile, password, database string) (*sql.DB, driver.Dialect, error) {
	d, err := driver.Get(p.Driver)
	if err != nil {
		return nil, nil, err
	}
	var db *sql.DB
	if o, ok := d.(driver.Opener); ok {
		db, err = o.Open(p, password, database)
	} else {
		db, err = sql.Open(d.DriverName(), d.DSN(p, password, database))
	}
	if err != nil {
		return nil, nil, err
	}
	db.SetMaxOpenConns(5)
	db.SetConnMaxIdleTime(5 * time.Minute)
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := db.PingContext(pctx); err != nil {
		db.Close()
		return nil, nil, err
	}
	return db, d, nil
}

// Close cierra todos los pools de un perfil (p. ej. tras editarlo o borrarlo).
func (m *Manager) Close(profileID string) {
	m.notifyClose(profileID)
	m.mu.Lock()
	m.gen[profileID]++
	prefix := profileID + "\x00"
	var dbs []*sql.DB
	for k, e := range m.pools {
		if len(k) >= len(prefix) && k[:len(prefix)] == prefix {
			dbs = append(dbs, e.db)
			delete(m.pools, k)
		}
	}
	m.mu.Unlock()
	closeDBs(dbs)
}

// CloseDatabase cierra solo el pool de una base de datos del perfil. Si es la base por
// defecto del perfil, cierra también el pool sin nombre (que apunta a ella).
func (m *Manager) CloseDatabase(profileID, database string) {
	dbs := []string{database}
	if p, err := m.store.Get(profileID); err == nil && database != "" && database == p.Database {
		dbs = append(dbs, "")
	}
	m.notifyClose(profileID, dbs...)
	m.mu.Lock()
	m.gen[profileID]++
	var toClose []*sql.DB
	for _, d := range dbs {
		k := key(profileID, d)
		if e, ok := m.pools[k]; ok {
			toClose = append(toClose, e.db)
			delete(m.pools, k)
		}
	}
	m.mu.Unlock()
	closeDBs(toClose)
}

// CloseAll cierra todos los pools.
func (m *Manager) CloseAll() {
	m.notifyClose("")
	m.mu.Lock()
	m.epoch++
	var dbs []*sql.DB
	for k, e := range m.pools {
		dbs = append(dbs, e.db)
		delete(m.pools, k)
	}
	m.mu.Unlock()
	closeDBs(dbs)
}
