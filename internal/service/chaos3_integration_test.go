//go:build integration

package service

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var hostileTexts = []string{
	"plain", "it's", `back\slash`, `trail\`, `\'`, `"dq"`, "semi;colon", "-- comment", "/* c */", "$$ x $$", "line1\nline2",
	"tab\tx", "émoji😀ñ", "%_", "  spaces  ", `\n literal`, "'; DROP TABLE chaos_t; --", "=1+1", "ünï", strings.Repeat("larga ", 800), "a,b", "a;b", `a"b`,
	"crlf\r\nx", // Go's csv.Reader recorta el \r antes del \n, incluso dentro de comillas
}

func exportTo(t *testing.T, q *QueryService, e chaosEngine, format, path string, req ExportRequest) {
	t.Helper()
	svc := NewExportService(fakePools{q.pools.(fakePools).db, q.pools.(fakePools).d}, &Events{})
	req.Profile, req.Kind, req.Format, req.Path = "p", "query", format, path
	res, err := svc.Run("x", req)
	if err != nil || res.Cancelled {
		t.Fatalf("exportar %s: %v %+v", format, err, res)
	}
}

func hostileSetup(t *testing.T, e chaosEngine, other *sql.DB) {
	t.Helper()
	other.Exec(`DROP TABLE IF EXISTS chaos_t`)
	ddl := map[string]string{
		"postgres": `CREATE TABLE chaos_t (id int PRIMARY KEY, s text)`,
		"mysql":    `CREATE TABLE chaos_t (id INT PRIMARY KEY, s TEXT CHARACTER SET utf8mb4)`,
		"mssql":    `CREATE TABLE chaos_t (id INT PRIMARY KEY, s NVARCHAR(MAX))`,
	}[e.name]
	if _, err := other.Exec(ddl); err != nil {
		t.Fatal(err)
	}
	ph := map[string]string{"postgres": "($1, $2)", "mysql": "(?, ?)", "mssql": "(@p1, @p2)"}[e.name]
	for i, s := range hostileTexts {
		if _, err := other.Exec("INSERT INTO chaos_t VALUES "+ph, i, s); err != nil {
			t.Fatalf("insertar %q: %v", s, err)
		}
	}
}

func readBack(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.Query("SELECT s FROM chaos_t ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s sql.NullString
		rows.Scan(&s)
		out = append(out, s.String)
	}
	return out
}

func diffTexts(t *testing.T, what string, got []string) {
	t.Helper()
	if len(got) != len(hostileTexts) {
		t.Errorf("BUG %s: %d filas, want %d", what, len(got), len(hostileTexts))
		return
	}
	for i, w := range hostileTexts {
		if got[i] != w {
			t.Errorf("BUG %s: el texto %q volvió como %q", what, w, got[i])
		}
	}
}

// Exportar a SQL y volver a ejecutar el archivo con el propio editor: los textos hostiles deben volver idénticos.
func TestChaosRoundTripSQL(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		hostileSetup(t, e, other)
		path := filepath.Join(t.TempDir(), "x.sql")
		exportTo(t, q, e, "sql", path, ExportRequest{SQL: "SELECT id, s FROM chaos_t ORDER BY id", SQLTable: "chaos_t"})
		script, _ := os.ReadFile(path)
		other.Exec(`DELETE FROM chaos_t`)
		sc := string(script)
		if e.name == "mssql" {
			sc = strings.ReplaceAll(sc, ";\n", "\nGO\n")
		}
		res, err := q.Execute("q", "", "p", "", sc, false)
		if err != nil || res.Error != "" {
			t.Fatalf("BUG el archivo exportado no se ejecuta: %v %q (sentencia %d: %.120s)", err, res.Error, res.ErrorStmt, res.ErrorSQL)
		}
		diffTexts(t, "SQL ida y vuelta", readBack(t, other))
	})
}

// Exportar a CSV y volver a importarlo.
func TestChaosRoundTripCSV(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		hostileSetup(t, e, other)
		path := filepath.Join(t.TempDir(), "x.csv")
		exportTo(t, q, e, "csv", path, ExportRequest{SQL: "SELECT id, s FROM chaos_t ORDER BY id", Header: true})
		other.Exec(`DELETE FROM chaos_t`)
		imp := NewImportService(fakePools{db, q.pools.(fakePools).d}, &Events{})
		res, err := imp.Run("i", ImportRequest{Table: TableRef{Profile: "p", Schema: map[string]string{"postgres": "public", "mssql": "dbo"}[e.name], Table: "chaos_t"}, Path: path, HasHeader: true,
			Mapping: []ImportMap{{Column: "id", Source: 0}, {Column: "s", Source: 1}}})
		if err != nil {
			t.Fatalf("BUG importar lo exportado: %v", err)
		}
		t.Logf("importadas %d", res.Inserted)
		diffTexts(t, "CSV ida y vuelta", readBack(t, other))
	})
}

