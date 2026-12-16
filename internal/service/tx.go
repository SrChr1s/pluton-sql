package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"
)

// txSession es la transacción abierta de una pestaña de consulta en modo manual. Vive en su propia conexión
// y se abre con un contexto que no se cancela: cancelar una consulta no debe revertir la transacción.
type txSession struct {
	mu       sync.Mutex // una sola operación a la vez sobre la conexión
	conn     *sql.Conn
	tx       *sql.Tx
	profile  string
	database string
	driver   string
	started  time.Time
	stmts    int
	failed   bool // PostgreSQL: tras un error la transacción queda abortada hasta el Rollback
}

// TxState describe la transacción abierta de una pestaña.
type TxState struct {
	Active     bool  `json:"active"`
	Statements int   `json:"statements"`
	StartedAt  int64 `json:"startedAt"` // milisegundos desde 1970
	// Failed: una sentencia falló y PostgreSQL rechaza todo hasta un Rollback.
	Failed bool `json:"failed"`
}

// txFor devuelve la transacción de la pestaña. Si no hay y manual es true, abre una. Si la pestaña tiene una
// abierta en otra conexión o base de datos, es un error: no se mezclan.
func (s *QueryService) txFor(ctx context.Context, tabID, profileID, database string, manual bool, db *sql.DB, drv string) (*txSession, error) {
	if tabID == "" {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.txs[tabID]; t != nil {
		if t.profile != profileID || t.database != database {
			where := t.database
			if where == "" {
				where = "la base de datos por defecto"
			}
			return nil, fmt.Errorf("hay una transacción abierta en %s: confírmala o revértela antes de cambiar de base de datos", where)
		}
		return t, nil
	}
	if !manual {
		return nil, nil
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	tx, err := conn.BeginTx(context.Background(), nil)
	if err != nil {
		conn.Close()
		return nil, err
	}
	t := &txSession{conn: conn, tx: tx, profile: profileID, database: database, driver: drv, started: time.Now()}
	s.txs[tabID] = t
	return t, nil
}

// txOf devuelve la transacción abierta de la pestaña, o nil.
func (s *QueryService) txOf(tabID string) *txSession {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.txs[tabID]
}

// dropTx olvida la transacción de la pestaña y libera su conexión (revierte si seguía abierta).
func (s *QueryService) dropTx(tabID string, t *txSession) {
	s.mu.Lock()
	if s.txs[tabID] == t {
		delete(s.txs, tabID)
	}
	s.mu.Unlock()
	_ = t.tx.Rollback()
	_ = t.conn.Close()
}

// TxState dice si la pestaña tiene una transacción abierta y cuánto lleva en ella.
func (s *QueryService) TxState(tabID string) TxState {
	t := s.txOf(tabID)
	if t == nil {
		return TxState{}
	}
	return TxState{Active: true, Statements: t.stmts, StartedAt: t.started.UnixMilli(), Failed: t.failed}
}

// OpenTxCount es el número de transacciones abiertas (para avisar al salir).
func (s *QueryService) OpenTxCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.txs)
}

// Commit confirma la transacción de la pestaña. Siempre la da por terminada, aunque falle (en PostgreSQL,
// confirmar una transacción abortada la revierte y devuelve un error).
func (s *QueryService) Commit(tabID string) error {
	return s.finish(tabID, true)
}

// Rollback revierte la transacción de la pestaña.
func (s *QueryService) Rollback(tabID string) error {
	return s.finish(tabID, false)
}

func (s *QueryService) finish(tabID string, commit bool) error {
	t := s.txOf(tabID)
	if t == nil {
		return errors.New("no hay una transacción abierta en esta pestaña")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	s.mu.Lock()
	if s.txs[tabID] == t {
		delete(s.txs, tabID)
	}
	s.mu.Unlock()
	defer t.conn.Close()
	if commit {
		return t.tx.Commit()
	}
	return t.tx.Rollback()
}

// rollbackFor revierte las transacciones de un perfil antes de cerrar sus pools: cerrar una base con una
// transacción viva deja la conexión colgada. profileID == "" son todas; databases vacío, todas las bases.
func (s *QueryService) rollbackFor(profileID string, databases []string) {
	s.mu.Lock()
	var doomed []*txSession
	for id, t := range s.txs {
		if profileID != "" && t.profile != profileID {
			continue
		}
		if len(databases) > 0 && !contains(databases, t.database) {
			continue
		}
		doomed = append(doomed, t)
		delete(s.txs, id)
	}
	s.mu.Unlock()
	for _, t := range doomed {
		done := make(chan struct{})
		go func() {
			_ = t.tx.Rollback()
			_ = t.conn.Close()
			close(done)
		}()
		select { // un servidor caído no debe colgar el cierre
		case <-done:
		case <-time.After(3 * time.Second):
		}
	}
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
