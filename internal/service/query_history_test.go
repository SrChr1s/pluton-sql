package service

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
)

type rec struct {
	profile, database, sql, err string
	ms, rows                    int64
	isQuery                     bool
}

type fakeRecorder struct{ got []rec }

func (f *fakeRecorder) Record(profile, database, sql string, ms, rows int64, isQuery bool, errMsg string) {
	f.got = append(f.got, rec{profile, database, sql, errMsg, ms, rows, isQuery})
}

func TestQueryServiceRecordsHistory(t *testing.T) {
	_, db := newData(t)
	r := &fakeRecorder{}
	q := NewQueryService(fakePools{db, mustDialect(t)}, r)

	if _, err := q.Execute("q1", "", "p", "main", "SELECT * FROM items WHERE id <= 3", false); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Execute("q2", "", "p", "main", "UPDATE items SET qty = 9 WHERE id <= 4", false); err != nil {
		t.Fatal(err)
	}
	if res, err := q.Execute("q3", "", "p", "main", "SELEC mal", false); err != nil || res.Error == "" {
		t.Fatalf("el SQL inválido debía fallar dentro del resultado: %v %+v", err, res)
	}
	if len(r.got) != 3 {
		t.Fatalf("se esperaban 3 registros (éxito, éxito y error), hay %d: %+v", len(r.got), r.got)
	}
	if g := r.got[0]; g.rows != 3 || !g.isQuery || g.err != "" || g.profile != "p" || g.database != "main" {
		t.Errorf("SELECT: %+v", g)
	}
	if g := r.got[1]; g.rows != 4 || g.isQuery || g.err != "" {
		t.Errorf("UPDATE (filas afectadas): %+v", g)
	}
	if g := r.got[2]; g.err == "" || g.sql != "SELEC mal" {
		t.Errorf("los errores también se registran: %+v", g)
	}
}

func TestQueryServiceWorksWithoutRecorder(t *testing.T) {
	_, db := newData(t)
	q := NewQueryService(fakePools{db, mustDialect(t)}, nil)
	res, err := q.Execute("q", "", "p", "", "SELECT 1", false)
	if err != nil || len(res.Results) != 1 || len(res.Results[0].Result.Rows) != 1 {
		t.Errorf("sin Recorder debe funcionar igual: %v %+v", err, res)
	}
}

func TestExecuteRunsEachStatement(t *testing.T) {
	_, db := newData(t)
	r := &fakeRecorder{}
	q := NewQueryService(fakePools{db, mustDialect(t)}, r)

	script := "SELECT id FROM items WHERE id <= 2;\nUPDATE items SET qty = 1 WHERE id <= 3;\n  SELECT 'é;' AS x; SELECT 3"
	res, err := q.Execute("q", "", "p", "", script, false)
	if err != nil || res.Error != "" {
		t.Fatalf("%v %+v", err, res)
	}
	if res.StmtTotal != 4 || len(res.Results) != 4 {
		t.Fatalf("se esperaban 4 resultados: %+v", res)
	}
	if g := res.Results[0].Result; !g.IsQuery || len(g.Rows) != 2 {
		t.Errorf("SELECT: %+v", g)
	}
	if g := res.Results[1].Result; g.IsQuery || g.RowsAffected != 3 {
		t.Errorf("UPDATE: %+v", g)
	}
	if res.Results[2].SQL != "SELECT 'é;' AS x" {
		t.Errorf("SQL de la tercera: %q", res.Results[2].SQL)
	}
	// From está en unidades UTF-16: el texto anterior a la cuarta sentencia lleva una «é» (1 unidad, 2 bytes).
	if want := len([]rune(script[:strings.Index(script, "SELECT 3")])); res.Results[3].From != want {
		t.Errorf("From = %d, want %d", res.Results[3].From, want)
	}
	// Una sola entrada de historial por ejecución, con las filas del último resultado.
	if len(r.got) != 1 || !r.got[0].isQuery || r.got[0].rows != 1 || r.got[0].sql != script {
		t.Errorf("historial: %+v", r.got)
	}
}

