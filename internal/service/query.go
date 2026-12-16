package service

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/SrChr1s/pluton-sql/internal/transfer"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// DefaultRowLimit evita saturar el webview con resultados enormes.
const DefaultRowLimit = 1000

type QueryResult struct {
	Columns      []string `json:"columns"`
	Rows         [][]any  `json:"rows"`
	RowsAffected int64    `json:"rowsAffected"`
	Truncated    bool     `json:"truncated"`
	DurationMs   int64    `json:"durationMs"`
	IsQuery      bool     `json:"isQuery"`
	// Omitted: devuelve filas, pero el script superó maxKeptResults y estas no se enviaron.
	Omitted bool `json:"omitted"`
}

// maxKeptResults es cuántos conjuntos de filas de un mismo script se envían a la interfaz.
const maxKeptResults = 20

// StmtResult es el resultado de una sentencia de un script.
type StmtResult struct {
	SQL    string      `json:"sql"`
	From   int         `json:"from"` // posición de la sentencia en el texto ejecutado, en unidades UTF-16
	Result QueryResult `json:"result"`
	// Reloadable: el resultado está truncado y la sentencia es de solo lectura, así que FetchMore puede
	// pedir el resto volviéndola a ejecutar.
	Reloadable bool `json:"reloadable"`
}

// MaxLoadRows es el tope de filas de un resultado que se pueden traer con FetchMore.
const MaxLoadRows = 50000

// ExecResult agrupa lo que produjo un script. Un fallo no descarta lo ya ejecutado: Error va aquí dentro
// (y no como error de Go, que Wails entregaría sin datos) para conservar los resultados anteriores.
type ExecResult struct {
	Results []StmtResult `json:"results"`
	// Error es el mensaje del driver si alguna sentencia falló (o se canceló). ErrorStmt es su número
	// (desde 1) y ErrorSQL/ErrorFrom su texto y su posición; son cero/vacío si no se debió a una sentencia.
	Error      string `json:"error"`
	ErrorStmt  int    `json:"errorStmt"`
	ErrorSQL   string `json:"errorSql"`
	ErrorFrom  int    `json:"errorFrom"`
	StmtTotal  int    `json:"stmtTotal"`
	DurationMs int64  `json:"durationMs"`
	// TxLost: se perdió la conexión de la transacción abierta, y el servidor la revirtió.
	TxLost bool `json:"txLost"`
	// Notice: aviso para el usuario que no es un error (p. ej. el script dejó una transacción abierta en modo automático).
	Notice string `json:"notice"`
}

// Recorder registra cada ejecución (lo implementa el historial). Es opcional.
type Recorder interface {
	Record(profile, database, sql string, durationMs, rows int64, isQuery bool, errMsg string)
}

type QueryService struct {
	pools   Pools
	rec     Recorder
	mu      sync.Mutex
	running map[string]context.CancelFunc
	txs     map[string]*txSession // transacción abierta por pestaña (modo manual)
}

func NewQueryService(pools Pools, rec Recorder) *QueryService {
	s := &QueryService{pools: pools, rec: rec, running: map[string]context.CancelFunc{}, txs: map[string]*txSession{}}
	// Al cerrar los pools de una conexión, sus transacciones abiertas se revierten antes.
	if h, ok := pools.(interface {
		SetCloseHook(func(profileID string, databases []string))
	}); ok {
		h.SetCloseHook(s.rollbackFor)
	}
	return s
}

// track registra queryID para poder cancelarlo con Cancel; done lo libera.
func (s *QueryService) track(queryID string) (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.running[queryID] = cancel
	s.mu.Unlock()
	return ctx, func() {
		cancel()
		s.mu.Lock()
		delete(s.running, queryID)
		s.mu.Unlock()
	}
}

