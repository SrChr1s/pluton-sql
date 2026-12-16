//go:build integration

package service

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SrChr1s/pluton-sql/internal/config"
)

type chaosEngine struct {
	name string
	p    config.ConnectionProfile
	ddl  string
	// begin abre una transacción en SQL; killSQL recibe el id de sesión.
	begin, sessionIDSQL, killFmt, sleepSQL string
}

var chaosEngines = []chaosEngine{
	{"postgres", config.ConnectionProfile{Driver: "postgres", Host: "127.0.0.1", Port: 15432, User: "pluton", Database: "pluton", SSLMode: "disable"},
		`CREATE TABLE chaos_t (id int PRIMARY KEY)`, "BEGIN", "SELECT pg_backend_pid()", "SELECT pg_terminate_backend(%v)", "SELECT pg_sleep(30)"},
	{"mysql", config.ConnectionProfile{Driver: "mysql", Host: "127.0.0.1", Port: 13306, User: "pluton", Database: "pluton"},
		`CREATE TABLE chaos_t (id INT PRIMARY KEY) ENGINE=InnoDB`, "START TRANSACTION", "SELECT CONNECTION_ID()", "KILL %v", "SELECT SLEEP(30)"},
	{"mssql", config.ConnectionProfile{Driver: "mssql", Host: "127.0.0.1", Port: 11433, User: "sa", Database: "master"},
		`CREATE TABLE chaos_t (id INT PRIMARY KEY)`, "BEGIN TRAN", "SELECT @@SPID", "KILL %v", "WAITFOR DELAY '00:00:30'"},
}

func chaosSetup(t *testing.T, e chaosEngine) (*QueryService, *sql.DB, *sql.DB) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	db, d := openOrSkip(t, ctx, e.name, e.p)
	t.Cleanup(func() { go db.Close() })         // si una goroutine quedó colgada, Close esperaría para siempre
	other, _ := openOrSkip(t, ctx, e.name, e.p) // una segunda conexión independiente: la «vista de fuera»
	t.Cleanup(func() { other.Close() })
	other.Exec(`DROP TABLE IF EXISTS chaos_t`)
	if _, err := other.Exec(e.ddl); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Exec(`DROP TABLE IF EXISTS chaos_t`) })
	// Se ejecuta la primera: cierra lo que un test haya dejado abierto en db (un BEGIN huérfano bloquea el DROP de arriba).
	t.Cleanup(func() {
		done := make(chan struct{})
		go func() { defer close(done); db.SetMaxOpenConns(1); db.Exec("ROLLBACK") }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	})
	return NewQueryService(fakePools{db, d}, nil), db, other
}