// Exportar una consulta con varias sentencias no debe ejecutar la segunda (SQL Server ejecuta el lote entero).
func TestChaosExportRunsOnlyReads(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		hostileSetup(t, e, other)
		svc := NewExportService(q.pools, &Events{})
		for _, sqlText := range []string{"SELECT 1 AS a; DELETE FROM chaos_t", "SELECT 1 AS a\nGO\nDELETE FROM chaos_t", "SELECT s INTO chaos_copy FROM chaos_t"} {
			path := filepath.Join(t.TempDir(), "x.csv")
			svc.Run("x", ExportRequest{Profile: "p", Kind: "query", Format: "csv", Path: path, SQL: sqlText})
		}
		other.Exec(`DROP TABLE IF EXISTS chaos_copy`)
		if n := chaosCount(t, other); n != len(hostileTexts) {
			t.Errorf("BUG exportar ejecutó escrituras: quedan %d filas de %d", n, len(hostileTexts))
		}
	})
}

// Nombres de tabla y columna con comillas, corchetes y punto y coma: Quote debe neutralizarlos.
func TestChaosQuoteIdentifiers(t *testing.T) {
	names := []string{`a"b`, "a`b", "a]b", "a b", "ñé", "select", "a;b", "--x", "a'b", `a\b`, "a]]b", `"`, "]", "`"}
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		d := q.pools.(fakePools).d
		for _, n := range names {
			tbl := d.Quote("chaos_" + n)
			col := d.Quote(n)
			ddl := fmt.Sprintf("CREATE TABLE %s (%s INT)", tbl, col)
			if _, err := other.Exec(ddl); err != nil {
				t.Errorf("BUG no se pudo crear con el nombre %q: %v", n, err)
				continue
			}
			if _, err := other.Exec(fmt.Sprintf("INSERT INTO %s (%s) VALUES (7)", tbl, col)); err != nil {
				t.Errorf("BUG insertar con el nombre %q: %v", n, err)
			}
			cols, err := d.ListColumns(t.Context(), other, "", "chaos_"+n)
			if e.name == "postgres" {
				cols, err = d.ListColumns(t.Context(), other, "public", "chaos_"+n)
			} else if e.name == "mssql" {
				cols, err = d.ListColumns(t.Context(), other, "dbo", "chaos_"+n)
			}
			if err != nil || len(cols) != 1 || cols[0].Name != n {
				t.Errorf("BUG ListColumns con el nombre %q: %v %+v", n, err, cols)
			}
			other.Exec("DROP TABLE " + tbl)
		}
	})
}

// BIGINT UNSIGNED por encima de 2^53 no debe perder dígitos en el resultado de una consulta.
func TestChaosUnsignedBigint(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		if e.name != "mysql" {
			t.Skip()
		}
		res, _ := q.Execute("q", "", "p", "", "SELECT CAST(18446744073709551615 AS UNSIGNED) AS a, CAST(9007199254740993 AS UNSIGNED) AS b", false)
		if res.Error != "" {
			t.Fatal(res.Error)
		}
		row := res.Results[0].Result.Rows[0]
		t.Logf("tipos: %T %T", row[0], row[1])
		for i, want := range []string{"18446744073709551615", "9007199254740993"} {
			if fmt.Sprint(row[i]) != want {
				t.Errorf("BUG BIGINT UNSIGNED: %v (%T), want %s", row[i], row[i], want)
			}
			if _, isNum := row[i].(uint64); isNum {
				t.Errorf("BUG BIGINT UNSIGNED viaja como número (JS lo redondea): %v", row[i])
			}
		}
	})
}

type typeCase struct {
	col, ddl, val string
}