// FetchMore devuelve hasta limit filas de sqlText a partir de la fila offset. No guarda un cursor abierto
// en el servidor: vuelve a ejecutar la sentencia y descarta las offset primeras, así no retiene conexiones
// ni bloqueos. Por eso solo acepta una consulta de solo lectura. El total de filas de un resultado no pasa de MaxLoadRows.
func (s *QueryService) FetchMore(queryID, tabID, profileID, database, sqlText string, offset, limit int) (*QueryResult, error) {
	if offset < 0 || limit < 1 {
		return nil, errors.New("rango de filas no válido")
	}
	limit = min(limit, MaxLoadRows-offset)
	if limit < 1 {
		return nil, fmt.Errorf("se alcanzó el máximo de %d filas en pantalla; exporta el resultado para tenerlo completo", MaxLoadRows)
	}
	ctx, done := s.track(queryID)
	defer done()
	db, d, err := s.pools.Get(ctx, profileID, database)
	if err != nil {
		return nil, err
	}
	stmts := splitStatements(sqlText, d.Name())
	if len(stmts) != 1 || stmts[0].Count != 1 || !isReadOnlySelect(stmts[0].SQL, d.Name()) {
		return nil, errors.New("solo se pueden cargar más filas de una consulta de solo lectura (un SELECT)")
	}
	start := time.Now()
	read := func(q querier, abort bool) (*QueryResult, error) {
		qctx, stop := ctx, func() {}
		if abort {
			qctx, stop = context.WithCancel(ctx)
		}
		defer stop()
		rows, err := q.QueryContext(qctx, stmts[0].SQL)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		res := &QueryResult{Columns: []string{}, Rows: [][]any{}, IsQuery: true}
		for i := 0; i < offset; i++ {
			if !rows.Next() { // el resultado cambió y ya no hay tantas filas
				if err := rows.Err(); err != nil {
					return nil, err
				}
				res.Columns, _ = rows.Columns()
				return res, nil
			}
		}
		if err := readRows(rows, res, limit, maxCellBytes); err != nil {
			return nil, err
		}
		if res.Truncated && abort {
			stop() // ya hay una página completa: cerrar sin descartar los millones de filas que el servidor aún envía
		}
		return res, nil
	}
	var res *QueryResult
	if t := s.txOf(tabID); t != nil && t.profile == profileID && t.database == database {
		// La pestaña tiene una transacción abierta: se lee dentro de ella, para ver sus cambios.
		t.mu.Lock()
		defer t.mu.Unlock()
		err = t.guarded(ctx, func() (e error) { res, e = read(t.tx, false); return })
	} else {
		conn, cerr := db.Conn(ctx)
		if cerr != nil {
			return nil, cerr
		}
		defer conn.Close()
		res, err = read(conn, d.Name() != "mssql") // la conexión se descarta si se aborta; dentro de una transacción no se puede
	}
	if err != nil {
		return nil, err
	}
	res.DurationMs = time.Since(start).Milliseconds()
	return res, nil
}

// Execute ejecuta sqlText, que puede traer varias sentencias. queryID lo elige el frontend para poder cancelar.
// tabID identifica la pestaña: con manual, o si la pestaña ya tiene una transacción abierta, se ejecuta dentro de
// ella (la primera vez se abre) y no se confirma hasta Commit.
func (s *QueryService) Execute(queryID, tabID, profileID, database, sqlText string, manual bool) (*ExecResult, error) {
	ctx, done := s.track(queryID)
	defer done()

	db, d, err := s.pools.Get(ctx, profileID, database)
	if err != nil {
		return nil, err // no hubo ejecución: no se registra en el historial
	}
	// COMMIT/ROLLBACK escritos a mano se rechazan antes de abrir la transacción (o de tocar la que hay).
	if tabID != "" && (manual || s.txOf(tabID) != nil) {
		stmts := splitStatements(sqlText, d.Name())
		if i, msg := txControlError(stmts, d.Name()); i > 0 {
			res := &ExecResult{Results: []StmtResult{}, StmtTotal: len(stmts), Error: msg, ErrorStmt: i, ErrorSQL: stmts[i-1].SQL}
			res.ErrorFrom = utf16Offsets(sqlText, []int{stmts[i-1].From})[0]
			return res, nil
		}
	}
	sess, err := s.txFor(ctx, tabID, profileID, database, manual, db, d.Name())
	if err != nil {
		return nil, err
	}
	start := time.Now()
	var res *ExecResult
	if sess != nil {
		res = s.runInTx(ctx, tabID, sess, sqlText)
	} else {
		res = s.runScript(ctx, db, d.Name(), sqlText)
	}
	res.DurationMs = time.Since(start).Milliseconds()
	if s.rec != nil {
		var rows int64
		isQuery := false
		if n := len(res.Results); n > 0 {
			if last := res.Results[n-1].Result; last.IsQuery {
				isQuery, rows = true, int64(len(last.Rows))
			} else {
				for _, r := range res.Results {
					rows += r.Result.RowsAffected
				}
			}
		} else {
			isQuery = mayReturnRows(sqlText, d.Name())
		}
		s.rec.Record(profileID, database, sqlText, res.DurationMs, rows, isQuery, res.Error)
	}
	return res, nil
}

