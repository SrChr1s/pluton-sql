package service

import (
	"strings"
	"testing"
)

// Ataques al divisor de sentencias: cada caso es un script que un usuario real pegaría. Un fallo aquí
// significa que el editor partiría mal el script (y lo ejecutaría roto).
func TestChaosSplit(t *testing.T) {
	cases := []struct {
		name, drv, script string
		want              []string
	}{
		// PostgreSQL 14+: cuerpo estándar con BEGIN ATOMIC (sin $$).
		{"pg begin atomic", "postgres",
			"CREATE FUNCTION f() RETURNS int LANGUAGE sql BEGIN ATOMIC SELECT 1; SELECT 2; END; SELECT 3",
			[]string{"CREATE FUNCTION f() RETURNS int LANGUAGE sql BEGIN ATOMIC SELECT 1; SELECT 2; END", "SELECT 3"}},
		{"pg procedure begin atomic", "postgres",
			"CREATE PROCEDURE p() LANGUAGE sql BEGIN ATOMIC INSERT INTO t VALUES (1); INSERT INTO t VALUES (2); END;",
			[]string{"CREATE PROCEDURE p() LANGUAGE sql BEGIN ATOMIC INSERT INTO t VALUES (1); INSERT INTO t VALUES (2); END"}},
		// MySQL/MariaDB: un trigger o procedimiento pegado sin DELIMITER (como lo hacen DBeaver o Workbench).
		{"mysql trigger sin delimiter", "mysql",
			"CREATE TRIGGER tg BEFORE INSERT ON t FOR EACH ROW BEGIN SET NEW.a = 1; SET NEW.b = 2; END; SELECT 1",
			[]string{"CREATE TRIGGER tg BEFORE INSERT ON t FOR EACH ROW BEGIN SET NEW.a = 1; SET NEW.b = 2; END", "SELECT 1"}},
		{"mysql procedure sin delimiter", "mysql",
			"CREATE PROCEDURE p() BEGIN SELECT 1; SELECT 2; END;",
			[]string{"CREATE PROCEDURE p() BEGIN SELECT 1; SELECT 2; END"}},
		{"mariadb begin not atomic", "mysql",
			"BEGIN NOT ATOMIC SELECT 1; SELECT 2; END;",
			[]string{"BEGIN NOT ATOMIC SELECT 1; SELECT 2; END"}},
		// SQLite: triggers con cuerpos raros.
		{"sqlite trigger con cadena END", "sqlite",
			"CREATE TRIGGER tg AFTER INSERT ON t BEGIN INSERT INTO log VALUES ('end; x'); UPDATE t SET a = CASE WHEN 1 THEN 2 END; END; SELECT 1",
			[]string{"CREATE TRIGGER tg AFTER INSERT ON t BEGIN INSERT INTO log VALUES ('end; x'); UPDATE t SET a = CASE WHEN 1 THEN 2 END; END", "SELECT 1"}},
		{"sqlite trigger if not exists", "sqlite",
			"CREATE TRIGGER IF NOT EXISTS tg AFTER INSERT ON t BEGIN SELECT 1; SELECT 2; END; SELECT 3",
			[]string{"CREATE TRIGGER IF NOT EXISTS tg AFTER INSERT ON t BEGIN SELECT 1; SELECT 2; END", "SELECT 3"}},
		{"sqlite begin transaction no es trigger", "sqlite",
			"BEGIN; INSERT INTO t VALUES (1); COMMIT",
			[]string{"BEGIN", "INSERT INTO t VALUES (1)", "COMMIT"}},
		// Cadenas y comentarios retorcidos.
		{"pg comentario con comilla", "postgres", "SELECT 1 -- it's\n; SELECT 2", []string{"SELECT 1 -- it's", "SELECT 2"}},
		{"pg bloque con comilla", "postgres", "SELECT 1 /* ' */; SELECT 2", []string{"SELECT 1 /* ' */", "SELECT 2"}},
		{"pg identificador con punto y coma", "postgres", `SELECT "a;b" FROM t; SELECT 2`, []string{`SELECT "a;b" FROM t`, "SELECT 2"}},
		{"pg escape E con barra", "postgres", `SELECT E'a\'b;c'; SELECT 2`, []string{`SELECT E'a\'b;c'`, "SELECT 2"}},
		{"pg cadena con barra final es completa", "postgres", `SELECT 'a\'; SELECT 2`, []string{`SELECT 'a\'`, "SELECT 2"}},
		{"pg unicode escape U&", "postgres", `SELECT U&'\0041;'; SELECT 2`, []string{`SELECT U&'\0041;'`, "SELECT 2"}},
		{"pg dollar con etiqueta distinta dentro", "postgres", "SELECT $a$ ; $b$ ; $a$; SELECT 2", []string{"SELECT $a$ ; $b$ ; $a$", "SELECT 2"}},
		{"pg parametro $1 no abre cuerpo", "postgres", "SELECT $1; SELECT $2", []string{"SELECT $1", "SELECT $2"}},
		{"pg dollar sin cerrar traga todo", "postgres", "SELECT $$ abc; SELECT 2", []string{"SELECT $$ abc; SELECT 2"}},
		{"pg comentario anidado", "postgres", "SELECT 1 /* a /* b */ ; */ ; SELECT 2", []string{"SELECT 1 /* a /* b */ ; */", "SELECT 2"}},
		{"mysql escape barra", "mysql", `SELECT 'it\'s;'; SELECT 2`, []string{`SELECT 'it\'s;'`, "SELECT 2"}},
		{"mysql doble guion sin espacio es resta", "mysql", "SELECT 1--1; SELECT 2", []string{"SELECT 1--1", "SELECT 2"}},
		{"mysql hash comentario", "mysql", "SELECT 1 # ;\n; SELECT 2", []string{"SELECT 1 # ;", "SELECT 2"}},
		{"mysql delimiter dentro de cadena", "mysql", "DELIMITER //\nSELECT 'a//b'//\nSELECT 2//", []string{"SELECT 'a//b'", "SELECT 2"}},
		{"mysql delimiter minusculas y ;;", "mysql", "delimiter ;;\nSELECT 1;;\nSELECT 2;;\ndelimiter ;\nSELECT 3;", []string{"SELECT 1", "SELECT 2", "SELECT 3"}},
		{"mysql delimiter sin argumento", "mysql", "DELIMITER\nSELECT 1; SELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"mysql columna llamada delimiter", "mysql", "SELECT delimiter FROM t; SELECT 2", []string{"SELECT delimiter FROM t", "SELECT 2"}},
		// Vacíos y basura.
		{"solo comentarios", "postgres", "-- a\n/* b */\n-- c", []string{}},
		{"solo punto y coma", "postgres", ";;;;", []string{}},
		{"vacio", "mysql", "", []string{}},
		{"crlf", "postgres", "SELECT 1;\r\nSELECT 2;\r\n", []string{"SELECT 1", "SELECT 2"}},
		{"cadena sin cerrar", "postgres", "SELECT 'abc; SELECT 2", []string{"SELECT 'abc; SELECT 2"}},
		{"nul y utf8 invalido", "postgres", "SELECT 1;\x00;SELECT '\xff'", []string{"SELECT 1", "\x00", "SELECT '\xff'"}},
		// SQL Server.
		{"mssql go en cadena multilinea", "mssql", "SELECT 'a\nGO\nb'\nGO\nSELECT 2", []string{"SELECT 'a\nGO\nb'", "SELECT 2"}},
		{"mssql go en corchetes", "mssql", "SELECT [a\nGO\nb]\nGO\nSELECT 2", []string{"SELECT [a\nGO\nb]", "SELECT 2"}},
		{"mssql go minusculas con comentario", "mssql", "SELECT 1\ngo -- fin\nSELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"mssql go indentado", "mssql", "SELECT 1\n   GO   \nSELECT 2", []string{"SELECT 1", "SELECT 2"}},
		{"mssql goto no es go", "mssql", "SELECT 1\nGOTO x\nSELECT 2", []string{"SELECT 1\nGOTO x\nSELECT 2"}},
		{"mssql go con numero enorme", "mssql", "SELECT 1\nGO 99999999999999999999\nSELECT 2", []string{"SELECT 1", "SELECT 2"}},
	}
	for _, c := range cases {
		got := []string{}
		for _, st := range splitStatements(c.script, c.drv) {
			if st.From < 0 || st.From+len(st.SQL) > len(c.script) || c.script[st.From:st.From+len(st.SQL)] != st.SQL {
				t.Errorf("BUG %s: desplazamiento %d incoherente con %q", c.name, st.From, st.SQL)
			}
			got = append(got, strings.TrimSpace(st.SQL))
		}
		if strings.Join(got, "\x01") != strings.Join(c.want, "\x01") {
			t.Errorf("BUG %s:\n   got  %q\n   want %q", c.name, got, c.want)
		}
	}
}

// Ataques a la detección de «solo lectura» (decide si FetchMore y EXPLAIN ANALYZE pueden re-ejecutar o no revertir).
func TestChaosReadOnly(t *testing.T) {
	cases := []struct {
		sql, drv string
		ro       bool
	}{
		{"SELECT nextval('s')", "postgres", false},        // tiene efectos
		{"SELECT setval('s', 1)", "postgres", false},      // tiene efectos
		{"SELECT * FROM t FOR UPDATE", "postgres", false}, // bloquea filas
		{"SELECT * FROM t FOR SHARE", "postgres", false},  // bloquea filas
		{"SELECT * FROM t LOCK IN SHARE MODE", "mysql", false},
		{"SELECT * INTO nueva FROM t", "postgres", false},
		{"SELECT * FROM t INTO OUTFILE '/tmp/x'", "mysql", false},
		{"SELECT pg_terminate_backend(1)", "postgres", false},
		{"SELECT pg_advisory_lock(1)", "postgres", false},
		{"SELECT GET_LOCK('a', 1)", "mysql", false},
		{"SELECT 1", "postgres", true},
		{"select\n1", "mysql", true},
		{"EXPLAIN ANALYZE DELETE FROM t", "postgres", false},
		{"EXPLAIN SELECT 1", "postgres", true},
		{"SHOW TABLES", "mysql", true},
		{"TABLE t", "postgres", true},
		{"CALL p()", "mysql", false},
		{"EXEC sp_who", "mssql", false},
		{"WITH x AS (SELECT 1) INSERT INTO t SELECT * FROM x", "postgres", false},
		{"/* x */ SELECT 1", "postgres", true},
		{"(SELECT 1) UNION (SELECT 2)", "postgres", true},
	}
	for _, c := range cases {
		if got := isReadOnlySelect(c.sql, c.drv); got != c.ro {
			t.Errorf("BUG isReadOnlySelect(%q, %s) = %v, want %v", c.sql, c.drv, got, c.ro)
		}
	}
}

// Ataques a mayReturnRows: una sentencia que sí devuelve filas pero se ejecutaría como si no (filas descartadas).
func TestChaosReturnsRows(t *testing.T) {
	yes := []struct{ q, drv string }{
		{"INSERT INTO t VALUES (1) RETURNING id", "postgres"},
		{"UPDATE t SET a = 1 RETURNING *", "sqlite"},
		{"DELETE FROM t RETURNING *", "mysql"},
		{"CALL p()", "mysql"},
		{"EXEC sp_who", "mssql"},
		{"EXECUTE sp_who", "mssql"},
		{"DECLARE @x INT = 1; SELECT @x", "mssql"},
		{"SET NOCOUNT ON; SELECT 1", "mssql"},
		{"IF 1 = 1 SELECT 1", "mssql"},
		{"BEGIN TRY SELECT 1 END TRY BEGIN CATCH SELECT 2 END CATCH", "mssql"},
		{"INSERT INTO t OUTPUT inserted.* VALUES (1)", "mssql"},
		{"MERGE INTO t USING s ON 1=1 WHEN MATCHED THEN UPDATE SET a=1 RETURNING *", "postgres"},
		{"FETCH ALL FROM c", "postgres"},
		{"HELP 'contents'", "mysql"},
		{"ANALYZE TABLE t", "mysql"},
		{"CHECK TABLE t", "mysql"},
		{"OPTIMIZE TABLE t", "mysql"},
		{"VALUES (1)", "postgres"},
		{"PRAGMA table_info(t)", "sqlite"},
	}
	for _, c := range yes {
		if !mayReturnRows(c.q, c.drv) {
			t.Errorf("BUG mayReturnRows(%q, %s) = false: el resultado se descarta", c.q, c.drv)
		}
	}
	// Y las que no devuelven filas siguen yendo por Exec, que da las filas afectadas.
	for _, c := range []struct{ q, drv string }{
		{"INSERT INTO t VALUES (1)", "postgres"}, {"UPDATE t SET a = 1", "mysql"}, {"DELETE FROM t", "mssql"},
		{"CREATE TABLE x (a int)", "postgres"}, {"SET search_path TO x", "postgres"}, {"SET @a = 1", "mysql"},
		{"BEGIN TRAN", "mssql"}, {"INSERT INTO t SELECT * FROM s", "mssql"}, {"USE db", "mysql"},
		{"INSERT INTO returning_log VALUES (1)", "postgres"}, {"UPDATE t SET a = 'RETURNING'", "postgres"},
	} {
		if mayReturnRows(c.q, c.drv) {
			t.Errorf("BUG mayReturnRows(%q, %s) = true: se perdería el recuento de filas afectadas", c.q, c.drv)
		}
	}
}

func TestTxControlError(t *testing.T) {
	cases := []struct {
		script, drv string
		bad         bool
	}{
		{"COMMIT", "postgres", true},
		{"INSERT INTO t VALUES (1); commit;", "mysql", true},
		{"ROLLBACK", "mssql", true},
		{"ROLLBACK TO SAVEPOINT a", "postgres", false},
		{"ROLLBACK TO a", "mysql", false},
		{"ROLLBACK TRAN sp1", "mssql", false},
		{"ROLLBACK TRAN", "mssql", true},
		{"SAVEPOINT a; RELEASE SAVEPOINT a", "postgres", false},
		{"START TRANSACTION", "mysql", true},
		{"BEGIN", "mysql", true},
		{"BEGIN NOT ATOMIC SELECT 1; END", "mysql", false},
		{"BEGIN", "postgres", false},
		{"BEGIN TRAN", "mssql", true},
		{"BEGIN TRY SELECT 1 END TRY BEGIN CATCH SELECT 2 END CATCH", "mssql", false},
		{"BEGIN TRY SELECT 1 END TRY BEGIN CATCH ROLLBACK TRAN END CATCH", "mssql", true},
		{"IF @@TRANCOUNT > 0 ROLLBACK", "mssql", true},
		{"SELECT 1; ROLLBACK TRAN sp1", "mssql", false},
		{"SELECT 'COMMIT'", "postgres", false},
		{"-- COMMIT\nSELECT 1", "mysql", false},
		{"END", "postgres", true},
		{"SELECT 1 /* x */", "sqlite", false},
	}
	for _, c := range cases {
		i, _ := txControlError(splitStatements(c.script, c.drv), c.drv)
		if (i > 0) != c.bad {
			t.Errorf("txControlError(%q, %s): bad=%v, want %v", c.script, c.drv, i > 0, c.bad)
		}
	}
}

func TestCapCell(t *testing.T) {
	long := strings.Repeat("é", 10) // 20 bytes
	if got := capCell(long, 0); got != long {
		t.Errorf("sin tope no recorta: %v", got)
	}
	if got := capCell(long, 100); got != long {
		t.Errorf("bajo el tope no recorta: %v", got)
	}
	got, _ := capCell(long, 5).(string)
	if !strings.HasPrefix(got, "éé… (recortado: 20 bytes") { // 5 bytes caen a mitad de una é: se queda en 4
		t.Errorf("recorte por límite de carácter: %q", got)
	}
	if got := capCell(int64(5), 1); got != int64(5) {
		t.Errorf("no toca otros tipos: %v", got)
	}
}
