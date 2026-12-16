//go:build integration

package service

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/SrChr1s/pluton-sql/internal/config"
	"github.com/SrChr1s/pluton-sql/internal/secrets"
	"github.com/SrChr1s/pluton-sql/internal/session"
	"github.com/zalando/go-keyring"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Mediciones de rendimiento (no afirman nada: imprimen tiempos). Solo con PLUTON_PERF=1.
func perfOn(t *testing.T) {
	if os.Getenv("PLUTON_PERF") == "" {
		t.Skip("PLUTON_PERF=1 para medir")
	}
}

func timeIt(t *testing.T, what string, rows int, f func()) time.Duration {
	t0 := time.Now()
	f()
	d := time.Since(t0)
	if rows > 0 {
		t.Logf("%-44s %8.0f ms  %9.0f filas/s", what, float64(d.Milliseconds()), float64(rows)/d.Seconds())
	} else {
		t.Logf("%-44s %8.0f ms", what, float64(d.Milliseconds()))
	}
	return d
}

var perfGen = map[string]string{
	"postgres": `CREATE TABLE perf_t AS SELECT g AS id, 'nombre ' || g AS name, (g %% 1000) / 7.0 AS n, now() - (g || ' seconds')::interval AS ts, md5(g::text) AS h FROM generate_series(1, %d) g`,
	"mysql":    `CREATE TABLE perf_t (id INT PRIMARY KEY, name VARCHAR(40), n DECIMAL(12,4), ts DATETIME, h CHAR(32)) ENGINE=InnoDB`,
	"mssql":    `SELECT TOP (%d) ROW_NUMBER() OVER (ORDER BY (SELECT NULL)) AS id, CAST('nombre ' AS varchar(40)) AS name, CAST(0 AS decimal(12,4)) AS n, SYSDATETIME() AS ts, CAST('x' AS char(32)) AS h INTO perf_t FROM sys.all_objects a CROSS JOIN sys.all_objects b CROSS JOIN sys.all_objects c`,
}

func must(t *testing.T, db *sql.DB, q string) {
	t.Helper()
	if _, err := db.Exec(q); err != nil {
		t.Fatalf("%v\n%s", err, q)
	}
}

func TestPerfQueryAndExport(t *testing.T) {
	perfOn(t)
	const N = 200000
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		other.Exec("DROP TABLE IF EXISTS perf_t")
		switch e.name {
		case "postgres":
			must(t, other, fmt.Sprintf(perfGen["postgres"], N))
			must(t, other, "ALTER TABLE perf_t ADD PRIMARY KEY (id)")
		case "mysql":
			must(t, other, perfGen["mysql"])
			if _, err := other.Exec(fmt.Sprintf("INSERT INTO perf_t SELECT seq, CONCAT('nombre ', seq), (seq %% 1000)/7, NOW(), MD5(seq) FROM seq_1_to_%d", N)); err != nil {
				t.Fatal(err)
			}
		case "mssql":
			must(t, other, fmt.Sprintf(perfGen["mssql"], N))
			must(t, other, "ALTER TABLE perf_t ALTER COLUMN id bigint NOT NULL")
			must(t, other, "ALTER TABLE perf_t ADD PRIMARY KEY (id)")
		}
		t.Cleanup(func() { other.Exec("DROP TABLE IF EXISTS perf_t") })
		var cnt int
		other.QueryRow("SELECT count(*) FROM perf_t").Scan(&cnt)
		t.Logf("--- %s: %d filas", e.name, cnt)

		timeIt(t, "Execute SELECT * LIMIT 1000 (5 cols)", 1000, func() {
			res, _ := q.Execute("q", "", "p", "", "SELECT * FROM perf_t", false)
			b, _ := json.Marshal(res)
			t.Logf("   tamaño JSON %d KB", len(b)/1024)
		})
		timeIt(t, "Execute 20 SELECT * seguidos", 20000, func() {
			for i := 0; i < 20; i++ {
				q.Execute("q", "", "p", "", "SELECT * FROM perf_t", false)
			}
		})
		dir := t.TempDir()
		ex := NewExportService(q.pools, &Events{})
		for _, f := range []string{"csv", "json", "sql"} {
			path := filepath.Join(dir, "x."+f)
			timeIt(t, "Export tabla completa → "+f, cnt, func() {
				if _, err := ex.Run("x", ExportRequest{Profile: "p", Kind: "table", Table: "perf_t", Schema: schemaOf(e), Format: f, Path: path, Header: true}); err != nil {
					t.Error(err)
				}
			})
			st, _ := os.Stat(path)
			t.Logf("   archivo %d MB", st.Size()>>20)
		}
		ds := NewDataService(q.pools)
		ref := TableRef{Profile: "p", Schema: schemaOf(e), Table: "perf_t"}
		timeIt(t, "Count(*)", 0, func() { ds.Count(ref, "") })
		timeIt(t, "Page offset 0 (1000)", 1000, func() { ds.Page(PageRequest{Table: ref, Limit: 1000}) })
		timeIt(t, "Page offset 150000 (1000)", 1000, func() { ds.Page(PageRequest{Table: ref, Limit: 1000, Offset: 150000}) })
		timeIt(t, "Page orden por columna sin índice (name)", 1000, func() { ds.Page(PageRequest{Table: ref, Limit: 1000, OrderBy: "name"}) })
		timeIt(t, "FetchMore offset 100000", 1000, func() { q.FetchMore("q", "", "p", "", "SELECT * FROM perf_t", 100000, 1000) })

		// Importar lo exportado
		csvPath := filepath.Join(dir, "x.csv")
		other.Exec("DELETE FROM perf_t")
		imp := NewImportService(q.pools, &Events{})
		timeIt(t, "Import CSV completo", cnt, func() {
			_, err := imp.Run("i", ImportRequest{Table: ref, Path: csvPath, HasHeader: true, Mapping: []ImportMap{{"id", 0}, {"name", 1}, {"n", 2}, {"ts", 3}, {"h", 4}}})
			if err != nil {
				t.Error(err)
			}
		})
		// Script completo de la tabla
		ss := NewScriptService(q.pools, &Events{})
		timeIt(t, "Script esquema+datos de la tabla", cnt, func() {
			if _, err := ss.Generate("g", ScriptRequest{Profile: "p", Path: filepath.Join(dir, "s.sql"), Options: ScriptOptions{Mode: "both", Objects: []ScriptObject{{Schema: schemaOf(e), Name: "perf_t", Kind: "table"}}, BatchRows: 500}}); err != nil {
				t.Error(err)
			}
		})
		_ = strings.ToLower
	})
}

