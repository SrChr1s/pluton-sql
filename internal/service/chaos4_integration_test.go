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

func schemaOf(e chaosEngine) string {
	return map[string]string{"postgres": "public", "mssql": "dbo"}[e.name]
}

// Cada tipo como única columna comparable de una tabla sin clave primaria: cargar la página, tomar la clave
// que mandaría la interfaz y editar y borrar esa fila. Si el tipo no viaja bien, Apply no encuentra la fila.
func TestChaosDataKeyRoundTrip(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		ds := NewDataService(q.pools)
		for _, tc := range typeCases[e.name] {
			tbl := "chaos_dk_" + tc.col
			other.Exec("DROP TABLE IF EXISTS " + tbl)
			if _, err := other.Exec(fmt.Sprintf("CREATE TABLE %s (%s %s, v int)", tbl, tc.col, tc.ddl)); err != nil {
				continue
			}
			if _, err := other.Exec(fmt.Sprintf("INSERT INTO %s VALUES (%s, 0)", tbl, tc.val)); err != nil {
				other.Exec("DROP TABLE " + tbl)
				continue
			}
			ref := TableRef{Profile: "p", Schema: schemaOf(e), Table: tbl}
			page, err := ds.Page(PageRequest{Table: ref, Limit: 10})
			if err != nil || len(page.Rows) != 1 {
				t.Errorf("BUG %s %s: no se puede cargar la tabla: %v", e.name, tc.ddl, err)
				other.Exec("DROP TABLE " + tbl)
				continue
			}
			key := map[string]any{}
			for _, k := range page.KeyColumns {
				for i, c := range page.Columns {
					if c.Name == k {
						key[k] = page.Rows[0][i]
					}
				}
			}
			_, hasCol := key[tc.col]
			if _, err := ds.Apply(ref, []Change{{Kind: "update", Key: key, Values: map[string]any{"v": 5}}}); err != nil {
				if hasCol {
					t.Errorf("BUG %s %s: la columna entra en la clave pero la fila no se encuentra al editar (clave %v): %v", e.name, tc.ddl, key[tc.col], err)
				} else {
					t.Logf("%s %s: excluida de la clave, la fila no es editable: %v", e.name, tc.ddl, err)
				}
			} else if !hasCol {
				t.Logf("%s %s: excluida de la clave (correcto)", e.name, tc.ddl)
			}
			other.Exec("DROP TABLE " + tbl)
		}
	})
}

// Paginar con ORDER BY sobre una columna con valores repetidos no debe repetir ni saltarse filas.
func TestChaosPaginationStable(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		ds := NewDataService(q.pools)
		other.Exec("DROP TABLE IF EXISTS chaos_pg")
		if _, err := other.Exec("CREATE TABLE chaos_pg (id int PRIMARY KEY, grp int)"); err != nil {
			t.Fatal(err)
		}
		tx, _ := other.Begin()
		ph := map[string]string{"postgres": "($1,$2)", "mysql": "(?,?)", "mssql": "(@p1,@p2)"}[e.name]
		for i := 0; i < 3000; i++ {
			if _, err := tx.Exec("INSERT INTO chaos_pg VALUES "+ph, i, i%3); err != nil {
				t.Fatal(err)
			}
		}
		tx.Commit()
		for _, order := range []string{"grp", "id"} {
			seen := map[int]int{}
			for off := 0; off < 3000; off += 100 {
				page, err := ds.Page(PageRequest{Table: TableRef{Profile: "p", Schema: schemaOf(e), Table: "chaos_pg"}, Limit: 100, Offset: off, OrderBy: order})
				if err != nil {
					t.Fatal(err)
				}
				for _, r := range page.Rows {
					seen[int(toInt(r[0]))]++
				}
			}
			dup, miss := 0, 0
			for i := 0; i < 3000; i++ {
				switch seen[i] {
				case 0:
					miss++
				case 1:
				default:
					dup++
				}
			}
			if dup > 0 || miss > 0 {
				t.Errorf("BUG ORDER BY %s: paginando de 100 en 100 hay %d filas repetidas y %d que no salen nunca", order, dup, miss)
			}
		}
	})
}

func toInt(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int32:
		return int64(x)
	case float64:
		return int64(x)
	}
	return -1
}

