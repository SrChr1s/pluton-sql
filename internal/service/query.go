package service

import (
	"context"
	"database/sql"
	"encoding/hex"
	"math"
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
}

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
}

func NewQueryService(pools Pools, rec Recorder) *QueryService {
	return &QueryService{pools: pools, rec: rec, running: map[string]context.CancelFunc{}}
}

// Execute ejecuta sqlText, que puede traer varias sentencias. queryID lo elige el frontend para poder cancelar.
func (s *QueryService) Execute(queryID, profileID, database, sqlText string) (*ExecResult, error) {
	ctx, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	s.running[queryID] = cancel
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		delete(s.running, queryID)
		s.mu.Unlock()
	}()

	db, d, err := s.pools.Get(ctx, profileID, database)
	if err != nil {
		return nil, err // no hubo ejecución: no se registra en el historial
	}
	start := time.Now()
	res := s.runScript(ctx, db, d.Name(), sqlText)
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
			isQuery = returnsRows(sqlText)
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
	froms := make([]int, len(stmts))
	for i, st := range stmts {
		froms[i] = st.From
	}
	pos := utf16Offsets(script, froms)

	conn, err := db.Conn(ctx)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer conn.Close() // al devolverla al pool, el driver de SQL Server reinicia la sesión (vuelve a la base original)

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
			rs, err := s.run(ctx, conn, st.SQL, drv == "mssql", keep)
			if err != nil {
				res.Error, res.ErrorStmt, res.ErrorSQL, res.ErrorFrom = err.Error(), i+1, st.SQL, pos[i]
				return res
			}
			ms := time.Since(t0).Milliseconds()
			for _, r := range rs {
				r.DurationMs = ms
				res.Results = append(res.Results, StmtResult{SQL: st.SQL, From: pos[i], Result: r})
			}
		}
	}
	return res
}

// run ejecuta una sentencia. Con multi (SQL Server, donde un lote puede traer varios SELECT) devuelve un
// resultado por cada conjunto de filas. keep decide si se leen las filas de un conjunto o se omiten.
func (s *QueryService) run(ctx context.Context, db querier, sqlText string, multi bool, keep func() bool) ([]QueryResult, error) {
	if !returnsRows(sqlText) {
		r, err := db.ExecContext(ctx, sqlText)
		if err != nil {
			return nil, err
		}
		n, _ := r.RowsAffected()
		return []QueryResult{{Columns: []string{}, Rows: [][]any{}, RowsAffected: n}}, nil
	}
	rows, err := db.QueryContext(ctx, sqlText)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []QueryResult
	for {
		res := QueryResult{Columns: []string{}, Rows: [][]any{}, IsQuery: true}
		if keep() {
			if err := readRows(rows, &res, DefaultRowLimit); err != nil {
				return nil, err
			}
		} else {
			res.Omitted = true
			if res.Columns, err = rows.Columns(); err != nil {
				return nil, err
			}
		}
		out = append(out, res)
		if !multi || !rows.NextResultSet() {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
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

func readRows(rows *sql.Rows, res *QueryResult, limit int) error {
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	res.Columns = cols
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
			vals[i] = normalize(v)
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
