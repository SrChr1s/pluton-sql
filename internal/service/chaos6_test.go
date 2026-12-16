//go:build integration

package service

import (
	"database/sql"
	"fmt"
	"testing"
)

// Cortar la lectura de un resultado enorme descarta la conexión: no debe filtrar conexiones ni romper lo siguiente.
func TestChaosAbortedReadKeepsPoolHealthy(t *testing.T) {
	forEngines(t, func(t *testing.T, e chaosEngine, q *QueryService, db, other *sql.DB) {
		db.SetMaxOpenConns(3)
		other.Exec("DELETE FROM chaos_t")
		for i := 0; i < 3000; i++ {
			if _, err := other.Exec(fmt.Sprintf("INSERT INTO chaos_t VALUES (%d)", i)); err != nil {
				t.Fatal(err)
			}
			if i == 50 {
				break
			}
		}
		// 3 000 filas son suficientes para pasar el límite de 1000 sin una tabla enorme
		switch e.name {
		case "postgres":
			other.Exec("INSERT INTO chaos_t SELECT g FROM generate_series(1000, 4000) g")
		case "mysql":
			other.Exec("INSERT INTO chaos_t SELECT seq FROM seq_1000_to_4000")
		case "mssql":
			other.Exec("INSERT INTO chaos_t SELECT TOP 3000 1000 + ROW_NUMBER() OVER (ORDER BY (SELECT NULL)) FROM sys.all_objects a CROSS JOIN sys.all_objects b")
		}
		n := chaosCount(t, other)
		if n <= 1000 {
			t.Fatalf("hacen falta más de 1000 filas, hay %d", n)
		}
		for i := 0; i < 40; i++ {
			res, err := q.Execute("q", "", "p", "", "SELECT * FROM chaos_t", false)
			if err != nil || res.Error != "" || len(res.Results) != 1 || len(res.Results[0].Result.Rows) != 1000 || !res.Results[0].Result.Truncated {
				t.Fatalf("iteración %d: %v %+v", i, err, res)
			}
		}
		if st := db.Stats(); st.OpenConnections > 3 {
			t.Errorf("BUG hay %d conexiones abiertas con un máximo de 3 tras cortar lecturas", st.OpenConnections)
		}
		// Una sentencia truncada seguida de otra: la primera no se corta y las dos devuelven su resultado.
		res, _ := q.Execute("q", "", "p", "", "SELECT * FROM chaos_t; SELECT 7", false)
		if res.Error != "" || len(res.Results) != 2 || len(res.Results[0].Result.Rows) != 1000 || res.Results[1].Result.Rows[0][0] == nil {
			t.Errorf("BUG script con un resultado truncado y otra sentencia: err=%q resultados=%d", res.Error, len(res.Results))
		}
		// Cargar más filas y la lectura normal siguen funcionando tras muchos cortes.
		more, err := q.FetchMore("q", "", "p", "", "SELECT * FROM chaos_t", 1000, 1000)
		if err != nil || len(more.Rows) != 1000 {
			t.Errorf("FetchMore: %v %+v", err, more)
		}
		for i := 0; i < 20; i++ {
			if _, err := q.FetchMore("q", "", "p", "", "SELECT * FROM chaos_t", 0, 1000); err != nil {
				t.Fatal(err)
			}
		}
		if got := chaosCount(t, db); got != n {
			t.Errorf("el pool devuelve %d filas, se esperaban %d", got, n)
		}
		// En una transacción manual no se corta: la transacción sigue viva tras leer una página truncada.
		if r, err := q.Execute("q", "tab1", "p", "", "INSERT INTO chaos_t VALUES (99999)", true); err != nil || r.Error != "" {
			t.Fatalf("%v %+v", err, r)
		}
		if r, _ := q.Execute("q", "tab1", "p", "", "SELECT * FROM chaos_t", true); r.Error != "" || len(r.Results[0].Result.Rows) != 1000 {
			t.Fatalf("%+v", r)
		}
		r, _ := q.Execute("q", "tab1", "p", "", "SELECT count(*) FROM chaos_t WHERE id = 99999", true)
		if r.Error != "" || fmt.Sprint(r.Results[0].Result.Rows[0][0]) != "1" || r.TxLost {
			t.Errorf("BUG la transacción manual se perdió tras leer una página truncada: %+v", r)
		}
		q.Rollback("tab1")
	})
}
