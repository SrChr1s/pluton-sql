package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/SrChr1s/pluton-sql/internal/history"
	"github.com/SrChr1s/pluton-sql/internal/transfer"
)

// SELECT a.id, b.id, id_2: los nombres deben salir únicos.
func TestChaosDedupeUnique(t *testing.T) {
	var buf bytes.Buffer
	w := transfer.NewCSV(&buf, transfer.CSVOptions{Header: true})
	if err := w.Begin([]string{"id", "id", "id_2", "id", "id_2"}); err != nil {
		t.Fatal(err)
	}
	w.End()
	names := strings.Split(strings.TrimSpace(buf.String()), ",")
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			t.Errorf("BUG cabecera con nombres repetidos: %v", names)
			return
		}
		seen[n] = true
	}
}

func TestChaosJSONNotHTMLEscaped(t *testing.T) {
	var buf bytes.Buffer
	w := transfer.NewJSON(&buf)
	w.Begin([]string{"a"})
	w.Row([]any{"<b>Tom & Jerry</b>"})
	w.End()
	if strings.Contains(buf.String(), "\\u003c") || strings.Contains(buf.String(), "\\u0026") {
		t.Errorf("BUG el JSON exportado escapa <, > y & como \\u003c…: %s", buf.String())
	}
	var back []map[string]string
	if err := json.Unmarshal(buf.Bytes(), &back); err != nil || back[0]["a"] != "<b>Tom & Jerry</b>" {
		t.Errorf("el JSON debe seguir siendo válido y exacto: %v %v", err, back)
	}
}

// El historial con entradas grandes se reescribe entero en cada ejecución: debe seguir siendo rápido.
func TestChaosHistoryAddIsFast(t *testing.T) {
	s := history.NewStore(filepath.Join(t.TempDir(), "h.json"))
	big := strings.Repeat("SELECT 1 FROM t WHERE a = 'x'; ", 1000) // ~31 KB
	for i := 0; i < history.MaxPerProfile; i++ {
		s.Add(history.Entry{Profile: "p", SQL: big + string(rune('a'+i%26)) + strings.Repeat("x", i), Database: "d"})
	}
	t0 := time.Now()
	for i := 0; i < 5; i++ {
		s.Add(history.Entry{Profile: "p", SQL: big + "nuevo" + strings.Repeat("y", i), Database: "d"})
	}
	per := time.Since(t0) / 5
	t.Logf("Add con el historial lleno: %v por ejecución", per)
	if per > 500*time.Millisecond {
		t.Errorf("BUG cada ejecución reescribe todo el historial: %v (Execute espera a que termine)", per)
	}
}

// Un history.json dañado no debe dejar el historial inservible para siempre.
func TestChaosHistoryCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "h.json")
	os.WriteFile(path, []byte(`[{"id":"a","profile":"p","sql":"SELECT 1"`), 0o600) // truncado
	s := history.NewStore(path)
	if err := s.Add(history.Entry{Profile: "p", SQL: "SELECT 2"}); err != nil {
		t.Logf("Add con archivo dañado: %v", err)
	}
	if err := s.Add(history.Entry{Profile: "p", SQL: "SELECT 3"}); err != nil {
		t.Errorf("BUG el historial no se recupera de un archivo dañado: %v", err)
	}
	if _, err := os.Stat(path + ".corrupt"); err != nil {
		t.Logf("no se conserva copia del archivo dañado")
	}
}

func TestChaosHistoryConcurrent(t *testing.T) {
	s := history.NewStore(filepath.Join(t.TempDir(), "h.json"))
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				s.Add(history.Entry{Profile: "p", SQL: strings.Repeat("x", g*100+i+1)})
				s.List("p", "x", 10)
			}
		}(g)
	}
	wg.Wait()
	if l, err := s.List("p", "", 1000); err != nil || len(l) == 0 {
		t.Errorf("%v %d", err, len(l))
	}
}

// Archivos .sql con finales de línea mezclados: guardar no debe cambiar líneas que no se tocaron.
func TestChaosSQLFileMixedEndings(t *testing.T) {
	p := filepath.Join(t.TempDir(), "m.sql")
	orig := "SELECT 1;\r\nSELECT 2;\nSELECT 3;\r\n"
	os.WriteFile(p, []byte(orig), 0o644)
	f, err := ReadSQLFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteSQLFile(p, f.Content, f.CRLF); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	if string(got) != orig {
		t.Logf("limitación conocida: abrir y guardar normaliza los finales de línea mezclados: %q → %q", orig, got)
	}
}

