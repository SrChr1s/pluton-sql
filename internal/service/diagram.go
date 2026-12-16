package service

import (
	"context"
	"database/sql"
	"sort"
	"sync"

	"github.com/SrChr1s/pluton-sql/internal/driver"
)

// maxDiagramTables acota el diagrama: más cajas que esto no se pueden leer ni disponer con sentido.
const maxDiagramTables = 200

// diagramWorkers es cuántas tablas se leen a la vez (cada una son dos consultas de catálogo).
const diagramWorkers = 8

// DiagramTable es una tabla del diagrama con sus columnas y las claves foráneas que salen de ella.
type DiagramTable struct {
	Schema      string                  `json:"schema"`
	Name        string                  `json:"name"`
	Columns     []driver.ColumnInfo     `json:"columns"`
	ForeignKeys []driver.ForeignKeyInfo `json:"foreignKeys"`
}

// Diagram es el contenido de un esquema para dibujarlo como diagrama entidad-relación.
type Diagram struct {
	Tables []DiagramTable `json:"tables"`
	// Total es el número de tablas del esquema; si supera len(Tables), el diagrama está truncado.
	Total int `json:"total"`
	// Errors lista las tablas cuya estructura no se pudo leer (se dibujan sin columnas).
	Errors []string `json:"errors"`
}

// Diagram lee las tablas (no las vistas) de un esquema con sus columnas y claves foráneas.
func (s *SchemaService) Diagram(profileID, database, schema string) (*Diagram, error) {
	c, cancel := context.WithTimeout(context.Background(), dataTimeout)
	defer cancel()
	db, d, err := s.sess.Get(c, profileID, database)
	if err != nil {
		return nil, err
	}
	return buildDiagram(c, db, d, database, schema)
}

func buildDiagram(c context.Context, db *sql.DB, d driver.Dialect, database, schema string) (*Diagram, error) {
	all, err := d.ListTables(c, db, schema)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, t := range all {
		if t.Type != "view" {
			names = append(names, t.Name)
		}
	}
	sort.Strings(names)
	out := &Diagram{Tables: []DiagramTable{}, Total: len(names), Errors: []string{}}
	if len(names) > maxDiagramTables {
		names = names[:maxDiagramTables]
	}

	tables := make([]DiagramTable, len(names))
	errs := make([]string, len(names))
	if bulk, ok := d.(driver.BulkReader); ok && bulkDiagram(c, db, bulk, database, schema, names, tables) {
		out.Tables = tables
		return out, nil
	}
	sem := make(chan struct{}, diagramWorkers)
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			t := DiagramTable{Schema: schema, Name: name, Columns: []driver.ColumnInfo{}, ForeignKeys: []driver.ForeignKeyInfo{}}
			cols, err := d.ListColumns(c, db, schema, name)
			if err == nil {
				var fks []driver.ForeignKeyInfo
				if fks, err = d.ListForeignKeys(c, db, schema, name); err == nil && fks != nil {
					for i := range fks {
						fks[i].RefSchema = diagramRefSchema(schema, database, fks[i].RefSchema)
					}
					t.ForeignKeys = fks
				}
				if cols != nil {
					t.Columns = cols
				}
			}
			if err != nil {
				errs[i] = name + ": " + err.Error()
			}
			tables[i] = t
		}()
	}
	wg.Wait()
	out.Tables = tables
	for _, e := range errs {
		if e != "" {
			out.Errors = append(out.Errors, e)
		}
	}
	return out, nil
}

// diagramRefSchema normaliza el esquema de destino de una clave foránea para que el diagrama sepa si es del mismo
// esquema (queda igual a schema) o de otro. MySQL no tiene esquemas y devuelve el nombre de la base: si es la
// misma, la clave es local ("").
func diagramRefSchema(schema, database, ref string) string {
	if schema == "" && ref == database {
		return ""
	}
	return ref
}

// referencingTables devuelve, ordenadas, las tablas del esquema (distintas de la propia) con una clave foránea que
// apunta a table. Sirve para avisar antes de borrarla.
func referencingTables(c context.Context, db *sql.DB, d driver.Dialect, database, schema, table string) ([]string, error) {
	dg, err := buildDiagram(c, db, d, database, schema)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, t := range dg.Tables {
		if t.Name == table || seen[t.Name] {
			continue
		}
		for _, fk := range t.ForeignKeys {
			if fk.RefTable == table && (fk.RefSchema == "" || fk.RefSchema == schema) {
				seen[t.Name] = true
				out = append(out, t.Name)
				break
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

// bulkDiagram rellena tables con dos consultas para todas las tablas. Si alguna falla devuelve false y el llamador
// usa el camino tabla a tabla, que además informa de los errores por tabla.
func bulkDiagram(c context.Context, db *sql.DB, bulk driver.BulkReader, database, schema string, names []string, tables []DiagramTable) bool {
	cols, err := bulk.ListColumnsFor(c, db, schema, names)
	if err != nil {
		return false
	}
	fks, err := bulk.ListForeignKeysFor(c, db, schema, names)
	if err != nil {
		return false
	}
	for i, name := range names {
		t := DiagramTable{Schema: schema, Name: name, Columns: []driver.ColumnInfo{}, ForeignKeys: []driver.ForeignKeyInfo{}}
		if cs := cols[name]; cs != nil {
			t.Columns = cs
		}
		if fs := fks[name]; fs != nil {
			for j := range fs {
				fs[j].RefSchema = diagramRefSchema(schema, database, fs[j].RefSchema)
			}
			t.ForeignKeys = fs
		}
		tables[i] = t
	}
	return true
}
