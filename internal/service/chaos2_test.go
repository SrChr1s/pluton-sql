package service

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SrChr1s/pluton-sql/internal/config"
	"github.com/SrChr1s/pluton-sql/internal/session"
)

// within ejecuta f y, si no termina en d, da el test por colgado (la goroutine queda huérfana).
func within(t *testing.T, d time.Duration, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("BUG INTERBLOQUEO: %s no terminó en %v", what, d)
	}
}

// SQLite de verdad (archivo, con los pragmas y el límite de conexiones de la app).
func sqliteSvc(t *testing.T) (*QueryService, *sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "c.db")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	db, d, err := session.Open(context.Background(), config.ConnectionProfile{Driver: "sqlite", FilePath: path}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec("CREATE TABLE t (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	return NewQueryService(fakePools{db, d}, nil), db, path
}

func sqCount(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow("SELECT count(*) FROM t").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// BEGIN huérfano en modo automático sobre SQLite.
func TestChaosSQLiteOrphanBegin(t *testing.T) {
	q, db, _ := sqliteSvc(t)
	db.SetMaxOpenConns(1)
	res, err := q.Execute("q", "", "p", "", "BEGIN; INSERT INTO t VALUES (1)", false)
	if err != nil || res.Error != "" {
		t.Fatalf("%v %+v", err, res)
	}
	// Si la transacción siguió abierta en la conexión, un BEGIN nuevo falla («cannot start a transaction within a transaction»).
	res, _ = q.Execute("q", "", "p", "", "BEGIN; ROLLBACK", false)
	if res.Error != "" {
		t.Errorf("BUG el BEGIN huérfano sigue abierto en la conexión del pool: %s", res.Error)
	}
}

// Una pestaña con transacción manual escribiendo mientras otra intenta escribir: espera el busy_timeout; ¿se puede cancelar?
func TestChaosSQLiteWriterBlocked(t *testing.T) {
	q, _, _ := sqliteSvc(t)
	if res, _ := q.Execute("q", "a", "p", "", "INSERT INTO t VALUES (1)", true); res.Error != "" {
		t.Fatal(res.Error)
	}
	var res *ExecResult
	var wg sync.WaitGroup
	wg.Add(1)
	t0 := time.Now()
	go func() { defer wg.Done(); res, _ = q.Execute("w", "b", "p", "", "INSERT INTO t VALUES (2)", false) }()
	time.Sleep(500 * time.Millisecond)
	q.Cancel("w")
	within(t, 20*time.Second, "Execute bloqueado por otra transacción", wg.Wait)
	d := time.Since(t0)
	t.Logf("bloqueado y cancelado: %v, error=%q", d.Round(100*time.Millisecond), res.Error)
	// Límite conocido: el busy_timeout de SQLite (5 s) no atiende al contexto, así que cancelar espera como mucho esos 5 s.
	if d > 7*time.Second {
		t.Errorf("BUG cancelar una escritura bloqueada por otra transacción tarda %v", d.Round(time.Second))
	}
	if err := q.Rollback("a"); err != nil {
		t.Error(err)
	}
}

// DDL, EXPLAIN, Cargar más, VACUUM y PRAGMA dentro de una transacción manual de SQLite.
func TestChaosSQLiteInsideManualTx(t *testing.T) {
	q, db, _ := sqliteSvc(t)
	run := func(sql string) *ExecResult {
		res, err := q.Execute("q", "t", "p", "", sql, true)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if r := run("CREATE TABLE nuevo (a INT); INSERT INTO nuevo VALUES (1); INSERT INTO t VALUES (1)"); r.Error != "" {
		t.Fatal(r.Error)
	}
	if _, err := q.Explain("e", "t", "p", "", "SELECT * FROM nuevo", false); err != nil {
		t.Errorf("BUG Explain dentro de la transacción: %v", err)
	}
	for _, s := range []string{"VACUUM", "PRAGMA journal_mode=WAL", "SELECT * FROM no_existe"} {
		r := run(s)
		t.Logf("%q dentro de la transacción: error=%q lost=%v estado=%+v", s, r.Error, r.TxLost, q.TxState("t"))
		if r.TxLost {
			t.Errorf("BUG %q hizo creer que la transacción se perdió", s)
		}
	}
	if !q.TxState("t").Active {
		t.Fatal("BUG la transacción desapareció tras errores normales")
	}
	if err := q.Rollback("t"); err != nil {
		t.Fatal(err)
	}
	if n := sqCount(t, db); n != 0 {
		t.Errorf("BUG el Rollback dejó %d fila(s)", n)
	}
	if _, err := db.Exec("SELECT * FROM nuevo"); err == nil {
		t.Errorf("BUG el DDL de la transacción no se revirtió (SQLite lo permite)")
	}
}

// Scripts de SQLite hostiles: triggers, cadenas con punto y coma, PRAGMA que devuelven filas, varias sentencias con error.
func TestChaosSQLiteScripts(t *testing.T) {
	q, db, _ := sqliteSvc(t)
	script := `CREATE TABLE log (m TEXT);
CREATE TRIGGER tg AFTER INSERT ON t BEGIN INSERT INTO log VALUES ('a;b'); INSERT INTO log VALUES (CASE WHEN new.id > 1 THEN 'big' ELSE 'small' END); END;
INSERT INTO t VALUES (1);
INSERT INTO t VALUES (5);
SELECT m FROM log ORDER BY rowid;
PRAGMA table_info(t);
INSERT INTO t VALUES (1);
SELECT 'no llega'`
	res, _ := q.Execute("q", "", "p", "", script, false)
	if res.ErrorStmt != 7 {
		t.Fatalf("BUG la sentencia que falla es la 7 (clave duplicada): stmt=%d err=%q", res.ErrorStmt, res.Error)
	}
	var rows, pragma *QueryResult
	for i := range res.Results {
		r := &res.Results[i].Result
		if r.IsQuery && len(r.Columns) == 1 && r.Columns[0] == "m" {
			rows = r
		}
		if r.IsQuery && len(r.Columns) > 1 {
			pragma = r
		}
	}
	if rows == nil || len(rows.Rows) != 4 {
		t.Errorf("BUG el trigger no se creó/ejecutó como se esperaba: %+v", rows)
	}
	if pragma == nil || len(pragma.Rows) != 1 {
		t.Errorf("BUG PRAGMA table_info no devolvió su fila: %+v", pragma)
	}
	if sqCount(t, db) != 2 {
		t.Errorf("BUG filas en t: %d", sqCount(t, db))
	}
	_ = strings.TrimSpace
}

// PRAGMA foreign_keys = OFF no debe quedarse en la conexión del pool.
func TestChaosSQLitePragmaLeak(t *testing.T) {
	q, db, _ := sqliteSvc(t)
	db.SetMaxOpenConns(1)
	q.Execute("q", "", "p", "", "PRAGMA foreign_keys = OFF", false)
	res, _ := q.Execute("q", "", "p", "", "PRAGMA foreign_keys", false)
	if got := res.Results[0].Result.Rows[0][0]; got != int64(1) {
		t.Errorf("BUG PRAGMA foreign_keys = OFF se filtró a otra ejecución: %v", got)
	}
}

// TxState lo llama la interfaz mientras una ejecución actualiza el contador de sentencias: sin sincronizar, es una carrera.
func TestChaosTxStateRace(t *testing.T) {
	q, _, _ := sqliteSvc(t)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				q.TxState("t")
				q.OpenTxCount()
			}
		}
	}()
	for i := 0; i < 200; i++ {
		q.Execute("q", "t", "p", "", "INSERT OR IGNORE INTO t VALUES (1); SELECT * FROM no_existe", true)
	}
	close(stop)
	wg.Wait()
	q.Rollback("t")
}