// Abrir una tubería (FIFO) no debe colgar la app.
func TestChaosSQLFileFIFO(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	p := filepath.Join(t.TempDir(), "fifo.sql")
	if err := syscall.Mkfifo(p, 0o644); err != nil {
		t.Skip(err)
	}
	within(t, 5*time.Second, "ReadSQLFile sobre una tubería", func() { ReadSQLFile(p) })
}

// El filtro de una tabla puede llevar «;» dentro de una cadena.
func TestChaosWhereClauseSemicolonInString(t *testing.T) {
	if _, err := whereClause("nombre = 'a;b'", "postgres"); err != nil {
		t.Errorf("BUG un «;» dentro de una cadena se rechaza como si fueran dos sentencias: %v", err)
	}
	if _, err := whereClause("1=1; DROP TABLE t", "postgres"); err == nil {
		t.Errorf("BUG dos sentencias deben rechazarse")
	}
}

// El lector de CSV conserva \r\n dentro de comillas y no se come campos ni filas.
func TestChaosCSVKeepsCRInQuotes(t *testing.T) {
	data := "id,t\r\n1,\"a\r\nb\"\r\n2,\"x\"\"y\r\n\"\"z\"\r\n3,plain\r\n4,\"solo\rCR\"\n"
	p := filepath.Join(t.TempDir(), "x.csv")
	os.WriteFile(p, []byte(data), 0o644)
	r, err := transfer.OpenCSV(p, ',', true)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	want := [][]string{{"1", "a\r\nb"}, {"2", "x\"y\r\n\"z"}, {"3", "plain"}, {"4", "solo\rCR"}}
	for i, w := range want {
		rec, err := r.Next()
		if err != nil || len(rec) != 2 || rec[0] != w[0] || rec[1] != w[1] {
			t.Fatalf("fila %d: %q %v, want %q", i, rec, err, w)
		}
	}
}

