package service

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/SrChr1s/pluton-sql/internal/transfer"
)

// ImportMap asocia una columna de la tabla con una columna del CSV. Source < 0 = no se importa
// (la tabla usa su valor por defecto).
type ImportMap struct {
	Column string `json:"column"`
	Source int    `json:"source"`
}

type ImportRequest struct {
	Table       TableRef    `json:"table"`
	Path        string      `json:"path"`
	Delimiter   string      `json:"delimiter"` // vacío = detectarlo
	HasHeader   bool        `json:"hasHeader"`
	Mapping     []ImportMap `json:"mapping"`
	EmptyAsNull bool        `json:"emptyAsNull"` // cadena vacía = NULL también en columnas de texto
}

type ImportResult struct {
	Inserted   int64 `json:"inserted"`
	DurationMs int64 `json:"durationMs"`
	Cancelled  bool  `json:"cancelled"`
}

type ImportService struct {
	pools  Pools
	events *Events
	jobs   jobs
}

func NewImportService(pools Pools, events *Events) *ImportService {
	return &ImportService{pools: pools, events: events}
}

// Cancel interrumpe una importación en curso (se revierte entera).
func (s *ImportService) Cancel(id string) { s.jobs.cancel(id) }

// Preview lee el comienzo del CSV: separador detectado, cabecera y primeras filas.
func (s *ImportService) Preview(path, delimiter string, hasHeader bool) (*transfer.Preview, error) {
	var d rune
	if delimiter != "" {
		d = parseDelimiter(delimiter)
	}
	return transfer.ReadPreview(path, d, hasHeader, 20)
}

var textualRe = regexp.MustCompile(`(?i)char|text|string|clob|^set\b`)

var binaryRe = regexp.MustCompile(`(?i)bytea|blob|binary|image`)

// isTextual dice si una cadena vacía es un valor válido de la columna (si no, se toma como NULL). Las listas
// («text[]») y los tipos con «set» dentro del nombre (datetimeoffset) no son de texto.
func isTextual(typ string) bool {
	t := strings.ToLower(typ)
	if strings.Contains(t, "[]") || strings.Contains(t, "array") {
		return false
	}
	return textualRe.MatchString(t)
}

// importValue convierte el texto del CSV: el binario se exporta como «0x…» y se vuelve a bytes.
func importValue(v, typ string) any {
	if len(v) > 2 && (v[:2] == "0x" || v[:2] == "0X") && binaryRe.MatchString(typ) {
		if b, err := hex.DecodeString(v[2:]); err == nil {
			return b
		}
	}
	return v
}