var scriptDDL = map[string][]string{
	"postgres": {
		`CREATE TABLE chaos_sc_p (a int, "we ird""col" text DEFAULT 'it''s; -- x', b varchar(20) NOT NULL DEFAULT 'x', n numeric(10,2) DEFAULT 1.50, ts timestamptz DEFAULT '2024-01-01 00:00:00+00', ser serial, j jsonb, arr int[], PRIMARY KEY (a, b), CONSTRAINT chaos_sc_ck CHECK (a > 0), UNIQUE (ser))`,
		`CREATE TABLE chaos_sc_c (id serial PRIMARY KEY, pa int, pb varchar(20), note text, FOREIGN KEY (pa, pb) REFERENCES chaos_sc_p (a, b) ON DELETE CASCADE ON UPDATE CASCADE)`,
		`CREATE UNIQUE INDEX chaos_sc_ix ON chaos_sc_c (note) WHERE note IS NOT NULL`,
		`CREATE INDEX "chaos_sc_ix 2" ON chaos_sc_p ((lower("we ird""col")))`,
		`CREATE FUNCTION chaos_sc_fn() RETURNS trigger AS $$ BEGIN NEW.note := upper(NEW.note); RETURN NEW; END; $$ LANGUAGE plpgsql`,
		`CREATE TRIGGER chaos_sc_tr BEFORE INSERT ON chaos_sc_c FOR EACH ROW EXECUTE FUNCTION chaos_sc_fn()`,
		`COMMENT ON COLUMN chaos_sc_p.b IS 'it''s a "comment"; ok'`,
		`CREATE VIEW chaos_sc_v AS SELECT a, b FROM chaos_sc_p WHERE a > 1`,
		`INSERT INTO chaos_sc_p (a, "we ird""col", b, j, arr) VALUES (1, 'hola', 'x', '{"k": [1,2]}', '{1,2}'), (2, NULL, 'it''s', NULL, NULL), (3, E'multi\nline\\', 'z', '[]', '{}')`,
		`INSERT INTO chaos_sc_c (pa, pb, note) VALUES (1, 'x', 'n1'), (2, 'it''s', NULL), (2, 'it''s', NULL)`,
	},
	"mysql": {
		"CREATE TABLE chaos_sc_p (a int, `we ird``col` text, b varchar(20) NOT NULL DEFAULT 'x', n decimal(10,2) DEFAULT 1.50, ts timestamp NULL DEFAULT '2024-01-01 00:00:00', ser int NOT NULL AUTO_INCREMENT, e enum('a','b c','d''e') DEFAULT 'a', j json, PRIMARY KEY (a, b), UNIQUE KEY (ser), CONSTRAINT chaos_sc_ck CHECK (a > 0))",
		"CREATE TABLE chaos_sc_c (id int AUTO_INCREMENT PRIMARY KEY, pa int, pb varchar(20), note varchar(50), FOREIGN KEY (pa, pb) REFERENCES chaos_sc_p (a, b) ON DELETE CASCADE ON UPDATE CASCADE)",
		"CREATE UNIQUE INDEX chaos_sc_ix ON chaos_sc_c (note)",
		"CREATE INDEX `chaos_sc_ix 2` ON chaos_sc_p (b, a)",
		"ALTER TABLE chaos_sc_p MODIFY b varchar(20) NOT NULL DEFAULT 'x' COMMENT 'it''s a \"comment\"; ok'",
		"CREATE VIEW chaos_sc_v AS SELECT a, b FROM chaos_sc_p WHERE a > 1",
		"CREATE TRIGGER chaos_sc_tr BEFORE INSERT ON chaos_sc_c FOR EACH ROW SET NEW.note = UPPER(NEW.note)",
		"INSERT INTO chaos_sc_p (a, `we ird``col`, b, e, j) VALUES (1, 'hola', 'x', 'b c', '{\"k\": [1,2]}'), (2, NULL, 'it\\'s', 'd''e', NULL), (3, 'multi\nline\\\\', 'z', NULL, '[]')",
		"INSERT INTO chaos_sc_c (pa, pb, note) VALUES (1, 'x', 'n1'), (2, 'it\\'s', NULL), (2, 'it\\'s', NULL)",
	},
	"mssql": {
		`CREATE TABLE chaos_sc_p (a int, [we ird]]col] nvarchar(max) DEFAULT N'it''s; -- x', b nvarchar(20) NOT NULL DEFAULT N'x', n decimal(10,2) DEFAULT 1.50, ts datetime2 DEFAULT '2024-01-01', ser int IDENTITY(5,2), x varbinary(10), PRIMARY KEY (a, b), CONSTRAINT chaos_sc_ck CHECK (a > 0), CONSTRAINT chaos_sc_uq UNIQUE (ser))`,
		`CREATE TABLE chaos_sc_c (id int IDENTITY PRIMARY KEY, pa int, pb nvarchar(20), note nvarchar(50), FOREIGN KEY (pa, pb) REFERENCES chaos_sc_p (a, b) ON DELETE CASCADE ON UPDATE CASCADE)`,
		`CREATE UNIQUE INDEX chaos_sc_ix ON chaos_sc_c (note) WHERE note IS NOT NULL`,
		`CREATE INDEX [chaos_sc_ix 2] ON chaos_sc_p (b, a)`,
		`CREATE VIEW chaos_sc_v AS SELECT a, b FROM chaos_sc_p WHERE a > 1`,
		`CREATE TRIGGER chaos_sc_tr ON chaos_sc_c AFTER INSERT AS UPDATE c SET note = UPPER(c.note) FROM chaos_sc_c c JOIN inserted i ON i.id = c.id`,
		`INSERT INTO chaos_sc_p (a, [we ird]]col], b, x) VALUES (1, N'hola😀', N'x', 0xDEAD), (2, NULL, N'it''s', NULL), (3, N'multi' + CHAR(10) + N'line\', N'z', 0x)`,
		`INSERT INTO chaos_sc_c (pa, pb, note) VALUES (1, N'x', N'n1'), (2, N'it''s', NULL), (2, N'it''s', NULL)`,
	},
}