var typeCases = map[string][]typeCase{
	"postgres": {
		{"c_int", "int", "42"}, {"c_big", "bigint", "9223372036854775807"}, {"c_num", "numeric(30,10)", "12345678901234567890.1234567890"},
		{"c_real", "double precision", "1.5e300"}, {"c_bool", "boolean", "true"}, {"c_text", "text", "'it''s \\ ñ'"},
		{"c_arr", "int[]", "'{1,2,3}'"}, {"c_tarr", "text[]", "ARRAY['a b','c\"d',NULL,'e,f']"}, {"c_json", "jsonb", `'{"a": [1, 2, {"b": "x''y"}], "c": null}'`},
		{"c_uuid", "uuid", "'a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11'"}, {"c_bytea", "bytea", `'\xdeadbeef00ff'`}, {"c_ts", "timestamptz", "'2024-02-29 23:59:59.123456+05:30'"},
		{"c_tsn", "timestamp", "'2024-02-29 23:59:59.5'"}, {"c_date", "date", "'2024-02-29'"}, {"c_time", "time", "'23:59:59.25'"}, {"c_intv", "interval", "'1 year 2 mons 3 days 04:05:06'"},
		{"c_inet", "inet", "'192.168.0.1/24'"}, {"c_money", "money", "'12.34'"}, {"c_bit", "bit(5)", "B'10101'"},
		{"c_inf", "double precision", "'Infinity'"}, {"c_xml", "xml", "'<a b=\"1\">x</a>'"}, {"c_empty", "text", "''"}, {"c_range", "int4range", "'[1,10)'"},
	},
	"mysql": {
		{"c_int", "int", "42"}, {"c_big", "bigint", "9223372036854775807"}, {"c_ubig", "bigint unsigned", "18446744073709551615"}, {"c_num", "decimal(30,10)", "12345678901234567890.1234567890"},
		{"c_dbl", "double", "1.5e300"}, {"c_bool", "tinyint(1)", "1"}, {"c_text", "text", `'it\'s \\ ñ'`}, {"c_json", "json", `'{"a": [1, 2, {"b": "x"}], "c": null}'`},
		{"c_blob", "blob", "X'DEADBEEF00FF'"}, {"c_dt", "datetime(6)", "'2024-02-29 23:59:59.123456'"}, {"c_ts", "timestamp(6)", "'2024-02-29 23:59:59.5'"}, {"c_date", "date", "'2024-02-29'"},
		{"c_time", "time(3)", "'-838:59:59.123'"}, {"c_year", "year", "2024"}, {"c_enum", "enum('a','b c','d''e')", "'b c'"}, {"c_set", "set('x','y','z')", "'x,z'"},
		{"c_bit", "bit(10)", "b'1010101010'"}, {"c_empty", "varchar(10)", "''"}, {"c_vbin", "varbinary(8)", "X'00'"}, {"c_f", "float", "1.1"},
	},
	"mssql": {
		{"c_int", "int", "42"}, {"c_big", "bigint", "9223372036854775807"}, {"c_num", "decimal(30,10)", "12345678901234567890.1234567890"}, {"c_real", "float", "1.5e300"},
		{"c_bit", "bit", "1"}, {"c_text", "nvarchar(max)", "N'it''s \\ ñ😀'"}, {"c_vtext", "varchar(50)", "'plain'"}, {"c_uuid", "uniqueidentifier", "'A0EEBC99-9C0B-4EF8-BB6D-6BB9BD380A11'"},
		{"c_bin", "varbinary(max)", "0xDEADBEEF00FF"}, {"c_dt2", "datetime2(7)", "'2024-02-29 23:59:59.1234567'"}, {"c_dto", "datetimeoffset(3)", "'2024-02-29 23:59:59.123 +05:30'"},
		{"c_dt", "datetime", "'2024-02-29 23:59:59.003'"}, {"c_date", "date", "'2024-02-29'"}, {"c_time", "time(4)", "'23:59:59.1234'"}, {"c_money", "money", "12.34"},
		{"c_xml", "xml", "'<a b=\"1\">x</a>'"}, {"c_empty", "nvarchar(10)", "N''"}, {"c_small", "smalldatetime", "'2024-02-29 23:59:00'"}, {"c_variant", "sql_variant", "CAST(7 AS int)"},
	},
}

func snapshot(t *testing.T, q *QueryService, tbl string) string {
	t.Helper()
	res, err := q.Execute("snap", "", "p", "", "SELECT * FROM "+tbl+" ORDER BY 1", false)
	if err != nil || res.Error != "" {
		t.Fatalf("snapshot: %v %q", err, res.Error)
	}
	b, _ := json.Marshal(res.Results[0].Result.Rows)
	return string(b)
}