// Lectura en trozos de 1 byte y archivos grandes: el envoltorio no debe perder ni duplicar bytes.
func TestChaosCSVReaderChunks(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 5000; i++ {
		fmt.Fprintf(&b, "%d,\"línea\r\n%d\"\r\n", i, i)
	}
	p := filepath.Join(t.TempDir(), "big.csv")
	os.WriteFile(p, []byte(b.String()), 0o644)
	r, err := transfer.OpenCSV(p, ',', false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	n := 0
	for {
		rec, err := r.Next()
		if err != nil {
			break
		}
		if rec[1] != fmt.Sprintf("línea\r\n%d", n) {
			t.Fatalf("fila %d: %q", n, rec)
		}
		n++
	}
	if n != 5000 {
		t.Errorf("%d filas de 5000", n)
	}
}

func TestChaosDedupeTable(t *testing.T) {
	for _, cols := range [][]string{{"id", "id", "id"}, {"a", "a_2", "a"}, {"a", "a", "a_2"}, {"", "", ""}, {"x_2", "x", "x", "x_2"}} {
		var buf bytes.Buffer
		w := transfer.NewCSV(&buf, transfer.CSVOptions{Header: true})
		w.Begin(cols)
		w.End()
		got := strings.Split(strings.TrimRight(buf.String(), "\n"), ",")
		seen := map[string]bool{}
		for _, g := range got {
			if seen[g] && g != "" {
				t.Errorf("BUG %v → %v", cols, got)
			}
			seen[g] = true
		}
		if len(got) != len(cols) {
			t.Errorf("%v → %v", cols, got)
		}
	}
}

func TestChaosWhereClauseTrailingComment(t *testing.T) {
	w, err := whereClause("a = 1 -- solo este", "postgres")
	if err != nil || !strings.HasSuffix(w, "\n)") {
		t.Errorf("BUG un comentario final se comería el paréntesis: %q %v", w, err)
	}
}

func TestChaosIsTextual(t *testing.T) {
	for typ, want := range map[string]bool{
		"varchar(20)": true, "text": true, "character varying": true, "nvarchar(max)": true, "longtext": true, "set('a','b')": true,
		"datetimeoffset": false, "datetimeoffset(3)": false, "text[]": false, "_text": true, "integer[]": false, "ARRAY": false,
		"int": false, "date": false, "uuid": false, "numeric(10,2)": false, "enum('a','b')": false, "timestamp with time zone": false,
	} {
		if got := isTextual(typ); got != want {
			t.Errorf("BUG isTextual(%q) = %v, want %v (si no, '' se guarda como texto vacío en vez de NULL)", typ, got, want)
		}
	}
}

func TestChaosImportValueBinary(t *testing.T) {
	if b, ok := importValue("0xDEADbeef", "varbinary(max)").([]byte); !ok || len(b) != 4 || b[0] != 0xde {
		t.Errorf("BUG el binario exportado como 0x… no se vuelve a bytes: %v", importValue("0xDEADbeef", "varbinary(max)"))
	}
	for _, c := range []struct{ v, typ string }{{"0xZZ", "blob"}, {"0x12", "text"}, {"0x", "blob"}, {"12", "blob"}} {
		if _, ok := importValue(c.v, c.typ).(string); !ok {
			t.Errorf("%q en %s debe seguir siendo texto", c.v, c.typ)
		}
	}
}

func TestChaosGUID(t *testing.T) {
	// A0EEBC99-9C0B-4EF8-BB6D-6BB9BD380A11 tal como lo entrega el driver de SQL Server.
	raw := []byte{0x99, 0xbc, 0xee, 0xa0, 0x0b, 0x9c, 0xf8, 0x4e, 0xbb, 0x6d, 0x6b, 0xb9, 0xbd, 0x38, 0x0a, 0x11}
	if got := guidValue(raw); got != "A0EEBC99-9C0B-4EF8-BB6D-6BB9BD380A11" {
		t.Errorf("guidValue = %v", got)
	}
	if guidValue([]byte{1, 2, 3}) == nil || guidValue(nil) != nil || guidValue("x") != "x" {
		t.Errorf("valores que no son GUID no se tocan")
	}
}

func TestChaosLiteralSpecial(t *testing.T) {
	inf := math.Inf(1)
	for eng, want := range map[string]string{"postgres": "'Infinity'", "mysql": "NULL", "mssql": "NULL", "sqlite": "NULL"} {
		if got := transfer.Literal(eng, inf); got != want {
			t.Errorf("%s +Inf = %s, want %s", eng, got, want)
		}
	}
	ts := time.Date(2024, 2, 29, 23, 59, 59, 123456700, time.FixedZone("", 5*3600+1800))
	if got := transfer.Literal("mssql", ts); got != "'2024-02-29 23:59:59.1234567 +05:30'" {
		t.Errorf("mssql con desfase: %s", got)
	}
	if got := transfer.Literal("mssql", ts.UTC()); strings.Contains(got, "+") {
		t.Errorf("mssql sin desfase no lleva desfase: %s", got)
	}
}

func TestChaosCSVLineNumbers(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.csv")
	os.WriteFile(p, []byte("a,b\n1,\"multi\nlinea\"\n\n\n2,x\n"), 0o644)
	r, err := transfer.OpenCSV(p, ',', true)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Next()
	if r.Line() != 2 {
		t.Errorf("primer registro en la línea %d, want 2", r.Line())
	}
	r.Next()
	if r.Line() != 6 {
		t.Errorf("BUG el error diría «fila 3» pero el registro está en la línea 6 del archivo; Line() = %d", r.Line())
	}
}

// Una consulta guardada es dato del usuario: no se recorta en silencio como el historial.
func TestChaosSavedQueryNotTruncated(t *testing.T) {
	s := history.NewSavedStore(filepath.Join(t.TempDir(), "s.json"))
	big := strings.Repeat("INSERT INTO t VALUES (1, 'x');\n", 5000) // ~150 KB
	q, err := s.Save(history.Saved{Name: "migración", SQL: big})
	if err != nil {
		t.Logf("rechazada con un error claro: %v", err)
		return
	}
	list, _ := s.List()
	if len(list) != 1 || list[0].SQL != big {
		t.Errorf("BUG la consulta guardada (%d bytes) se recortó a %d bytes sin avisar (id %s)", len(big), len(list[0].SQL), q.ID)
	}
}

// Si no se puede escribir el archivo, lo guardado no debe aparecer en la lista como si existiera.
func TestChaosSavedQueryWriteFailureLeavesNoGhost(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root escribe en cualquier carpeta")
	}
	dir := t.TempDir()
	s := history.NewSavedStore(filepath.Join(dir, "sub", "s.json"))
	os.Chmod(dir, 0o500)
	defer os.Chmod(dir, 0o700)
	if _, err := s.Save(history.Saved{Name: "a", SQL: "SELECT 1"}); err == nil {
		t.Skip("se pudo escribir")
	}
	if l, _ := s.List(); len(l) != 0 {
		t.Errorf("BUG la consulta que no se pudo guardar aparece en la lista (%d): al reiniciar desaparece", len(l))
	}
}