func structureSnapshot(t *testing.T, q *QueryService, e chaosEngine, other *sql.DB) string {
	t.Helper()
	d := q.pools.(fakePools).d
	var out []byte
	for _, tbl := range []string{"chaos_sc_p", "chaos_sc_c", "chaos_sc_v"} {
		cols, err := d.ListColumns(t.Context(), other, schemaOf(e), tbl)
		idx, _ := d.ListIndexes(t.Context(), other, schemaOf(e), tbl)
		fks, _ := d.ListForeignKeys(t.Context(), other, schemaOf(e), tbl)
		b, _ := json.Marshal(map[string]any{"t": tbl, "cols": cols, "err": fmt.Sprint(err), "idx": idx, "fks": fks})
		out = append(out, b...)
		out = append(out, '\n')
		if tbl != "chaos_sc_v" || true {
			out = append(out, snapshot(t, q, tbl)...)
			out = append(out, '\n')
		}
	}
	return string(out)
}

func dropScriptObjects(other *sql.DB) {
	for _, s := range []string{"DROP FUNCTION IF EXISTS chaos_sc_fn CASCADE", "DROP VIEW IF EXISTS chaos_sc_v", "DROP TABLE IF EXISTS chaos_sc_c", "DROP TABLE IF EXISTS chaos_sc_p"} {
		other.Exec(s)
	}
}

