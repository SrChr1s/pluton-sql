package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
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

	cmu    sync.Mutex         // protege lo de abajo: TxState lo lee mientras una ejecución tiene t.mu
	stmts  int                // sentencias ejecutadas en la transacción
	failed bool               // PostgreSQL: tras un error la transacción queda abortada hasta el Rollback
	cancel context.CancelFunc // cancela la ejecución en curso sobre esta transacción, si la hay
}

func (t *txSession) addStmts(n int, failed bool) {
	t.cmu.Lock()
	t.stmts += n
	t.failed = t.failed || failed
	t.cmu.Unlock()
}

func (t *txSession) markFailed() {
	t.cmu.Lock()
	t.failed = true
	t.cmu.Unlock()
}

func (t *txSession) setCancel(c context.CancelFunc) {
	t.cmu.Lock()
	t.cancel = c
	t.cmu.Unlock()
}

// cancelRun interrumpe la ejecución en curso (que tiene t.mu) para poder cerrar la transacción sin esperarla.
func (t *txSession) cancelRun() {
	t.cmu.Lock()
	if t.cancel != nil {
		t.cancel()
	}
	t.cmu.Unlock()
}

// release revierte y cierra la conexión de la transacción. Con una conexión muerta o un servidor que no
// contesta no debe colgarse: se espera como mucho 3 s. El Rollback va antes del Close: un *sql.Conn con una
// transacción viva no se puede cerrar (Close espera a que la transacción termine).
func (t *txSession) release() {
	done := make(chan struct{})
	go func() {
		_ = t.tx.Rollback()
		_ = t.conn.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
	}
}

// alive dice si la conexión de la transacción sigue sirviendo tras un error. Se prueba con una sentencia
// dentro de la propia transacción: *sql.Conn.PingContext se queda esperando para siempre mientras la
// transacción sigue abierta si el servidor cerró la conexión. En PostgreSQL, una transacción abortada
// contesta 25P02: la conexión vive.
func (t *txSession) alive() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := t.tx.ExecContext(ctx, "SELECT 1")
	return err == nil || (t.driver == "postgres" && strings.Contains(err.Error(), "25P02"))
}

// guarded ejecuta f dentro de un SAVEPOINT en PostgreSQL: un error en f (un EXPLAIN de algo que no existe, una
// lectura que falla) no aborta la transacción del usuario. En los demás motores un error no la aborta.
func (t *txSession) guarded(ctx context.Context, f func() error) error {
	if t.driver != "postgres" {
		return f()
	}
	if _, err := t.tx.ExecContext(ctx, "SAVEPOINT pluton_guard"); err != nil {
		return err
	}
	if err := f(); err != nil {
		rctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, e := t.tx.ExecContext(rctx, "ROLLBACK TO SAVEPOINT pluton_guard"); e != nil {
			t.markFailed()
		}
		return err
	}
	_, _ = t.tx.ExecContext(ctx, "RELEASE SAVEPOINT pluton_guard")
	return nil
}