// Run importa el CSV en una transacción: si cualquier fila falla no se inserta ninguna.
func (s *ImportService) Run(id string, req ImportRequest) (*ImportResult, error) {
	ctx, done := s.jobs.start(id)
	defer done()

	t, db, d, meta, err := openTable(ctx, s.pools, req.Table)
	if err != nil {
		if ctx.Err() != nil {
			return &ImportResult{Cancelled: true}, nil
		}
		return nil, err
	}
	if t.Type == "view" {
		return nil, errors.New("no se puede importar en una vista")
	}
	types := map[string]string{}
	for _, c := range meta {
		types[c.Name] = c.Type
	}

	var cols []string
	var srcs []int
	seen := map[string]bool{}
	maxSrc := -1
	for _, m := range req.Mapping {
		if m.Source < 0 {
			continue
		}
		if _, ok := types[m.Column]; !ok {
			return nil, fmt.Errorf("la columna %q no existe en la tabla", m.Column)
		}
		if seen[m.Column] {
			return nil, fmt.Errorf("la columna %q está mapeada dos veces", m.Column)
		}
		seen[m.Column] = true
		cols = append(cols, m.Column)
		srcs = append(srcs, m.Source)
		maxSrc = max(maxSrc, m.Source)
	}
	if len(cols) == 0 {
		return nil, errors.New("no hay ninguna columna mapeada: elige al menos una")
	}

	var delim rune
	if req.Delimiter != "" {
		delim = parseDelimiter(req.Delimiter)
	}
	r, err := transfer.OpenCSV(req.Path, delim, req.HasHeader)
	if err != nil {
		return nil, err
	}
	defer r.Close()

	quoted := make([]string, len(cols))
	for i, c := range cols {
		quoted[i] = d.Quote(c)
	}
	// Se insertan varias filas por sentencia: una por viaje al servidor limita la velocidad a la latencia (con la
	// red real, 1 ms por fila son 1000 filas/s). El tamaño del lote lo limita el máximo de parámetros del motor.
	maxParams := 30000
	if d.Name() == "mssql" {
		// El límite del motor es 2100, pero con más de unos cientos de parámetros SQL Server tarda mucho más por fila
		// (20 000 filas: 0,55 s con 100 parámetros, 2,9 s con 2000). 200 es el compromiso con los viajes por la red.
		maxParams = 200
	}
	batchRows := max(1, min(importBatchRows, maxParams/len(cols)))
	insertSQL := func(n int) string {
		var b strings.Builder
		fmt.Fprintf(&b, "INSERT INTO %s (%s) VALUES ", qualified(d, req.Table), strings.Join(quoted, ", "))
		p := 1
		for r := 0; r < n; r++ {
			if r > 0 {
				b.WriteString(", ")
			}
			b.WriteByte('(')
			for c := range cols {
				if c > 0 {
					b.WriteString(", ")
				}
				b.WriteString(d.Param(p))
				p++
			}
			b.WriteByte(')')
		}
		return b.String()
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		if ctx.Err() != nil {
			return &ImportResult{Cancelled: true}, nil
		}
		return nil, err
	}
	defer func() { tx.Rollback() }() // no-op tras Commit
	full, err := tx.PrepareContext(ctx, insertSQL(batchRows))
	if err != nil {
		if ctx.Err() != nil {
			return &ImportResult{Cancelled: true}, nil
		}
		return nil, err
	}
	defer full.Close()

	start := time.Now()
	res := &ImportResult{}
	args := make([]any, 0, batchRows*len(cols))
	lines := make([]int, 0, batchRows)
	lastEmit := time.Now()
	// flush inserta las filas acumuladas. Si el lote falla se busca la fila culpable repitiendo el lote fila a fila en
	// otra transacción (la principal se revierte primero, para soltar sus bloqueos), para dar el número de línea exacto.
	flush := func() error {
		if len(lines) == 0 {
			return nil
		}
		var err error
		if len(lines) == batchRows {
			_, err = full.ExecContext(ctx, args...)
		} else {
			_, err = tx.ExecContext(ctx, insertSQL(len(lines)), args...)
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			tx.Rollback() // suelta los bloqueos antes de repetir el lote en otra transacción
			return s.locateImportError(ctx, db, insertSQL(1), len(cols), args, lines, err)
		}
		res.Inserted += int64(len(lines))
		args, lines = args[:0], lines[:0]
		if time.Since(lastEmit) > 250*time.Millisecond {
			s.events.Emit("import:progress", map[string]any{"id": id, "rows": res.Inserted})
			lastEmit = time.Now()
		}
		return nil
	}
	for {
		rec, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		line := r.Line()
		if len(rec) <= maxSrc {
			return nil, fmt.Errorf("línea %d: tiene %d columna(s) y el mapeo necesita al menos %d; no se importó nada", line, len(rec), maxSrc+1)
		}
		for i, c := range cols {
			v := rec[srcs[i]]
			if v == "" && (req.EmptyAsNull || !isTextual(types[c])) {
				var nv any // una cadena vacía no es un número ni una fecha válidos: se toma como NULL
				if binaryRe.MatchString(types[c]) {
					nv = []byte(nil) // el driver de SQL Server envía un NULL sin tipo como nvarchar, y no se convierte a varbinary
				}
				args = append(args, nv)
			} else {
				args = append(args, importValue(v, types[c]))
			}
		}
		lines = append(lines, line)
		if len(lines) == batchRows {
			if err := flush(); err != nil {
				if ctx.Err() != nil {
					res.Cancelled = true
					return res, nil
				}
				return nil, err
			}
		}
	}
	if ctx.Err() != nil {
		res.Cancelled = true
		return res, nil
	}
	if err := flush(); err != nil {
		if ctx.Err() != nil {
			res.Cancelled = true
			return res, nil
		}
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	res.DurationMs = time.Since(start).Milliseconds()
	return res, nil
}

// importBatchRows es el máximo de filas por sentencia INSERT al importar.
var importBatchRows = 500

// locateImportError repite un lote fallido fila a fila para saber cuál falló. Las filas de lotes anteriores ya no
// están (la transacción principal se revirtió), así que un choque con ellas solo se puede situar dentro del lote.
func (s *ImportService) locateImportError(ctx context.Context, db *sql.DB, one string, ncols int, args []any, lines []int, cause error) error {
	first, last := lines[0], lines[len(lines)-1]
	rangeErr := fmt.Errorf("entre las líneas %d y %d: %w (no se importó nada)", first, last, cause)
	if len(lines) == 1 {
		return fmt.Errorf("línea %d: %w (no se importó nada)", first, cause)
	}
	tx2, err := db.BeginTx(ctx, nil)
	if err != nil {
		return rangeErr
	}
	defer tx2.Rollback()
	for i, line := range lines {
		if _, err := tx2.ExecContext(ctx, one, args[i*ncols:(i+1)*ncols]...); err != nil {
			return fmt.Errorf("línea %d: %w (no se importó nada)", line, err)
		}
	}
	return rangeErr
}
