package service

import (
	"encoding/json"
	"strings"
	"testing"
)

// SQLite: script de estructura + datos de objetos con particularidades (WITHOUT ROWID, columna generada,
// índice parcial y de expresión, trigger, vista, FK con acciones), borrar todo y ejecutarlo.
func TestChaosSQLiteScriptRoundTrip(t *testing.T) {
	q, db, _ := sqliteSvc(t)
	for _, s := range []string{
		`CREATE TABLE sp (a INTEGER, "we ird""col" TEXT DEFAULT 'it''s; -- x', b TEXT NOT NULL DEFAULT 'x', g INTEGER GENERATED ALWAYS AS (a * 2) VIRTUAL, h INTEGER GENERATED ALWAYS AS (a + 1) STORED, bl BLOB, PRIMARY KEY (a, b), CHECK (a > 0)) WITHOUT ROWID`,
		`CREATE TABLE sc (id INTEGER PRIMARY KEY AUTOINCREMENT, pa INTEGER, pb TEXT, note TEXT, FOREIGN KEY (pa, pb) REFERENCES sp (a, b) ON DELETE CASCADE ON UPDATE CASCADE)`,
		`CREATE UNIQUE INDEX sc_ix ON sc (note) WHERE note IS NOT NULL`,
		`CREATE INDEX "sc ix 2" ON sp (lower("we ird""col") DESC, b)`,
		`CREATE TABLE audit (n INTEGER)`,
		`CREATE TRIGGER sc_tr AFTER INSERT ON sc BEGIN INSERT INTO audit VALUES (NEW.id); INSERT INTO audit VALUES (NEW.id * 10); END`,
		`CREATE VIEW sv AS SELECT a, b FROM sp WHERE a > 1`,
		`INSERT INTO sp (a, "we ird""col", b, bl) VALUES (1, 'hola', 'x', X'DEAD'), (2, NULL, 'it''s', NULL), (3, 'multi' || char(10) || 'line\', 'z', X'')`,
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%v\n%s", err, s)
		}
	}
	// los datos de sc se insertan tras el trigger: audit queda con 2 filas por inserción
	db.Exec(`INSERT INTO sc (pa, pb, note) VALUES (1, 'x', 'n1'), (2, 'it''s', NULL), (2, 'it''s', NULL)`)
	db.Exec(`DELETE FROM audit`) // lo que el trigger escribió no es parte de lo que se compara con el script

	d := q.pools.(fakePools).d
	snap := func() string {
		var b strings.Builder
		for _, tbl := range []string{"sp", "sc", "sv", "audit"} {
			cols, _ := d.ListColumns(t.Context(), db, "", tbl)
			idx, _ := d.ListIndexes(t.Context(), db, "", tbl)
			fks, _ := d.ListForeignKeys(t.Context(), db, "", tbl)
			b.WriteString(strings.TrimSpace(strings.Join([]string{tbl, jsonOf(cols), jsonOf(idx), jsonOf(fks), snapshot(t, q, tbl)}, "\n")))
			b.WriteString("\n")
		}
		return b.String()
	}
	before := snap()
	ss := NewScriptService(q.pools, &Events{})
	res, err := ss.Generate("g", ScriptRequest{Profile: "p", Options: ScriptOptions{Mode: "both", IncludeDrop: true, IncludeIndexes: true, IncludeFKs: true, BatchRows: 100,
		Objects: []ScriptObject{{Name: "sp", Kind: "table"}, {Name: "sc", Kind: "table"}, {Name: "audit", Kind: "table"}, {Name: "sv", Kind: "view"}}}})
	if err != nil || len(res.Errors) > 0 {
		t.Fatalf("generar: %v %v", err, res.Errors)
	}
	for _, want := range []string{"WHERE", "TRIGGER", "WITHOUT ROWID", "GENERATED"} {
		if !strings.Contains(strings.ToUpper(res.Script), want) {
			t.Errorf("BUG el script omite %s:\n%s", want, res.Script)
		}
	}
	for _, fresh := range []bool{false, true} {
		if fresh {
			for _, s := range []string{"DROP VIEW sv", "DROP TABLE sc", "DROP TABLE sp", "DROP TABLE audit"} {
				db.Exec(s)
			}
		}
		r, err := q.Execute("q", "", "p", "", res.Script, false)
		if err != nil || r.Error != "" {
			t.Fatalf("BUG (borrando antes=%v) el script no se ejecuta: %v %s\n sentencia %d: %.300s\n%s", fresh, err, r.Error, r.ErrorStmt, r.ErrorSQL, res.Script)
		}
		db.Exec(`DELETE FROM audit WHERE 1`) // los triggers vuelven a escribir en audit al reinsertar los datos de sc
		if after := snap(); after != before {
			a, b := strings.Split(before, "\n"), strings.Split(after, "\n")
			for i := range a {
				if i < len(b) && a[i] != b[i] {
					t.Errorf("BUG (borrando antes=%v) difiere:\n antes:   %.400s\n después: %.400s", fresh, a[i], b[i])
				}
			}
		}
	}
}

func jsonOf(v any) string { b, _ := json.Marshal(v); return string(b) }

// snapshot de una tabla vía QueryService (compartido con los tests de integración, que lo definen allí).
func snapshot(t *testing.T, q *QueryService, tbl string) string {
	t.Helper()
	res, err := q.Execute("snap", "", "p", "", "SELECT * FROM "+tbl+" ORDER BY 1", false)
	if err != nil || res.Error != "" {
		t.Fatalf("snapshot: %v %q", err, res.Error)
	}
	b, _ := json.Marshal(res.Results[0].Result.Rows)
	return string(b)
}
