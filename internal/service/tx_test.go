package service

import (
	"fmt"
	"testing"
)

func itemCount(t *testing.T, q *QueryService, tab string) int64 {
	t.Helper()
	res, err := q.Execute("c", tab, "p", "", "SELECT count(*) FROM items", false)
	if err != nil || res.Error != "" {
		t.Fatalf("%v %+v", err, res)
	}
	return res.Results[0].Result.Rows[0][0].(int64)
}

func TestManualTransactionRollback(t *testing.T) {
	_, db := newData(t)
	q := NewQueryService(fakePools{db, mustDialect(t)}, nil)
	before := itemCount(t, q, "")

	res, err := q.Execute("q", "tab1", "p", "", "INSERT INTO items (id, nombre) VALUES (901, 'a'); INSERT INTO items (id, nombre) VALUES (902, 'b')", true)
	if err != nil || res.Error != "" {
		t.Fatalf("%v %+v", err, res)
	}
	if st := q.TxState("tab1"); !st.Active || st.Statements != 2 || st.StartedAt == 0 || st.Failed {
		t.Errorf("estado: %+v", st)
	}
	if q.TxState("otra").Active || q.OpenTxCount() != 1 {
		t.Error("la transacción es de la pestaña, no global")
	}
	// Dentro de la transacción (aunque se pida auto: la pestaña ya la tiene) se ven los cambios.
	if got := itemCount(t, q, "tab1"); got != before+2 {
		t.Errorf("dentro de la transacción: %d, want %d", got, before+2)
	}
	if err := q.Rollback("tab1"); err != nil {
		t.Fatal(err)
	}
	if q.TxState("tab1").Active || q.OpenTxCount() != 0 {
		t.Error("tras el Rollback no debe quedar transacción")
	}
	if got := itemCount(t, q, ""); got != before {
		t.Errorf("tras el Rollback: %d filas, want %d", got, before)
	}
	if err := q.Rollback("tab1"); err == nil {
		t.Error("sin transacción, Rollback debe fallar")
	}
}

func TestManualTransactionCommit(t *testing.T) {
	_, db := newData(t)
	q := NewQueryService(fakePools{db, mustDialect(t)}, nil)
	before := itemCount(t, q, "")
	if _, err := q.Execute("q", "tab1", "p", "", "INSERT INTO items (id, nombre) VALUES (903, 'c')", true); err != nil {
		t.Fatal(err)
	}
	if err := q.Commit("tab1"); err != nil {
		t.Fatal(err)
	}
	if got := itemCount(t, q, ""); got != before+1 {
		t.Errorf("tras el Commit: %d, want %d", got, before+1)
	}
}

func TestAutoCommitWithATabIDStaysAuto(t *testing.T) {
	_, db := newData(t)
	q := NewQueryService(fakePools{db, mustDialect(t)}, nil)
	before := itemCount(t, q, "")
	if _, err := q.Execute("q", "tab1", "p", "", "INSERT INTO items (id, nombre) VALUES (904, 'd')", false); err != nil {
		t.Fatal(err)
	}
	if q.TxState("tab1").Active {
		t.Error("en modo automático no se abre transacción")
	}
	if got := itemCount(t, q, ""); got != before+1 {
		t.Errorf("%d, want %d", got, before+1)
	}
}

func TestManualTransactionKeepsGoingAfterAnError(t *testing.T) {
	_, db := newData(t)
	q := NewQueryService(fakePools{db, mustDialect(t)}, nil)
	before := itemCount(t, q, "")
	q.Execute("q", "tab1", "p", "", "INSERT INTO items (id, nombre) VALUES (905, 'e')", true)
	res, _ := q.Execute("q", "tab1", "p", "", "SELEC mal", true)
	if res.Error == "" || res.TxLost {
		t.Fatalf("el error no debe perder la transacción en SQLite: %+v", res)
	}
	if st := q.TxState("tab1"); !st.Active || st.Statements != 2 {
		t.Errorf("estado: %+v", st)
	}
	if err := q.Commit("tab1"); err != nil {
		t.Fatal(err)
	}
	if got := itemCount(t, q, ""); got != before+1 {
		t.Errorf("lo anterior al error se confirma: %d, want %d", got, before+1)
	}
}

func TestManualTransactionRefusesAnotherDatabase(t *testing.T) {
	_, db := newData(t)
	q := NewQueryService(fakePools{db, mustDialect(t)}, nil)
	if _, err := q.Execute("q", "tab1", "p", "main", "SELECT 1", true); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Execute("q", "tab1", "p", "otra", "SELECT 1", true); err == nil {
		t.Error("cambiar de base con una transacción abierta debe fallar")
	}
	if _, err := q.Execute("q", "tab1", "otro-perfil", "main", "SELECT 1", true); err == nil {
		t.Error("cambiar de conexión con una transacción abierta debe fallar")
	}
	q.Rollback("tab1")
}

func TestRollbackForClosesOnlyTheMatchingTransactions(t *testing.T) {
	_, db := newData(t)
	q := NewQueryService(fakePools{db, mustDialect(t)}, nil)
	before := itemCount(t, q, "")
	for i, tab := range []string{"a", "b"} {
		profile := []string{"p1", "p2"}[i]
		if _, err := q.Execute("q", tab, profile, "", fmt.Sprintf("INSERT INTO items (id, nombre) VALUES (%d, 'x')", 910+i), true); err != nil {
			t.Fatal(err)
		}
	}
	q.rollbackFor("p1", nil)
	if q.TxState("a").Active || !q.TxState("b").Active {
		t.Error("solo debe cerrarse la del perfil p1")
	}
	q.rollbackFor("", nil)
	if q.OpenTxCount() != 0 {
		t.Error("perfil vacío cierra todas")
	}
	if got := itemCount(t, q, ""); got != before {
		t.Errorf("nada debe haberse confirmado: %d filas, want %d", got, before)
	}
}

func TestFetchMoreReadsInsideTheTransaction(t *testing.T) {
	q, _ := bigTable(t, 1500)
	// Dentro de la transacción se borran filas; el resto de la lectura debe verlo.
	if _, err := q.Execute("q", "tab1", "p", "", "DELETE FROM big WHERE n > 1200", true); err != nil {
		t.Fatal(err)
	}
	res, _ := q.Execute("q", "tab1", "p", "", "SELECT n FROM big ORDER BY n", true)
	if !res.Results[0].Reloadable {
		t.Fatal("1200 filas exceden el límite de 1000")
	}
	more, err := q.FetchMore("f", "tab1", "p", "", res.Results[0].SQL, 1000, 1000)
	if err != nil || len(more.Rows) != 200 {
		t.Errorf("%v %d filas, want 200", err, len(more.Rows))
	}
	q.Rollback("tab1")
}