// Cada tipo: exportar la fila a SQL, borrar, volver a ejecutar el archivo y comparar la fila entera.
func TestChaosTypesRoundTripSQL(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		for _, tc := range typeCases[e.name] {
			tbl := "chaos_ty_" + tc.col
			other.Exec("DROP TABLE IF EXISTS " + tbl)
			if _, err := other.Exec(fmt.Sprintf("CREATE TABLE %s (id int PRIMARY KEY, %s %s)", tbl, tc.col, tc.ddl)); err != nil {
				t.Logf("(%s) no se pudo crear %s %s: %v", e.name, tc.col, tc.ddl, err)
				continue
			}
			for _, ins := range []string{fmt.Sprintf("INSERT INTO %s VALUES (1, %s)", tbl, tc.val), fmt.Sprintf("INSERT INTO %s VALUES (2, NULL)", tbl)} {
				if _, err := other.Exec(ins); err != nil {
					t.Logf("(%s) no se pudo insertar %s: %v", e.name, tc.col, err)
				}
			}
			before := snapshot(t, q, tbl)
			path := filepath.Join(t.TempDir(), tc.col+".sql")
			svc := NewExportService(q.pools, &Events{})
			res, err := svc.Run("x", ExportRequest{Profile: "p", Kind: "table", Table: tbl, Schema: map[string]string{"postgres": "public", "mssql": "dbo"}[e.name], Format: "sql", Path: path})
			if err != nil {
				t.Errorf("BUG %s %s: exportar a SQL falla: %v", e.name, tc.ddl, err)
				other.Exec("DROP TABLE " + tbl)
				continue
			}
			_ = res
			other.Exec("DELETE FROM " + tbl)
			script, _ := os.ReadFile(path)
			sc := string(script)
			if e.name == "mssql" {
				sc = strings.ReplaceAll(sc, ";\n", "\nGO\n")
			}
			r, err := q.Execute("q", "", "p", "", sc, false)
			if err != nil || r.Error != "" {
				t.Errorf("BUG %s %s: el archivo exportado no se ejecuta: %v %s\n   archivo: %.200s", e.name, tc.ddl, err, r.Error, strings.ReplaceAll(sc, "\n", " "))
			} else if after := snapshot(t, q, tbl); after != before {
				t.Errorf("BUG %s %s: la fila cambió en la vuelta:\n   antes:   %.200s\n   después: %.200s", e.name, tc.ddl, before, after)
			}
			other.Exec("DROP TABLE " + tbl)
		}
	})
}

// Lo mismo por CSV (con importación): lo que no sobrevive lo dice la comparación.
func TestChaosTypesRoundTripCSV(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		for _, tc := range typeCases[e.name] {
			tbl := "chaos_tc_" + tc.col
			other.Exec("DROP TABLE IF EXISTS " + tbl)
			if _, err := other.Exec(fmt.Sprintf("CREATE TABLE %s (id int PRIMARY KEY, %s %s)", tbl, tc.col, tc.ddl)); err != nil {
				continue
			}
			if _, err := other.Exec(fmt.Sprintf("INSERT INTO %s VALUES (1, %s)", tbl, tc.val)); err != nil {
				continue
			}
			other.Exec(fmt.Sprintf("INSERT INTO %s VALUES (2, NULL)", tbl))
			before := snapshot(t, q, tbl)
			ref := TableRef{Profile: "p", Schema: map[string]string{"postgres": "public", "mssql": "dbo"}[e.name], Table: tbl}
			path := filepath.Join(t.TempDir(), tc.col+".csv")
			svc := NewExportService(q.pools, &Events{})
			if _, err := svc.Run("x", ExportRequest{Profile: "p", Kind: "table", Table: tbl, Schema: ref.Schema, Format: "csv", Header: true, Path: path}); err != nil {
				t.Errorf("BUG %s %s: exportar a CSV: %v", e.name, tc.ddl, err)
				continue
			}
			other.Exec("DELETE FROM " + tbl)
			imp := NewImportService(q.pools, &Events{})
			_, err := imp.Run("i", ImportRequest{Table: ref, Path: path, HasHeader: true, Mapping: []ImportMap{{Column: "id", Source: 0}, {Column: tc.col, Source: 1}}})
			if err != nil {
				t.Logf("LIMITACIÓN %s %s: no se reimporta el CSV: %v", e.name, tc.ddl, err)
			} else if after := snapshot(t, q, tbl); after != before {
				t.Logf("DIFERENCIA %s %s: antes %.120s / después %.120s", e.name, tc.ddl, before, after)
			}
			other.Exec("DROP TABLE " + tbl)
		}
	})
}
