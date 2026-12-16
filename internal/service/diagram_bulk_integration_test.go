//go:build integration

package service

import (
	"context"
	"database/sql"
	"reflect"
	"testing"

	"github.com/SrChr1s/pluton-sql/internal/driver"
)

type noBulk struct{ driver.Dialect } // el embebido oculta BulkReader

// El diagrama por lotes devuelve lo mismo que el camino tabla a tabla.
func TestDiagramBulkMatchesPerTable(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		_, d, _ := q.pools.Get(context.Background(), "p", "")
		if _, ok := d.(driver.BulkReader); !ok {
			t.Skip("el motor no tiene lectura por lotes")
		}
		for _, s := range []string{"DROP TABLE IF EXISTS bk_c", "DROP TABLE IF EXISTS bk_p", "DROP TABLE IF EXISTS bk_solo"} {
			other.Exec(s)
		}
		must(t, other, "CREATE TABLE bk_p (a int NOT NULL, b int NOT NULL, nombre varchar(20) DEFAULT 'x', PRIMARY KEY (a, b))")
		must(t, other, "CREATE TABLE bk_c (id int PRIMARY KEY, pa int, pb int, otro int, CONSTRAINT fk_bk FOREIGN KEY (pa, pb) REFERENCES bk_p (a, b) ON DELETE CASCADE, CONSTRAINT fk_bk2 FOREIGN KEY (otro) REFERENCES bk_c (id))")
		must(t, other, "CREATE TABLE bk_solo (z int)")
		t.Cleanup(func() {
			other.Exec("DROP TABLE IF EXISTS bk_c")
			other.Exec("DROP TABLE IF EXISTS bk_p")
			other.Exec("DROP TABLE IF EXISTS bk_solo")
		})
		ctx := context.Background()
		bulk, err := buildDiagram(ctx, db, d, "pluton", schemaOf(e))
		if err != nil {
			t.Fatal(err)
		}
		slow, err := buildDiagram(ctx, db, noBulk{d}, "pluton", schemaOf(e))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(bulk, slow) {
			t.Errorf("BUG el diagrama por lotes difiere del tabla a tabla:\n%+v\n%+v", bulk, slow)
		}
		found := 0
		for _, tb := range bulk.Tables {
			if tb.Name == "bk_c" {
				found++
				if len(tb.ForeignKeys) != 2 || len(tb.ForeignKeys[0].Columns)+len(tb.ForeignKeys[1].Columns) != 3 {
					t.Errorf("claves foráneas de bk_c: %+v", tb.ForeignKeys)
				}
			}
		}
		if found != 1 {
			t.Errorf("bk_c no está en el diagrama")
		}
	})
}