// runScript parte el script en sentencias y las ejecuta en orden por una misma conexión, de modo que un
// SET, un USE o una tabla temporal sigan vigentes en las sentencias siguientes. Se detiene en la primera
// que falla y conserva los resultados anteriores.
func (s *QueryService) runScript(ctx context.Context, db *sql.DB, drv, script string) *ExecResult {
	res := &ExecResult{Results: []StmtResult{}}
	stmts := splitStatements(script, drv)
	res.StmtTotal = len(stmts)
	if len(stmts) == 0 {
		return res
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer conn.Close() // al devolverla al pool, el driver de SQL Server reinicia la sesión (vuelve a la base original)
	s.runStatements(ctx, conn, drv, script, stmts, res, drv != "mssql")
	// Una conexión que sale con el estado cambiado (SET, tablas temporales) o con un BEGIN sin cerrar no vuelve al
	// pool: la siguiente ejecución, quizá de otra pestaña, caería dentro. Se cierra y el servidor deshace el resto.
	if taint, open := scriptEffects(stmts, drv); taint {
		_ = conn.Raw(func(any) error { return sqldriver.ErrBadConn })
		if open {
			res.Notice = "El script dejó una transacción abierta (BEGIN sin COMMIT): se revirtió al terminar. Para trabajar con transacciones usa el modo Manual de la barra."
		}
	}
	return res
}

// runInTx ejecuta el script dentro de la transacción de la pestaña.
func (s *QueryService) runInTx(ctx context.Context, tabID string, t *txSession, script string) *ExecResult {
	t.mu.Lock()
	defer t.mu.Unlock()
	res := &ExecResult{Results: []StmtResult{}}
	stmts := splitStatements(script, t.driver)
	res.StmtTotal = len(stmts)
	if len(stmts) == 0 {
		return res
	}
	rctx, cancel := context.WithCancel(ctx)
	t.setCancel(cancel)
	defer func() { t.setCancel(nil); cancel() }()
	s.runStatements(rctx, t.tx, t.driver, script, stmts, res, false)
	if res.Error != "" {
		t.addStmts(max(res.ErrorStmt, 1), t.driver == "postgres")
		// Una cancelación o un corte pueden dejar la conexión inservible: entonces el servidor ya revirtió la transacción.
		if !t.alive() {
			s.mu.Lock()
			if s.txs[tabID] == t {
				delete(s.txs, tabID)
			}
			s.mu.Unlock()
			t.release()
			res.TxLost = true
		}
	} else {
		t.addStmts(len(stmts), false)
	}
	return res
}

// runStatements ejecuta las sentencias en orden sobre q y rellena res. Se detiene en la primera que falla.
//
// canAbort permite cortar la lectura de la última sentencia en cuanto se llena la página: el servidor sigue enviando
// el resto del resultado (millones de filas) y cerrar sin cancelar lo descarta todo. Cancelar cierra la conexión, por
// eso solo vale con una conexión propia (no dentro de una transacción) y sin sentencias posteriores que la necesiten.
func (s *QueryService) runStatements(ctx context.Context, q querier, drv, script string, stmts []Stmt, res *ExecResult, canAbort bool) *ExecResult {
	froms := make([]int, len(stmts))
	for i, st := range stmts {
		froms[i] = st.From
	}
	pos := utf16Offsets(script, froms)

	kept := 0
	keep := func() bool {
		if kept >= maxKeptResults {
			return false
		}
		kept++
		return true
	}
	for i, st := range stmts {
		for n := 0; n < max(st.Count, 1); n++ {
			t0 := time.Now()
			last := canAbort && i == len(stmts)-1 && n == max(st.Count, 1)-1
			rs, err := s.run(ctx, q, st.SQL, drv, keep, last)
			if err != nil {
				res.Error, res.ErrorStmt, res.ErrorSQL, res.ErrorFrom = err.Error(), i+1, st.SQL, pos[i]
				return res
			}
			ms := time.Since(t0).Milliseconds()
			for k, r := range rs {
				r.DurationMs = ms
				// Solo el primer conjunto de filas de una sentencia se puede volver a pedir (en SQL Server, un lote trae varios).
				reload := r.Truncated && k == 0 && isReadOnlySelect(st.SQL, drv)
				res.Results = append(res.Results, StmtResult{SQL: st.SQL, From: pos[i], Result: r, Reloadable: reload})
			}
		}
	}
	return res
}

// run ejecuta una sentencia. En SQL Server un lote puede traer varios SELECT: devuelve un resultado por cada
// conjunto de filas. keep decide si se leen las filas de un conjunto o se omiten.
func (s *QueryService) run(ctx context.Context, db querier, sqlText, drv string, keep func() bool, abort bool) ([]QueryResult, error) {
	if !mayReturnRows(sqlText, drv) {
		r, err := db.ExecContext(ctx, sqlText)
		if err != nil {
			return nil, err
		}
		n, _ := r.RowsAffected()
		return []QueryResult{{Columns: []string{}, Rows: [][]any{}, RowsAffected: n}}, nil
	}
	multi := drv == "mssql"
	qctx, stop := ctx, func() {}
	if abort && !multi {
		qctx, stop = context.WithCancel(ctx)
	}
	defer stop()
	rows, err := db.QueryContext(qctx, sqlText)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []QueryResult
	for {
		res := QueryResult{Columns: []string{}, Rows: [][]any{}, IsQuery: true}
		cols, err := rows.Columns()
		if err != nil {
			return nil, err
		}
		// Sin columnas no hay filas: un CALL o un lote que solo ejecutó sentencias no produce resultado.
		if len(cols) > 0 {
			if keep() {
				if err := readRows(rows, &res, DefaultRowLimit, maxCellBytes); err != nil {
					return nil, err
				}
				if res.Truncated && abort && !multi {
					stop()
					return append(out, res), nil
				}
				if res.Truncated && multi {
					// SQL Server no pasa al siguiente conjunto de resultados si el actual quedó a medias: hay que descartar el
					// resto de sus filas. Solo se hace si el lote puede traer más resultados; si no, se corta al cerrar.
					if !mayHaveMoreResults(sqlText) {
						return append(out, res), nil
					}
					for rows.Next() {
					}
				}
			} else {
				res.Omitted, res.Columns = true, cols
			}
			out = append(out, res)
		}
		if !multi || !rows.NextResultSet() {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		out = []QueryResult{{Columns: []string{}, Rows: [][]any{}}}
	}
	return out, nil
}

// querier es lo que comparten *sql.DB y *sql.Conn.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// Cancel interrumpe una consulta en curso.
func (s *QueryService) Cancel(queryID string) {
	s.mu.Lock()
	cancel := s.running[queryID]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// maxCellBytes es lo que se envía de una celda de texto en el resultado de una consulta: una celda de decenas de MB
// congela la interfaz (y multiplicada por 1000 filas, la memoria). Los resultados de una consulta no se editan; para
// ver el valor completo está el visor de celda y exportar. maxCell <= 0 no recorta (el editor de datos necesita el valor entero).
const maxCellBytes = 1 << 20

func readRows(rows *sql.Rows, res *QueryResult, limit, maxCell int) error {
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	res.Columns = cols
	guid := guidColumns(rows)
	for rows.Next() {
		if len(res.Rows) >= limit {
			res.Truncated = true
			break
		}
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		for i, v := range vals {
			if guid[i] {
				v = guidValue(v)
			}
			vals[i] = capCell(normalize(v), maxCell)
		}
		res.Rows = append(res.Rows, vals)
	}
	return rows.Err()
}

// blobPreview son los bytes de un valor binario que se envían a la interfaz; el resto se recorta.
const blobPreview = 64

// normalize convierte valores de BD a algo serializable a JSON sin pérdida.
func normalize(v any) any {
	switch x := v.(type) {
	case []byte:
		if utf8.Valid(x) {
			return string(x)
		}
		if len(x) > blobPreview { // una imagen entera en hex (varios MB) congela la rejilla
			return "0x" + hex.EncodeToString(x[:blobPreview]) + "… (" + itoa(int64(len(x))) + " bytes)"
		}
		return "0x" + hex.EncodeToString(x)
	case time.Time:
		return x.Format(time.RFC3339Nano)
	case int64:
		if x > 1<<53 || x < -(1<<53) { // JS pierde precisión
			return itoa(x)
		}
		return x
	case uint64: // BIGINT UNSIGNED de MySQL
		if x > 1<<53 {
			return strconv.FormatUint(x, 10)
		}
		return x
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return itoaF(x)
		}
		return x
	default:
		return v
	}
}

// returnsRows decide por la primera palabra si la sentencia produce filas.
func returnsRows(q string) bool {
	q = strings.TrimLeftFunc(q, func(r rune) bool { return unicode.IsSpace(r) || r == '(' })
	for strings.HasPrefix(q, "--") || strings.HasPrefix(q, "/*") { // saltar comentarios iniciales
		if strings.HasPrefix(q, "--") {
			i := strings.IndexByte(q, '\n')
			if i < 0 {
				return false
			}
			q = q[i+1:]
		} else {
			i := strings.Index(q, "*/")
			if i < 0 {
				return false
			}
			q = q[i+2:]
		}
		q = strings.TrimLeftFunc(q, unicode.IsSpace)
	}
	w := q
	if i := strings.IndexFunc(q, func(r rune) bool { return !unicode.IsLetter(r) }); i >= 0 {
		w = q[:i]
	}
	switch strings.ToUpper(w) {
	case "SELECT", "WITH", "SHOW", "PRAGMA", "EXPLAIN", "VALUES", "DESCRIBE", "DESC", "TABLE":
		return true
	}
	return false
}

// mayReturnRows dice si la sentencia puede devolver filas y hay que ejecutarla con una consulta (y no con Exec,
// que las descarta): las que empiezan como una consulta, las que llaman a un procedimiento, los lotes de SQL
// Server (DECLARE, SET, IF… pueden acabar en un SELECT) y las escrituras con RETURNING u OUTPUT.
func mayReturnRows(q, drv string) bool {
	if returnsRows(q) {
		return true
	}
	w := sqlWords(q, drv)
	if len(w) == 0 {
		return false
	}
	switch w[0] {
	case "CALL", "EXEC", "EXECUTE", "FETCH", "HELP", "CHECK", "OPTIMIZE", "REPAIR", "ANALYZE", "CHECKSUM":
		return true
	case "DECLARE", "SET", "IF", "WHILE", "BEGIN":
		if drv != "mssql" {
			return false
		}
		return !(w[0] == "BEGIN" && len(w) > 1 && (w[1] == "TRAN" || w[1] == "TRANSACTION"))
	case "INSERT", "UPDATE", "DELETE", "MERGE", "REPLACE":
		for _, x := range w {
			if x == "RETURNING" || x == "OUTPUT" {
				return true
			}
		}
	}
	return false
}

// capCell recorta un texto que pasa de max bytes (por un límite de carácter, sin partir uno) y dice cuánto era.
func capCell(v any, max int) any {
	str, ok := v.(string)
	if !ok || max <= 0 || len(str) <= max {
		return v
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(str[cut]) {
		cut--
	}
	return str[:cut] + "… (recortado: " + itoa(int64(len(str))) + " bytes en total)"
}

// guidColumns marca las columnas uniqueidentifier: el driver de SQL Server las entrega como 16 bytes en el orden
// de red (mixto), que se verían como «0x…» ilegible y no se podrían usar de vuelta en un WHERE.
func guidColumns(rows *sql.Rows) []bool {
	cts, err := rows.ColumnTypes()
	out := make([]bool, len(cts))
	if err != nil {
		return out
	}
	for i, ct := range cts {
		out[i] = strings.EqualFold(ct.DatabaseTypeName(), "UNIQUEIDENTIFIER")
	}
	return out
}

// guidValue escribe 16 bytes como GUID (los tres primeros grupos van en orden inverso).
func guidValue(v any) any {
	b, ok := v.([]byte)
	if !ok || len(b) != 16 {
		return v
	}
	const hx = "0123456789ABCDEF"
	order := [16]int{3, 2, 1, 0, 5, 4, 7, 6, 8, 9, 10, 11, 12, 13, 14, 15}
	var out [36]byte
	o := 0
	for i, j := range order {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			out[o] = '-'
			o++
		}
		out[o], out[o+1] = hx[b[j]>>4], hx[b[j]&15]
		o += 2
	}
	return string(out[:])
}

var binaryTypeRe = regexp.MustCompile(`(?i)blob|binary|bytea|image|rowversion`)

// binaryColumns marca las columnas binarias de un resultado.
func binaryColumns(rows *sql.Rows) []bool {
	cts, err := rows.ColumnTypes()
	out := make([]bool, len(cts))
	if err != nil {
		return out
	}
	for i, ct := range cts {
		out[i] = binaryTypeRe.MatchString(ct.DatabaseTypeName())
	}
	return out
}

// markBinary envuelve en transfer.Binary los bytes de las columnas binarias (y los uniqueidentifier en GUID),
// para que exportar y los scripts no los confundan con texto.
func markBinary(vals []any, bin []bool) {
	for i, v := range vals {
		if b, ok := v.([]byte); ok && bin[i] {
			vals[i] = transfer.Binary(b)
		}
	}
}

var moreResultsRe = regexp.MustCompile(`(?i)\b(select|exec|execute)\b`)

// mayHaveMoreResults dice si un lote de SQL Server puede devolver más de un conjunto de filas: otro SELECT, un
// EXEC (un procedimiento puede devolver varios) o un «;» que separe sentencias.
func mayHaveMoreResults(sqlText string) bool {
	t := strings.TrimRight(sqlText, " \t\r\n;")
	if strings.Contains(t, ";") {
		return true
	}
	ms := moreResultsRe.FindAllString(t, 3)
	return len(ms) > 1 || (len(ms) == 1 && !strings.EqualFold(ms[0], "select"))
}
