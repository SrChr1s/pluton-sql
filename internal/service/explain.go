package service

import (
	"errors"
	"fmt"

	"github.com/SrChr1s/pluton-sql/internal/driver"
)

// Explain devuelve el plan de ejecución de una sentencia. Sin analyze no se ejecuta nada. Con analyze se
// ejecuta de verdad para traer filas y tiempos reales: una sentencia que escribe se ejecuta dentro de una
// transacción que se revierte después; si la pestaña tiene una transacción manual abierta, dentro de ella y
// sin revertirla (lo que escriba sigue pendiente de Commit).
func (s *QueryService) Explain(queryID, tabID, profileID, database, sqlText string, analyze bool) (*driver.Plan, error) {
	ctx, done := s.track(queryID)
	defer done()
	db, d, err := s.pools.Get(ctx, profileID, database)
	if err != nil {
		return nil, err
	}
	ex, ok := d.(driver.Explainer)
	if !ok {
		return nil, fmt.Errorf("este motor (%s) no sabe dar el plan de ejecución", d.Name())
	}
	stmts := splitStatements(sqlText, d.Name())
	if len(stmts) != 1 || stmts[0].Count != 1 {
		return nil, errors.New("el plan se calcula para una sola sentencia: selecciónala o pon el cursor en ella")
	}
	stmt := stmts[0].SQL
	if d.Name() == "sqlite" {
		analyze = false // SQLite no ejecuta para medir
	}
	if analyze && d.Name() == "mysql" && !isReadOnlySelect(stmt, d.Name()) {
		return nil, errors.New("MySQL y MariaDB solo analizan ejecutando la sentencia de verdad, y no se puede revertir con seguridad: usa el plan sin analizar")
	}

	if t, err := s.txFor(ctx, tabID, profileID, database, false, db, d.Name()); err != nil {
		return nil, err
	} else if t != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		var plan *driver.Plan
		err := t.guarded(ctx, func() (e error) { plan, e = ex.Explain(ctx, t.tx, stmt, analyze); return })
		return plan, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	// Con ANALYZE la sentencia se ejecuta: en PostgreSQL y SQL Server siempre dentro de una transacción que se
	// revierte. No basta con mirar si el texto «escribe»: un SELECT puede llamar a una función que sí lo hace.
	if !analyze || (d.Name() != "postgres" && d.Name() != "mssql") {
		return ex.Explain(ctx, conn, stmt, analyze)
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }() // lo que la sentencia haya escrito se descarta siempre
	return ex.Explain(ctx, tx, stmt, analyze)
}