// Generar el script de varios objetos (estructura + datos), borrar todo y ejecutarlo: debe dejar lo mismo.
func TestChaosScriptRoundTrip(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		dropScriptObjects(other)
		t.Cleanup(func() { dropScriptObjects(other) })
		for _, s := range scriptDDL[e.name] {
			if _, err := other.Exec(s); err != nil {
				t.Fatalf("preparar: %v\n%.200s", err, s)
			}
		}
		before := structureSnapshot(t, q, e, other)
		ss := NewScriptService(q.pools, &Events{})
		for _, fresh := range []bool{false, true} {
			objs, err := ss.Objects("p", "")
			if err != nil {
				t.Fatal(err)
			}
			var pick []ScriptObject
			for _, o := range objs {
				if strings.HasPrefix(o.Name, "chaos_sc_") {
					pick = append(pick, o)
				}
			}
			want := 3
			if e.name == "postgres" {
				want = 4 // la función del trigger
			}
			if len(pick) != want {
				t.Fatalf("objetos: %+v", pick)
			}
			res, err := ss.Generate("g", ScriptRequest{Profile: "p", Options: ScriptOptions{Objects: pick, Mode: "both", IncludeDrop: true, IncludeIndexes: true, IncludeFKs: true, BatchRows: 100}})
			if err != nil || len(res.Errors) > 0 {
				t.Fatalf("generar: %v %v", err, res.Errors)
			}
			if dir := os.Getenv("CHAOS_SCRIPT_DIR"); dir != "" {
				os.WriteFile(filepath.Join(dir, e.name+".sql"), []byte(res.Script), 0o644)
			}
			if !fresh {
				if !strings.Contains(strings.ToLower(res.Script), "chaos_sc_tr") {
					t.Errorf("BUG (%s) el script omite el trigger", e.name)
				}
				if !strings.Contains(res.Script, "chaos_sc_ck") {
					t.Errorf("BUG (%s) el script omite la restricción CHECK", e.name)
				}
				if e.name != "mysql" && !strings.Contains(strings.ToLower(res.Script), "where") {
					t.Errorf("BUG (%s) el script omite el filtro del índice parcial", e.name)
				}
			}
			if fresh {
				dropScriptObjects(other)
			}
			r, err := q.Execute("q", "", "p", "", res.Script, false)
			if err != nil || r.Error != "" {
				t.Errorf("BUG (%v, borrando antes=%v) el script generado no se ejecuta: %v %s\n   sentencia %d: %.300s", e.name, fresh, err, r.Error, r.ErrorStmt, r.ErrorSQL)
				break
			}
			if after := structureSnapshot(t, q, e, other); after != before {
				for i, l := range strings.Split(before, "\n") {
					if al := strings.Split(after, "\n"); i < len(al) && al[i] != l {
						t.Errorf("BUG (%s, borrando antes=%v) el resultado difiere:\n   antes:   %.500s\n   después: %.500s", e.name, fresh, l, al[i])
					}
				}
			}
		}
	})
}

type engTypes struct{ id, short, long, num, ts string }

var typesBy = map[string]engTypes{
	"postgres": {"integer", "varchar(50)", "text", "numeric(10,2)", "timestamp"},
	"mysql":    {"int", "varchar(50)", "text", "decimal(10,2)", "datetime"},
	"mssql":    {"int", "nvarchar(50)", "nvarchar(max)", "decimal(10,2)", "datetime2"},
}

func applyOp(t *testing.T, ss *SchemaEditService, ref TableRef, op SchemaOp, what string) bool {
	t.Helper()
	if _, err := ss.Apply(ref, op); err != nil {
		t.Errorf("BUG %s: %v", what, err)
		return false
	}
	return true
}

func colsOf(t *testing.T, q *QueryService, e chaosEngine, other *sql.DB, tbl string) map[string]string {
	t.Helper()
	cols, err := q.pools.(fakePools).d.ListColumns(t.Context(), other, schemaOf(e), tbl)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, c := range cols {
		m[c.Name] = fmt.Sprintf("%s|null=%v|def=%s|pk=%v|auto=%v|cm=%s", c.Type, c.Nullable, c.Default, c.PrimaryKey, c.AutoIncrement, c.Comment)
	}
	return m
}