func TestExecuteKeepsResultsBeforeTheError(t *testing.T) {
	_, db := newData(t)
	r := &fakeRecorder{}
	q := NewQueryService(fakePools{db, mustDialect(t)}, r)

	script := "SELECT 1;\nSELEC mal;\nSELECT 3"
	res, err := q.Execute("q", "", "p", "", script, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Error == "" || res.ErrorStmt != 2 || res.ErrorSQL != "SELEC mal" || res.ErrorFrom != strings.Index(script, "SELEC mal") {
		t.Errorf("error: %+v", res)
	}
	if len(res.Results) != 1 || res.StmtTotal != 3 {
		t.Errorf("debe conservar el resultado previo y no ejecutar el posterior: %+v", res)
	}
	if len(r.got) != 1 || r.got[0].err == "" {
		t.Errorf("historial: %+v", r.got)
	}
}

func TestExecuteSharesOneConnection(t *testing.T) {
	_, db := newData(t)
	q := NewQueryService(fakePools{db, mustDialect(t)}, nil)
	// Las tablas temporales viven en la conexión: solo se ven si todo el script usa la misma.
	res, err := q.Execute("q", "", "p", "", "CREATE TEMP TABLE tmp (a INT); INSERT INTO tmp VALUES (7); SELECT a FROM tmp", false)
	if err != nil || res.Error != "" || len(res.Results) != 3 {
		t.Fatalf("%v %+v", err, res)
	}
	if got := res.Results[2].Result.Rows[0][0]; got != int64(7) {
		t.Errorf("a = %v", got)
	}
}

func TestExecuteOmitsRowsPastTheLimit(t *testing.T) {
	_, db := newData(t)
	q := NewQueryService(fakePools{db, mustDialect(t)}, nil)
	res, err := q.Execute("q", "", "p", "", strings.Repeat("SELECT 1;", maxKeptResults+3), false)
	if err != nil || res.Error != "" || len(res.Results) != maxKeptResults+3 {
		t.Fatalf("%v %+v", err, res)
	}
	if res.Results[maxKeptResults-1].Result.Omitted || !res.Results[maxKeptResults].Result.Omitted {
		t.Error("los resultados a partir del límite deben marcarse como omitidos")
	}
	if got := res.Results[maxKeptResults].Result; len(got.Rows) != 0 || len(got.Columns) != 1 {
		t.Errorf("el omitido conserva las columnas y no las filas: %+v", got)
	}
}

func bigTable(t *testing.T, n int) (*QueryService, *sql.DB) {
	t.Helper()
	_, db := newData(t)
	if _, err := db.Exec("CREATE TABLE big (n INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(fmt.Sprintf("WITH RECURSIVE c(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM c WHERE n < %d) INSERT INTO big SELECT n FROM c", n)); err != nil {
		t.Fatal(err)
	}
	return NewQueryService(fakePools{db, mustDialect(t)}, nil), db
}

func TestFetchMorePagesThroughAResult(t *testing.T) {
	q, _ := bigTable(t, 2500)
	res, err := q.Execute("q", "", "p", "", "SELECT n FROM big ORDER BY n", false)
	if err != nil || res.Error != "" {
		t.Fatalf("%v %+v", err, res)
	}
	first := res.Results[0]
	if !first.Result.Truncated || !first.Reloadable || len(first.Result.Rows) != DefaultRowLimit {
		t.Fatalf("el primer tramo debe quedar truncado y recargable: %+v", first.Reloadable)
	}

	more, err := q.FetchMore("f1", "", "p", "", first.SQL, 1000, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(more.Rows) != 1000 || !more.Truncated || more.Rows[0][0] != int64(1001) || more.Rows[999][0] != int64(2000) {
		t.Errorf("segundo tramo: %d filas, truncado=%v, primera=%v", len(more.Rows), more.Truncated, more.Rows[0][0])
	}
	last, err := q.FetchMore("f2", "", "p", "", first.SQL, 2000, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(last.Rows) != 500 || last.Truncated || last.Rows[499][0] != int64(2500) {
		t.Errorf("último tramo: %d filas, truncado=%v", len(last.Rows), last.Truncated)
	}
	if len(last.Columns) != 1 {
		t.Errorf("columnas: %v", last.Columns)
	}
	// Más allá del final: vacío, sin error.
	if end, err := q.FetchMore("f3", "", "p", "", first.SQL, 5000, 1000); err != nil || len(end.Rows) != 0 {
		t.Errorf("después del final: %v %+v", err, end)
	}
}

func TestFetchMoreRefusesWrites(t *testing.T) {
	q, db := bigTable(t, 10)
	for _, sqlText := range []string{"DELETE FROM big", "SELECT 1; SELECT 2", "UPDATE big SET n = 0"} {
		if _, err := q.FetchMore("f", "", "p", "", sqlText, 0, 10); err == nil {
			t.Errorf("%q debía rechazarse", sqlText)
		}
	}
	var n int
	db.QueryRow("SELECT count(*) FROM big").Scan(&n)
	if n != 10 {
		t.Errorf("no debe haber escrito nada: %d filas", n)
	}
	if _, err := q.FetchMore("f", "", "p", "", "SELECT n FROM big", MaxLoadRows, 1); err == nil {
		t.Error("más allá del tope de filas debe fallar")
	}
	if _, err := q.FetchMore("f", "", "p", "", "SELECT n FROM big", -1, 10); err == nil {
		t.Error("un desplazamiento negativo debe fallar")
	}
}

func TestReloadableOnlyForTruncatedReadOnly(t *testing.T) {
	q, _ := bigTable(t, 1500)
	res, _ := q.Execute("q", "", "p", "", "SELECT n FROM big; SELECT 1; INSERT INTO big SELECT n FROM big", false)
	if len(res.Results) != 3 || !res.Results[0].Reloadable || res.Results[1].Reloadable || res.Results[2].Reloadable {
		t.Errorf("reloadable: %+v", res.Results)
	}
}

func TestExplainSQLite(t *testing.T) {
	q, db := bigTable(t, 50)
	db.Exec("CREATE INDEX ix_big ON big (n)")
	plan, err := q.Explain("e", "", "p", "", "SELECT n FROM big WHERE n = 7", false)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Root == nil || len(plan.Root.Children) == 0 || plan.Root.Children[0].Op != "SEARCH" || plan.Raw == "" || plan.Analyzed {
		t.Errorf("%+v %+v", plan, plan.Root)
	}
	// SQLite no analiza: se pide y se ignora.
	if p, err := q.Explain("e", "", "p", "", "SELECT n FROM big", true); err != nil || p.Analyzed {
		t.Errorf("analyze en SQLite: %v %+v", err, p)
	}
	// Una sola sentencia.
	if _, err := q.Explain("e", "", "p", "", "SELECT 1; SELECT 2", false); err == nil {
		t.Error("varias sentencias deben rechazarse")
	}
	if _, err := q.Explain("e", "", "p", "", "  -- nada", false); err == nil {
		t.Error("sin sentencias debe rechazarse")
	}
	// Sin analyze una escritura no se ejecuta.
	if _, err := q.Explain("e", "", "p", "", "DELETE FROM big", false); err != nil {
		t.Fatal(err)
	}
	if res, _ := q.Execute("q", "", "p", "", "SELECT count(*) FROM big", false); res.Results[0].Result.Rows[0][0] != int64(50) {
		t.Error("EXPLAIN no debe ejecutar el DELETE")
	}
}