func chaosCount(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM chaos_t`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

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

func forEngines(t *testing.T, f func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB)) {
	for _, e := range chaosEngines {
		t.Run(e.name, func(t *testing.T) {
			q, db, other := chaosSetup(t, e)
			f(t, e, q, db, other)
		})
	}
}

// BEGIN a mano en modo automático: la conexión vuelve al pool con la transacción abierta y la siguiente
// ejecución (otra pestaña, otra cosa) cae dentro de ella.
func TestChaosAutoModeLeaksTransaction(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		db.SetMaxOpenConns(1) // fuerza a reutilizar la misma conexión, como pasa a menudo con el pool
		if res, err := q.Execute("q", "", "p", "", e.begin+"; INSERT INTO chaos_t VALUES (1)", false); err != nil || res.Error != "" {
			t.Fatalf("%v %+v", err, res)
		}
		// Una ejecución posterior e independiente (modo automático) ve la fila sin confirmar: sigue dentro de la transacción.
		res, _ := q.Execute("q", "", "p", "", "SELECT count(*) FROM chaos_t", false)
		inApp := fmt.Sprint(res.Results[0].Result.Rows[0][0])
		if e.name == "mssql" {
			return // SQL Server reinicia la sesión al devolver la conexión
		}
		if outside := chaosCount(t, other); inApp != fmt.Sprint(outside) {
			t.Errorf("BUG el modo automático dejó una transacción abierta en el pool: la app ve %s fila(s), el resto de conexiones %d", inApp, outside)
		}
	})
}

// SET de sesión que se filtra a ejecuciones posteriores.
func TestChaosSessionStateLeaks(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		db.SetMaxOpenConns(1)
		set, probe, def := "", "", ""
		switch e.name {
		case "postgres":
			set, probe, def = "SET search_path TO pg_catalog", "SELECT current_schema()", "public"
		case "mysql":
			set, probe, def = "SET @chaos = 5", "SELECT @chaos", "<nil>"
		case "mssql":
			set, probe, def = "SET DATEFIRST 3", "SELECT @@DATEFIRST", "7"
		}
		q.Execute("q", "", "p", "", set, false)
		res, _ := q.Execute("q", "", "p", "", probe, false)
		if got := fmt.Sprint(res.Results[0].Result.Rows[0][0]); got != def {
			t.Errorf("BUG %s: el estado de sesión se filtró a otra ejecución: %q (por defecto %q)", set, got, def)
		}
	})
}

// COMMIT / ROLLBACK escritos por el usuario dentro de una transacción manual: la app y el servidor discrepan.
func TestChaosUserCommitInsideManualTx(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		q.Execute("q", "t", "p", "", "INSERT INTO chaos_t VALUES (1)", true)
		res, err := q.Execute("q", "t", "p", "", "COMMIT; INSERT INTO chaos_t VALUES (2)", true)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("tras COMMIT del usuario: error=%q estado=%+v", res.Error, q.TxState("t"))
		rbErr := q.Rollback("t")
		outside := chaosCount(t, other)
		t.Logf("Rollback de la app: err=%v; filas visibles fuera=%d", rbErr, outside)
		if outside != 0 && rbErr == nil {
			t.Errorf("BUG la app dice «Rollback hecho» pero quedan %d fila(s) confirmadas (COMMIT del usuario dentro de la transacción manual)", outside)
		}
	})
}

// Sentencias que devuelven filas pero no empiezan por SELECT.
func TestChaosRowsDiscarded(t *testing.T) {
	cases := map[string][]struct{ name, sql string }{
		"postgres": {{"RETURNING", "INSERT INTO chaos_t VALUES (7) RETURNING id"}},
		"mysql":    {{"CALL", "DROP PROCEDURE IF EXISTS chaos_p;\nDELIMITER //\nCREATE PROCEDURE chaos_p() BEGIN SELECT 41; END//\nDELIMITER ;\nCALL chaos_p()"}},
		"mssql": {
			{"DECLARE", "DECLARE @x INT = 5; SELECT @x AS v"},
			{"SET NOCOUNT", "SET NOCOUNT ON; SELECT 1 AS v"},
			{"EXEC", "EXEC sp_who"},
			{"OUTPUT", "INSERT INTO chaos_t OUTPUT inserted.id VALUES (7)"},
		},
	}
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		for _, c := range cases[e.name] {
			res, err := q.Execute("q", "", "p", "", c.sql, false)
			if err != nil || res.Error != "" {
				t.Errorf("%s: %v %q", c.name, err, res.Error)
				continue
			}
			got := false
			for _, r := range res.Results {
				got = got || r.Result.IsQuery
			}
			if !got {
				t.Errorf("BUG %s: la sentencia devolvió filas y la app las descartó: %+v", c.name, res.Results)
			}
		}
	})
}

// EXPLAIN ANALYZE de un SELECT que escribe por dentro (una función): debería quedar revertido.
func TestChaosExplainAnalyzeSideEffects(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		var fn string
		switch e.name {
		case "postgres":
			other.Exec(`DROP FUNCTION IF EXISTS chaos_f()`)
			if _, err := other.Exec(`CREATE FUNCTION chaos_f() RETURNS int LANGUAGE sql AS $$ INSERT INTO chaos_t VALUES (99) RETURNING id $$`); err != nil {
				t.Fatal(err)
			}
			defer other.Exec(`DROP FUNCTION IF EXISTS chaos_f()`)
			fn = "SELECT chaos_f()"
		case "mssql":
			other.Exec(`DROP FUNCTION IF EXISTS chaos_proc`)
			other.Exec(`DROP PROCEDURE IF EXISTS chaos_proc`)
			if _, err := other.Exec(`CREATE PROCEDURE chaos_proc AS INSERT INTO chaos_t VALUES (99)`); err != nil {
				t.Fatal(err)
			}
			defer other.Exec(`DROP PROCEDURE IF EXISTS chaos_proc`)
			fn = "EXEC chaos_proc"
		default:
			t.Skip("MySQL no puede revertir un ANALYZE")
		}
		_, err := q.Explain("q", "", "p", "", fn, true)
		t.Logf("Explain(analyze) %q: err=%v", fn, err)
		if n := chaosCount(t, other); n != 0 {
			t.Errorf("BUG el ANALYZE de %q escribió y no se revirtió: %d fila(s) permanecen", fn, n)
		}
	})
}

// Entradas absurdas para EXPLAIN: no deben colgar ni dejar la conexión en un estado raro.
func TestChaosExplainWeirdInputs(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		db.SetMaxOpenConns(1)
		for _, in := range []string{
			"", "-- solo un comentario", "SELECT 1; SELECT 2", "EXPLAIN SELECT 1", "DROP TABLE chaos_t", "SELECT * FROM no_existe_xyz",
			"SELECT 1 -- comentario final", "/* a */ SELECT 1", "COMMIT", "SELECT 1;", "SELECT '", "(", "BEGIN", "SELECT 1\nGO\nSELECT 2",
		} {
			for _, analyze := range []bool{false, true} {
				func() {
					defer func() {
						if r := recover(); r != nil {
							t.Errorf("BUG pánico en Explain(%q, %v): %v", in, analyze, r)
						}
					}()
					plan, err := q.Explain("q", "", "p", "", in, analyze)
					switch {
					case err != nil && strings.TrimSpace(err.Error()) == "":
						t.Errorf("BUG Explain(%q, %v): error con mensaje vacío", in, analyze)
					case err == nil && plan == nil:
						t.Errorf("BUG Explain(%q, %v): ni plan ni error", in, analyze)
					}
				}()
			}
		}
		// El EXPLAIN de un DROP no debe ejecutarlo.
		q.Explain("q", "", "p", "", "DROP TABLE chaos_t", false)
		q.Explain("q", "", "p", "", "DROP TABLE chaos_t", true)
		var n int
		if err := other.QueryRow(`SELECT count(*) FROM chaos_t`).Scan(&n); err != nil {
			t.Errorf("BUG el EXPLAIN de un DROP TABLE borró la tabla: %v", err)
		}
		// Tras tanta basura, una consulta normal sigue devolviendo datos (y no un plan).
		res, err := q.Execute("q", "", "p", "", "SELECT 41 + 1 AS v", false)
		if err != nil || res.Error != "" || len(res.Results) != 1 || fmt.Sprint(res.Results[0].Result.Rows[0][0]) != "42" {
			t.Errorf("BUG la conexión quedó en un estado raro tras los EXPLAIN: %v %+v", err, res)
		}
	})
}

// Conexión muerta (el servidor mata la sesión) con una transacción manual abierta.
func TestChaosKilledConnection(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		res, err := q.Execute("q", "t", "p", "", e.sessionIDSQL, true)
		if err != nil || res.Error != "" {
			t.Fatalf("%v %+v", err, res)
		}
		id := res.Results[0].Result.Rows[0][0]
		q.Execute("q", "t", "p", "", "INSERT INTO chaos_t VALUES (1)", true)
		if _, err := other.Exec(fmt.Sprintf(e.killFmt, id)); err != nil {
			t.Fatalf("kill: %v", err)
		}
		time.Sleep(300 * time.Millisecond)

		within(t, 15*time.Second, "Execute sobre una conexión muerta", func() {
			res, err = q.Execute("q", "t", "p", "", "INSERT INTO chaos_t VALUES (2)", true)
		})
		if err != nil {
			t.Fatalf("Execute devolvió error de Go: %v", err)
		}
		t.Logf("tras kill: error=%q txLost=%v estado=%+v", res.Error, res.TxLost, q.TxState("t"))
		if res.Error == "" {
			t.Errorf("BUG el INSERT en una conexión muerta no dio error")
		}
		if !res.TxLost || q.TxState("t").Active {
			t.Errorf("BUG la transacción perdida no se detectó: TxLost=%v estado=%+v", res.TxLost, q.TxState("t"))
		}
		// La pestaña debe poder volver a trabajar: nueva transacción y Commit.
		if r, err := q.Execute("q", "t", "p", "", "INSERT INTO chaos_t VALUES (3)", true); err != nil || r.Error != "" {
			t.Errorf("BUG tras perder la conexión la pestaña no se recupera: %v %+v", err, r)
		} else if err := q.Commit("t"); err != nil {
			t.Errorf("BUG Commit tras recuperarse: %v", err)
		}
		if n := chaosCount(t, other); n != 1 {
			t.Errorf("BUG filas finales = %d, want 1 (solo la tercera)", n)
		}
	})
}

// Matar la sesión y pulsar Commit / Rollback sin haber ejecutado nada más.
func TestChaosKilledThenCommit(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		for _, commit := range []bool{true, false} {
			res, _ := q.Execute("q", "t", "p", "", e.sessionIDSQL, true)
			id := res.Results[0].Result.Rows[0][0]
			other.Exec(fmt.Sprintf(e.killFmt, id))
			time.Sleep(300 * time.Millisecond)
			var err error
			within(t, 15*time.Second, "Commit/Rollback sobre una sesión muerta", func() {
				if commit {
					err = q.Commit("t")
				} else {
					err = q.Rollback("t")
				}
			})
			t.Logf("commit=%v sobre sesión muerta: err=%v estado=%+v", commit, err, q.TxState("t"))
			if q.TxState("t").Active {
				t.Errorf("BUG la transacción sigue «activa» tras Commit/Rollback=%v sobre una sesión muerta", commit)
			}
		}
	})
}

// Cancelar una consulta larga dentro de una transacción manual: ¿en qué estado queda?
func TestChaosCancelInsideTx(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		q.Execute("q", "t", "p", "", "INSERT INTO chaos_t VALUES (1)", true)
		var res *ExecResult
		var wg sync.WaitGroup
		wg.Add(1)
		start := time.Now()
		go func() {
			defer wg.Done()
			res, _ = q.Execute("long", "t", "p", "", e.sleepSQL, true)
		}()
		time.Sleep(700 * time.Millisecond)
		q.Cancel("long")
		within(t, 15*time.Second, "Execute tras Cancel dentro de una transacción manual", wg.Wait)
		if time.Since(start) > 10*time.Second {
			t.Errorf("BUG la cancelación tardó %v", time.Since(start))
		}
		st := q.TxState("t")
		t.Logf("tras cancelar: error=%q txLost=%v estado=%+v", res.Error, res.TxLost, st)
		if res.Error == "" {
			t.Errorf("BUG cancelar no produjo error")
		}
		// Sea cual sea el estado, el siguiente paso debe ser coherente: Commit/Rollback funcionan o la transacción ya no existe.
		if st.Active {
			if err := q.Rollback("t"); err != nil {
				t.Errorf("BUG Rollback tras cancelar: %v", err)
			}
		}
		if q.TxState("t").Active {
			t.Errorf("BUG sigue activa tras Rollback")
		}
		if n := chaosCount(t, other); n != 0 {
			t.Errorf("BUG quedaron %d filas tras cancelar y revertir", n)
		}
	})
}

// Dos ejecuciones simultáneas en la misma pestaña manual, y Commit mientras hay una consulta en curso.
func TestChaosConcurrentOnSameTab(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		done := make(chan struct{})
		go func() {
			defer close(done)
			var wg sync.WaitGroup
			for i := 0; i < 8; i++ {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					q.Execute(fmt.Sprintf("c%d", i), "t", "p", "", fmt.Sprintf("INSERT INTO chaos_t VALUES (%d)", i), true)
				}(i)
			}
			wg.Add(1)
			go func() { defer wg.Done(); time.Sleep(20 * time.Millisecond); q.Commit("t") }()
			wg.Wait()
		}()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Fatal("BUG interbloqueo: ejecuciones simultáneas en la misma pestaña")
		}
		q.Rollback("t") // por si quedó una abierta
		t.Logf("filas confirmadas: %d (cualquier valor entre 0 y 8 es coherente)", chaosCount(t, other))
	})
}

// Límites: muchos resultados, muchas sentencias, celdas gigantes.
func TestChaosLimits(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		var sb strings.Builder
		for i := 0; i < 25; i++ {
			sb.WriteString("SELECT 1 AS a;\n")
		}
		script := sb.String()
		if e.name == "mssql" {
			script = strings.ReplaceAll(script, ";\n", "\nGO\n")
		}
		res, _ := q.Execute("q", "", "p", "", script, false)
		omitted := 0
		for _, r := range res.Results {
			if r.Result.Omitted {
				omitted++
			}
		}
		if len(res.Results) != 25 || omitted != 5 {
			t.Errorf("BUG 25 SELECT: %d resultados, %d omitidos (esperaba 25 y 5)", len(res.Results), omitted)
		}

		// 3000 sentencias triviales.
		var big strings.Builder
		for i := 0; i < 3000; i++ {
			fmt.Fprintf(&big, "INSERT INTO chaos_t VALUES (%d);\n", i)
		}
		bs := big.String()
		if e.name == "mssql" {
			bs = strings.ReplaceAll(bs, ";\n", "\nGO\n")
		}
		t0 := time.Now()
		res, _ = q.Execute("q", "", "p", "", bs, false)
		t.Logf("3000 INSERT: %v, error=%q, resultados=%d", time.Since(t0), res.Error, len(res.Results))
		if res.Error != "" {
			t.Errorf("BUG 3000 INSERT: %s", res.Error)
		}

		// Una celda de texto enorme viaja entera a la interfaz.
		huge := "SELECT repeat('x', 30000000) AS h"
		switch e.name {
		case "mysql":
			huge = "SELECT REPEAT('x', 30000000) AS h"
		case "mssql":
			huge = "SELECT REPLICATE(CAST('x' AS varchar(max)), 30000000) AS h"
		}
		res, _ = q.Execute("q", "", "p", "", huge, false)
		if res.Error == "" {
			if s, _ := res.Results[0].Result.Rows[0][0].(string); len(s) > 2<<20 {
				t.Errorf("BUG una celda de %d MB se envía íntegra a la interfaz (sin recorte)", len(s)>>20)
			}
		} else {
			t.Logf("celda enorme: %s", res.Error)
		}
	})
}

// Posiciones del error con caracteres de varios bytes y CRLF.
func TestChaosErrorOffsets(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		sep := ";\r\n"
		if e.name == "mssql" {
			sep = "\r\nGO\r\n"
		}
		script := "SELECT '😀ñ' AS a" + sep + "SELECT * FROM no_existe_xyz"
		res, _ := q.Execute("q", "", "p", "", script, false)
		units := 0
		for _, r := range script[:strings.Index(script, "SELECT * FROM")] {
			if r >= 0x10000 {
				units += 2
			} else {
				units++
			}
		}
		if res.ErrorStmt != 2 || res.ErrorFrom != units {
			t.Errorf("BUG error en la sentencia 2 con emoji y CRLF: stmt=%d from=%d (esperaba UTF-16 %d) %q", res.ErrorStmt, res.ErrorFrom, units, res.Error)
		}
	})
}

// Cargar más: sin duplicados ni huecos, y comportamientos raros.
func TestChaosFetchMore(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		for i := 0; i < 2500; i += 500 { // 2500 filas, de 500 en 500
			var vs []string
			for j := i; j < i+500; j++ {
				vs = append(vs, fmt.Sprintf("(%d)", j))
			}
			if _, err := other.Exec("INSERT INTO chaos_t VALUES " + strings.Join(vs, ",")); err != nil {
				t.Fatal(err)
			}
		}
		const sel = "SELECT id FROM chaos_t ORDER BY id"
		res, _ := q.Execute("q", "", "p", "", sel, false)
		r := res.Results[0]
		if !r.Result.Truncated || !r.Reloadable {
			t.Fatalf("debía estar truncado y ser recargable: %+v", r.Reloadable)
		}
		seen := map[string]bool{}
		for _, row := range r.Result.Rows {
			seen[fmt.Sprint(row[0])] = true
		}
		off := len(r.Result.Rows)
		for off < 2500 {
			more, err := q.FetchMore("f", "", "p", "", sel, off, 1000)
			if err != nil {
				t.Fatalf("FetchMore(%d): %v", off, err)
			}
			if len(more.Rows) == 0 {
				break
			}
			for _, row := range more.Rows {
				k := fmt.Sprint(row[0])
				if seen[k] {
					t.Errorf("BUG fila duplicada %s", k)
				}
				seen[k] = true
			}
			off += len(more.Rows)
		}
		if len(seen) != 2500 {
			t.Errorf("BUG %d filas distintas tras cargar todo, want 2500", len(seen))
		}
		// Más allá del final, offset gigante, límites no válidos.
		if m, err := q.FetchMore("f", "", "p", "", sel, 100000, 10); err == nil && m != nil && len(m.Rows) != 0 {
			t.Errorf("BUG filas más allá del final")
		}
		for _, bad := range [][2]int{{-1, 10}, {0, 0}, {0, -5}, {1 << 40, 1}} {
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("BUG pánico FetchMore%v: %v", bad, r)
					}
				}()
				q.FetchMore("f", "", "p", "", sel, bad[0], bad[1])
			}()
		}
		// Sentencias que no se deben re-ejecutar.
		for _, s := range []string{"DELETE FROM chaos_t", "SELECT 1; DELETE FROM chaos_t", "INSERT INTO chaos_t VALUES (-1)", ""} {
			if _, err := q.FetchMore("f", "", "p", "", s, 0, 10); err == nil {
				t.Errorf("BUG FetchMore aceptó %q", s)
			}
		}
		if n := chaosCount(t, other); n != 2500 {
			t.Errorf("BUG FetchMore modificó datos: %d filas", n)
		}
	})
}

// Cerrar la pestaña (Rollback) mientras corre una consulta larga dentro de su transacción: el frontend hace
// Rollback y solo después Cancel.
func TestChaosRollbackWhileRunning(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		q.Execute("q", "t", "p", "", "INSERT INTO chaos_t VALUES (1)", true)
		go q.Execute("long", "t", "p", "", e.sleepSQL, true)
		time.Sleep(500 * time.Millisecond)
		t0 := time.Now()
		var err error
		within(t, 40*time.Second, "Rollback con una consulta en curso", func() { err = q.Rollback("t") })
		if d := time.Since(t0); d > 3*time.Second {
			t.Errorf("BUG Rollback con una consulta en curso tarda %v (espera a que termine la consulta; la app cierra la pestaña y cancela después)", d.Round(time.Second))
		}
		_ = err
		q.Cancel("long")
	})
}

// Un EXPLAIN con error dentro de una transacción manual: ¿la deja abortada sin avisar?
func TestChaosExplainErrorInsideTx(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		q.Execute("q", "t", "p", "", "INSERT INTO chaos_t VALUES (1)", true)
		_, err := q.Explain("x", "t", "p", "", "SELECT * FROM no_existe_xyz", false)
		if err == nil {
			t.Fatal("debía fallar")
		}
		st := q.TxState("t")
		res, _ := q.Execute("q", "t", "p", "", "SELECT count(*) FROM chaos_t", true)
		t.Logf("estado=%+v; siguiente SELECT: error=%q", st, res.Error)
		if res.Error != "" {
			t.Errorf("BUG un EXPLAIN fallido abortó la transacción del usuario (%s) y el estado dice Failed=%v", e.name, st.Failed)
		}
		q.Rollback("t")
	})
}

// FetchMore con la transacción de la pestaña perdida: lee fuera de ella en silencio.
func TestChaosFetchMoreAfterTxGone(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		var vs []string
		for j := 0; j < 1500; j++ {
			vs = append(vs, fmt.Sprintf("(%d)", j))
		}
		other.Exec("INSERT INTO chaos_t VALUES " + strings.Join(vs[:500], ","))
		other.Exec("INSERT INTO chaos_t VALUES " + strings.Join(vs[500:1000], ","))
		other.Exec("INSERT INTO chaos_t VALUES " + strings.Join(vs[1000:], ","))
		q.Execute("q", "t", "p", "", "DELETE FROM chaos_t WHERE id >= 1400", true) // dentro de la tx: 1400 filas visibles
		res, _ := q.Execute("q", "t", "p", "", "SELECT id FROM chaos_t ORDER BY id", true)
		if len(res.Results) == 0 {
			t.Fatalf("%+v", res)
		}
		have := len(res.Results[0].Result.Rows)
		q.Rollback("t") // la transacción desaparece (cierre de conexión, etc.)
		more, err := q.FetchMore("f", "t", "p", "", "SELECT id FROM chaos_t ORDER BY id", have, 1000)
		t.Logf("FetchMore tras perderse la tx: err=%v filas=%d (en la tx había 1400; fuera 1500)", err, func() int {
			if more != nil {
				return len(more.Rows)
			}
			return -1
		}())
	})
}

// Cuerpos con «;» pegados tal cual, sin $$ ni DELIMITER: se ejecutan de verdad.
func TestChaosCompoundBodies(t *testing.T) {
	scripts := map[string]string{
		"postgres": "DROP FUNCTION IF EXISTS chaos_atomic();\nCREATE FUNCTION chaos_atomic() RETURNS int LANGUAGE sql BEGIN ATOMIC INSERT INTO chaos_t VALUES (1); SELECT 7; END;\nSELECT chaos_atomic() AS v;\nDROP FUNCTION chaos_atomic()",
		"mysql":    "DROP PROCEDURE IF EXISTS chaos_proc;\nCREATE PROCEDURE chaos_proc() BEGIN IF 1 = 1 THEN INSERT INTO chaos_t VALUES (1); END IF; SELECT CASE WHEN 1 THEN 7 END AS v; END;\nCALL chaos_proc();\nDROP PROCEDURE chaos_proc",
	}
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		script, ok := scripts[e.name]
		if !ok {
			t.Skip("sin caso")
		}
		res, err := q.Execute("q", "", "p", "", script, false)
		if err != nil || res.Error != "" {
			t.Fatalf("BUG el cuerpo no se ejecutó: %v %q (sentencia %d: %.80s)", err, res.Error, res.ErrorStmt, res.ErrorSQL)
		}
		if n := chaosCount(t, other); n != 1 {
			t.Errorf("BUG el cuerpo no insertó la fila: %d", n)
		}
	})
}

// Un script rechazado por llevar COMMIT en modo manual no abre ninguna transacción.
func TestChaosRejectedScriptOpensNoTx(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		res, err := q.Execute("q", "t", "p", "", "INSERT INTO chaos_t VALUES (1); COMMIT", true)
		if err != nil || res.Error == "" || res.ErrorStmt != 2 {
			t.Fatalf("debía rechazarse en la sentencia 2: %v %+v", err, res)
		}
		if q.TxState("t").Active {
			t.Errorf("BUG el script rechazado abrió una transacción")
		}
		if n := chaosCount(t, other); n != 0 {
			t.Errorf("BUG se ejecutó algo de un script rechazado: %d fila(s)", n)
		}
	})
}