// txControlError devuelve el motivo si el script trae sentencias que cierran o reabren la transacción por su
// cuenta: dentro del modo manual la app y el servidor dejarían de coincidir (el Rollback de la barra no
// deshacería lo ya confirmado). Esas sentencias las hacen los botones Commit y Rollback.
func txControlError(stmts []Stmt, drv string) (idx int, msg string) {
	for i, st := range stmts {
		w := sqlWords(st.SQL, drv)
		if len(w) == 0 {
			continue
		}
		at := func(k int) string {
			if k < len(w) {
				return w[k]
			}
			return ""
		}
		bad := ""
		switch w[0] {
		case "COMMIT", "ABORT":
			bad = w[0]
		case "END":
			if drv == "postgres" {
				bad = "END"
			}
		case "ROLLBACK":
			named := at(1) == "TO" || (drv == "mssql" && (at(1) == "TRAN" || at(1) == "TRANSACTION") && at(2) != "") || at(1) == "PREPARED"
			if !named {
				bad = "ROLLBACK"
			}
		case "START":
			if at(1) == "TRANSACTION" {
				bad = "START TRANSACTION"
			}
		case "BEGIN":
			switch drv {
			case "mysql":
				if at(1) != "NOT" {
					bad = "BEGIN" // BEGIN confirma lo anterior; BEGIN NOT ATOMIC (MariaDB) es un bloque
				}
			case "mssql":
				if at(1) == "TRAN" || at(1) == "TRANSACTION" || at(1) == "DISTRIBUTED" {
					bad = "BEGIN TRAN"
				}
			case "sqlite":
				bad = "BEGIN"
			}
		}
		if bad == "" && drv == "mssql" {
			// En un lote de T-SQL pueden ir en cualquier parte (un CATCH con ROLLBACK TRAN, un IF @@TRANCOUNT > 0 …).
			for k, x := range w {
				switch x {
				case "COMMIT":
					bad = "COMMIT"
				case "ROLLBACK":
					nm := ""
					if k+2 < len(w) && (w[k+1] == "TRAN" || w[k+1] == "TRANSACTION") {
						nm = w[k+2]
					}
					if nm == "" || nm == "END" || nm == "ELSE" || nm == "SELECT" || nm == "PRINT" || nm == "RETURN" { // sin nombre de savepoint
						bad = "ROLLBACK"
					}
				}
			}
		}
		if bad != "" {
			return i + 1, "En modo manual no escribas " + bad + ": la transacción la cierran los botones Commit y Rollback de la barra. Quita esa sentencia del script."
		}
	}
	return 0, ""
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
	t.release()
}

// TxState dice si la pestaña tiene una transacción abierta y cuánto lleva en ella.
func (s *QueryService) TxState(tabID string) TxState {
	t := s.txOf(tabID)
	if t == nil {
		return TxState{}
	}
	t.cmu.Lock()
	defer t.cmu.Unlock()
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
	if !commit {
		t.cancelRun() // una consulta en curso tiene t.mu: sin cancelarla, el Rollback esperaría a que termine
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	s.mu.Lock()
	still := s.txs[tabID] == t
	if still {
		delete(s.txs, tabID)
	}
	s.mu.Unlock()
	if !still { // la ejecución cancelada o fallida ya la dio por perdida
		if commit {
			return errors.New("la transacción ya no existe: el servidor la revirtió")
		}
		return nil
	}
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
		t.cancelRun()
		t.release() // un servidor caído no debe colgar el cierre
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

// scriptEffects mira qué dejaría un script en la conexión del pool: taint si cambia el estado de la sesión (SET,
// USE, tablas temporales…) y openTx si termina con una transacción abierta por un BEGIN suyo.
func scriptEffects(stmts []Stmt, drv string) (taint, openTx bool) {
	for _, st := range stmts {
		w := sqlWords(st.SQL, drv)
		if len(w) == 0 {
			continue
		}
		at := func(k int) string {
			if k < len(w) {
				return w[k]
			}
			return ""
		}
		switch w[0] {
		case "SET", "RESET", "USE", "PREPARE", "DISCARD", "LISTEN", "DEALLOCATE":
			taint = drv != "sqlite"
		case "PRAGMA": // PRAGMA x = v cambia la conexión (foreign_keys, por ejemplo); PRAGMA x solo lee
			taint = taint || strings.Contains(st.SQL, "=")
		case "ATTACH", "DETACH":
			taint = true
		case "CREATE":
			if at(1) == "TEMP" || at(1) == "TEMPORARY" || at(2) == "TEMP" || at(2) == "TEMPORARY" {
				taint = true
			}
		case "BEGIN":
			if (drv == "mssql" && (at(1) == "TRAN" || at(1) == "TRANSACTION")) || drv == "postgres" || (drv == "mysql" && at(1) != "NOT") || drv == "sqlite" {
				openTx = true
			}
		case "START":
			openTx = at(1) == "TRANSACTION"
		case "COMMIT", "ABORT", "END":
			if w[0] != "END" || drv == "postgres" || drv == "sqlite" {
				openTx = false
			}
		case "ROLLBACK":
			if at(1) != "TO" && at(1) != "PREPARED" {
				openTx = false
			}
		default:
			for _, x := range w {
				if x == "SET_CONFIG" {
					taint = true
				}
			}
		}
	}
	return taint || openTx, openTx
}
