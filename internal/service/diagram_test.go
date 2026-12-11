package service

import "testing"

func TestBuildDiagramSQLite(t *testing.T) {
	_, db := newData(t)
	for _, q := range []string{
		`CREATE TABLE padre (id INTEGER PRIMARY KEY, codigo TEXT NOT NULL)`,
		`CREATE TABLE hijo (id INTEGER PRIMARY KEY, padre_id INT NOT NULL, FOREIGN KEY (padre_id) REFERENCES padre (id))`,
		`CREATE VIEW v_hijo AS SELECT id FROM hijo`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	dg, err := buildDiagram(t.Context(), db, mustDialect(t), "main", "")
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]DiagramTable{}
	for _, tb := range dg.Tables {
		by[tb.Name] = tb
	}
	if _, ok := by["v_hijo"]; ok {
		t.Error("las vistas no van en el diagrama")
	}
	h, ok := by["hijo"]
	if !ok || dg.Total != len(dg.Tables) || len(dg.Errors) != 0 {
		t.Fatalf("diagrama: %+v", dg)
	}
	if len(h.Columns) != 2 || len(h.ForeignKeys) != 1 || h.ForeignKeys[0].RefTable != "padre" || h.ForeignKeys[0].Columns[0] != "padre_id" || h.ForeignKeys[0].RefColumns[0] != "id" {
		t.Errorf("hijo: %+v", h)
	}
	if p := by["padre"]; len(p.ForeignKeys) != 0 || p.ForeignKeys == nil {
		t.Errorf("padre: las claves deben ser [] y no null: %+v", p)
	}
	for i := 1; i < len(dg.Tables); i++ {
		if dg.Tables[i-1].Name > dg.Tables[i].Name {
			t.Error("las tablas deben salir ordenadas por nombre")
		}
	}
}

func TestDiagramRefSchema(t *testing.T) {
	for _, c := range []struct{ schema, db, ref, want string }{
		{"", "tienda", "tienda", ""},          // MySQL: la misma base es local
		{"", "tienda", "otra", "otra"},        // MySQL: otra base es externa
		{"", "main", "", ""},                  // SQLite
		{"public", "app", "public", "public"}, // PostgreSQL: mismo esquema
		{"public", "app", "ventas", "ventas"}, // PostgreSQL: otro esquema
		{"dbo", "dbo", "dbo", "dbo"},          // una base llamada como el esquema no se confunde
	} {
		if got := diagramRefSchema(c.schema, c.db, c.ref); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
}