// Secuencia de operaciones de estructura con nombres hostiles, verificando columnas y datos tras cada paso.
func TestChaosSchemaOps(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		ty := typesBy[e.name]
		ss := NewSchemaEditService(q.pools)
		tbl := `chaos_se "x"]`
		ref := TableRef{Profile: "p", Schema: schemaOf(e), Table: tbl}
		d := q.pools.(fakePools).d
		drop := func() {
			other.Exec("DROP TABLE IF EXISTS " + qualified(d, ref))
			other.Exec("DROP TABLE IF EXISTS " + qualified(d, TableRef{Schema: schemaOf(e), Table: "chaos_se_ref"}))
		}
		drop()
		t.Cleanup(drop)

		if !applyOp(t, ss, ref, SchemaOp{Kind: "create_table", Columns: []ColumnDef{
			{Name: "id", Type: ty.id, PrimaryKey: true, AutoIncrement: true},
			{Name: "name", Type: ty.short, Nullable: false, Default: "'it''s'"},
			{Name: `we ird"col]`, Type: ty.long, Nullable: true},
			{Name: "n", Type: ty.num, Nullable: true, Default: "1.5", Comment: `it's "quoted"`},
		}}, "crear tabla") {
			return
		}
		qn := qualified(d, ref)
		if _, err := other.Exec(fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", qn, d.Quote("name"), "'a'")); err != nil {
			t.Fatalf("insertar: %v", err)
		}
		other.Exec(fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", qn, d.Quote("name"), "'b'"))
		countRows := func() int {
			var n int
			other.QueryRow("SELECT count(*) FROM " + qn).Scan(&n)
			return n
		}

		applyOp(t, ss, ref, SchemaOp{Kind: "add_column", Column: &ColumnDef{Name: `ex"t]ra`, Type: ty.id, Nullable: false, Default: "7"}}, "añadir columna NOT NULL con default")
		applyOp(t, ss, ref, SchemaOp{Kind: "add_column", Column: &ColumnDef{Name: "ts", Type: ty.ts, Nullable: true, Comment: "c;--"}}, "añadir columna con comentario")
		// alterar tipo de una columna con DEFAULT (SQL Server exige soltar la restricción antes)
		applyOp(t, ss, ref, SchemaOp{Kind: "alter_column", Target: "name", Column: &ColumnDef{Name: "name", Type: map[string]string{"postgres": "varchar(100)", "mysql": "varchar(100)", "mssql": "nvarchar(100)"}[e.name], Nullable: false, Default: "'it''s'"}}, "ampliar el tipo conservando el default")
		applyOp(t, ss, ref, SchemaOp{Kind: "alter_column", Target: "n", Column: &ColumnDef{Name: "n", Type: ty.num, Nullable: false, Default: "2.5", Comment: "nuevo"}}, "cambiar nulabilidad, default y comentario")
		applyOp(t, ss, ref, SchemaOp{Kind: "rename_column", Target: `we ird"col]`, NewName: `re"n]ame`}, "renombrar columna")
		applyOp(t, ss, ref, SchemaOp{Kind: "create_index", Index: &IndexDef{Name: `ix "q"]`, Columns: []string{"name", "n"}, Unique: false}}, "crear índice con nombres hostiles")
		applyOp(t, ss, ref, SchemaOp{Kind: "drop_index", Target: `ix "q"]`}, "borrar índice")
		// FK a otra tabla
		if applyOp(t, ss, TableRef{Profile: "p", Schema: schemaOf(e), Table: "chaos_se_ref"}, SchemaOp{Kind: "create_table", Columns: []ColumnDef{{Name: "rid", Type: ty.id, PrimaryKey: true}}}, "crear tabla referenciada") {
			applyOp(t, ss, ref, SchemaOp{Kind: "add_column", Column: &ColumnDef{Name: `ref"c]ol`, Type: ty.id, Nullable: true}}, "añadir columna para la FK")
			applyOp(t, ss, ref, SchemaOp{Kind: "add_fk", FK: &FKDef{Name: `fk "q"]`, Columns: []string{`ref"c]ol`}, RefSchema: schemaOf(e), RefTable: "chaos_se_ref", RefColumns: []string{"rid"}, OnDelete: "CASCADE"}}, "añadir FK con nombres hostiles")
			if _, err := other.Exec(fmt.Sprintf("INSERT INTO %s (%s, %s) VALUES ('fkbad', 999)", qualified(d, ref), d.Quote("name"), d.Quote(`ref"c]ol`))); err == nil {
				t.Errorf("BUG la FK no se creó: se pudo insertar una referencia inexistente")
			}
			applyOp(t, ss, ref, SchemaOp{Kind: "drop_fk", Target: `fk "q"]`}, "borrar FK")
		}
		applyOp(t, ss, ref, SchemaOp{Kind: "drop_column", Target: `ex"t]ra`}, "borrar columna con default")
		applyOp(t, ss, ref, SchemaOp{Kind: "rename_table", NewName: `chaos_se2 "z"]`}, "renombrar tabla")
		ref.Table = `chaos_se2 "z"]`
		qn = qualified(d, ref)
		defer other.Exec("DROP TABLE IF EXISTS " + qn)
		if n := countRows(); n != 2 {
			t.Errorf("BUG las operaciones perdieron filas: %d", n)
		}
		cols := colsOf(t, q, e, other, ref.Table)
		if _, ok := cols[`re"n]ame`]; !ok {
			t.Errorf("BUG la columna renombrada no está: %v", cols)
		}
		if _, ok := cols[`ex"t]ra`]; ok {
			t.Errorf("BUG la columna borrada sigue: %v", cols)
		}
		applyOp(t, ss, ref, SchemaOp{Kind: "drop_table"}, "borrar tabla")
	})
}