// Una consulta que devuelve millones de filas debe responder al instante: solo se muestran 1000.
func TestPerfBigSelect(t *testing.T) {
	perfOn(t)
	const N = 3000000
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		other.Exec("DROP TABLE IF EXISTS perf_big")
		switch e.name {
		case "postgres":
			must(t, other, fmt.Sprintf("CREATE TABLE perf_big AS SELECT g AS id, md5(g::text) AS h FROM generate_series(1, %d) g", N))
		case "mysql":
			must(t, other, "CREATE TABLE perf_big (id INT PRIMARY KEY, h CHAR(32)) ENGINE=InnoDB")
			must(t, other, fmt.Sprintf("INSERT INTO perf_big SELECT seq, MD5(seq) FROM seq_1_to_%d", N))
		case "mssql":
			must(t, other, fmt.Sprintf("SELECT TOP (%d) CAST(ROW_NUMBER() OVER (ORDER BY (SELECT NULL)) AS int) AS id, CAST('x' AS char(32)) AS h INTO perf_big FROM sys.all_objects a CROSS JOIN sys.all_objects b CROSS JOIN sys.all_objects c", N))
		}
		t.Cleanup(func() { other.Exec("DROP TABLE IF EXISTS perf_big") })
		t.Logf("--- %s: %d filas", e.name, N)
		for i := 0; i < 2; i++ {
			timeIt(t, "Execute SELECT * FROM perf_big", 1000, func() {
				res, _ := q.Execute("q", "", "p", "", "SELECT * FROM perf_big", false)
				if len(res.Results) == 0 || len(res.Results[0].Result.Rows) != 1000 {
					t.Errorf("%+v", res.Error)
				}
			})
		}
		timeIt(t, "Execute SELECT * ... WHERE id > 100", 1000, func() {
			q.Execute("q", "", "p", "", "SELECT * FROM perf_big WHERE id > 100", false)
		})
		ds := NewDataService(q.pools)
		ref := TableRef{Profile: "p", Schema: schemaOf(e), Table: "perf_big"}
		timeIt(t, "Count(*)", 0, func() { ds.Count(ref, "") })
		timeIt(t, "Page offset 2.000.000", 1000, func() { ds.Page(PageRequest{Table: ref, Limit: 1000, Offset: 2000000}) })
		timeIt(t, "FetchMore offset 49.000 (50k tope)", 1000, func() { q.FetchMore("q", "", "p", "", "SELECT * FROM perf_big", 49000, 1000) })
	})
}