func TestChaosDataApplyEdges(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		ds := NewDataService(q.pools)
		ref := func(n string) TableRef { return TableRef{Profile: "p", Schema: schemaOf(e), Table: n} }
		keyOf := func(page *TablePage, row int) map[string]any {
			k := map[string]any{}
			for _, kc := range page.KeyColumns {
				for i, c := range page.Columns {
					if c.Name == kc {
						k[kc] = page.Rows[row][i]
					}
				}
			}
			return k
		}
		// bigint por encima de 2^53 como clave primaria
		other.Exec("DROP TABLE IF EXISTS chaos_ap1")
		if _, err := other.Exec("CREATE TABLE chaos_ap1 (id bigint PRIMARY KEY, v int)"); err != nil {
			t.Fatal(err)
		}
		other.Exec("INSERT INTO chaos_ap1 VALUES (9007199254740993, 1), (9223372036854775807, 2), (-9223372036854775807, 3)")
		page, err := ds.Page(PageRequest{Table: ref("chaos_ap1"), Limit: 10})
		if err != nil || len(page.Rows) != 3 {
			t.Fatalf("página: %v", err)
		}
		for i := range page.Rows {
			if _, err := ds.Apply(ref("chaos_ap1"), []Change{{Kind: "update", Key: keyOf(page, i), Values: map[string]any{"v": 50 + i}}}); err != nil {
				t.Errorf("BUG editar fila %d de clave bigint grande (%v): %v", i, keyOf(page, i), err)
			}
		}
		// valor que se escribe en una columna bigint desde la interfaz (número y texto)
		if _, err := ds.Apply(ref("chaos_ap1"), []Change{{Kind: "update", Key: keyOf(page, 0), Values: map[string]any{"id": "9007199254740995"}}}); err != nil {
			t.Errorf("BUG cambiar una clave a un bigint grande enviado como texto: %v", err)
		}

		// tabla sin clave: duplicados y NULL en la clave
		other.Exec("DROP TABLE IF EXISTS chaos_ap2")
		if _, err := other.Exec("CREATE TABLE chaos_ap2 (a int, b varchar(10), v int)"); err != nil {
			t.Fatal(err)
		}
		other.Exec("INSERT INTO chaos_ap2 VALUES (1, 'x', 0), (1, 'x', 0), (2, NULL, 0), (NULL, NULL, 0)")
		page, _ = ds.Page(PageRequest{Table: ref("chaos_ap2"), Limit: 10})
		kd := func(r int) map[string]any { return keyOf(page, r) }
		before := chaosCountTable(t, other, "chaos_ap2")
		if _, err := ds.Apply(ref("chaos_ap2"), []Change{{Kind: "delete", Key: kd(0)}}); err == nil {
			t.Errorf("BUG se borró una fila duplicada sin avisar")
		}
		if n := chaosCountTable(t, other, "chaos_ap2"); n != before {
			t.Errorf("BUG el borrado de filas duplicadas dejó %d filas (había %d): debía revertirse", n, before)
		}
		for r := 2; r < 4; r++ {
			if _, err := ds.Apply(ref("chaos_ap2"), []Change{{Kind: "update", Key: kd(r), Values: map[string]any{"v": 9}}}); err != nil {
				t.Errorf("BUG editar fila con NULL en la clave (%v): %v", kd(r), err)
			}
		}
		// dos cambios, el segundo inválido: ninguno se aplica
		if _, err := ds.Apply(ref("chaos_ap2"), []Change{{Kind: "update", Key: kd(2), Values: map[string]any{"v": 77}}, {Kind: "update", Key: kd(2), Values: map[string]any{"v": "no es un número"}}}); err == nil {
			t.Errorf("el valor inválido debía fallar")
		}
		var v int
		other.QueryRow("SELECT v FROM chaos_ap2 WHERE a = 2").Scan(&v)
		if v == 77 {
			t.Errorf("BUG un lote con un cambio inválido aplicó el primero")
		}
		other.Exec("DROP TABLE chaos_ap1")
		other.Exec("DROP TABLE chaos_ap2")
	})
}

func chaosCountTable(t *testing.T, db *sql.DB, tbl string) int {
	var n int
	if err := db.QueryRow("SELECT count(*) FROM " + tbl).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