func TestPerfImportBatchSizes(t *testing.T) {
	perfOn(t)
	const N = 20000
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		other.Exec("DROP TABLE IF EXISTS perf_t")
		switch e.name {
		case "postgres":
			must(t, other, fmt.Sprintf(perfGen["postgres"], N))
		case "mysql":
			must(t, other, perfGen["mysql"])
			must(t, other, fmt.Sprintf("INSERT INTO perf_t SELECT seq, CONCAT('nombre ', seq), (seq %% 1000)/7, NOW(), MD5(seq) FROM seq_1_to_%d", N))
		case "mssql":
			must(t, other, fmt.Sprintf(perfGen["mssql"], N))
		}
		t.Cleanup(func() { other.Exec("DROP TABLE IF EXISTS perf_t") })
		dir := t.TempDir()
		ex := NewExportService(q.pools, &Events{})
		path := filepath.Join(dir, "x.csv")
		if _, err := ex.Run("x", ExportRequest{Profile: "p", Kind: "table", Table: "perf_t", Schema: schemaOf(e), Format: "csv", Path: path, Header: true}); err != nil {
			t.Fatal(err)
		}
		ref := TableRef{Profile: "p", Schema: schemaOf(e), Table: "perf_t"}
		imp := NewImportService(q.pools, &Events{})
		old := importBatchRows
		defer func() { importBatchRows = old }()
		for _, n := range []int{5, 10, 20, 30, 40, 60} {
			importBatchRows = n
			other.Exec("DELETE FROM perf_t")
			timeIt(t, fmt.Sprintf("Import %d filas, lote %d", N, n), N, func() {
				if _, err := imp.Run("i", ImportRequest{Table: ref, Path: path, HasHeader: true, Mapping: []ImportMap{{"id", 0}, {"name", 1}, {"n", 2}, {"ts", 3}, {"h", 4}}}); err != nil {
					t.Error(err)
				}
			})
		}
	})
}

var catalogCountSQL = map[string]string{
	"postgres": "SELECT count(*) FROM information_schema.tables WHERE table_name LIKE 'pc\\_%'",
	"mysql":    "SELECT count(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name LIKE 'pc\\_%'",
	"mssql":    "SELECT count(*) FROM sys.tables WHERE name LIKE 'pc[_]%'",
}

// Catálogo con miles de tablas: árbol, índice del autocompletado, diagrama y script completo.
func TestPerfCatalog(t *testing.T) {
	perfOn(t)
	const T = 3000
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		sch := schemaOf(e)
		keep := os.Getenv("PLUTON_PERF_KEEP") != "" // conserva las tablas entre ejecuciones (crearlas tarda minutos)
		var have int
		other.QueryRow(catalogCountSQL[e.name]).Scan(&have)
		t0 := time.Now()
		if have < T {
			for i := T - 1; i >= 0; i-- {
				other.Exec(fmt.Sprintf("DROP TABLE IF EXISTS pc_%d", i))
			}
			for i := 0; i < T; i++ {
				ref := ""
				if i > 0 {
					ref = fmt.Sprintf(", parent_id int REFERENCES pc_%d(id)", i-1)
				}
				if _, err := other.Exec(fmt.Sprintf("CREATE TABLE pc_%d (id int PRIMARY KEY, a varchar(50), b varchar(50), c int, d int, e int, f int, g int%s)", i, ref)); err != nil {
					t.Fatal(err)
				}
			}
		}
		t.Logf("--- %s: %d tablas listas en %v", e.name, T, time.Since(t0).Round(time.Millisecond))
		if !keep {
			t.Cleanup(func() {
				for i := T - 1; i >= 0; i-- {
					other.Exec(fmt.Sprintf("DROP TABLE IF EXISTS pc_%d", i))
				}
			})
		}
		keyring.MockInit()
		store, _ := config.NewStore(filepath.Join(t.TempDir(), "c.json"))
		prof, _ := store.Save(e.p)
		secrets.Set(prof.ID, passwordFor(e.name))
		mgr := session.NewManager(store)
		t.Cleanup(mgr.CloseAll)
		ss := NewSchemaService(mgr)
		timeIt(t, "Tables()", 0, func() {
			ts, err := ss.Tables(prof.ID, "", sch)
			if err != nil {
				t.Error(err)
			}
			t.Logf("   %d objetos", len(ts))
		})
		timeIt(t, "Index() (autocompletado)", 0, func() {
			ix, err := ss.Index(prof.ID, "")
			if err != nil {
				t.Error(err)
				return
			}
			b, _ := json.Marshal(ix)
			t.Logf("   %d tablas, JSON %d KB", len(ix.Tables), len(b)/1024)
		})
		timeIt(t, "Diagram()", 0, func() {
			dg, err := ss.Diagram(prof.ID, "", sch)
			if err != nil {
				t.Error(err)
				return
			}
			b, _ := json.Marshal(dg)
			t.Logf("   JSON %d KB", len(b)/1024)
		})
		timeIt(t, "Columns() de una tabla", 0, func() { ss.Columns(prof.ID, "", sch, "pc_100") })
		timeIt(t, "Routines()", 0, func() { ss.Routines(prof.ID, "", sch) })
		st := NewStructureService(q.pools)
		timeIt(t, "Describe() de una tabla", 0, func() { st.Describe(TableRef{Profile: "p", Schema: sch, Table: "pc_100"}) })
	})
}
