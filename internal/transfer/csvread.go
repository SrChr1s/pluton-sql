package transfer

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

// Candidatos a separador, por orden de preferencia.
var delimiters = []rune{',', ';', '\t', '|'}

// DetectDelimiter elige el separador que aparece el mismo número (>0) de veces en las primeras líneas
// y, si hay varios, el que más aparece. Ante la duda devuelve la coma.
func DetectDelimiter(sample string) rune {
	lines := []string{}
	for _, l := range strings.Split(sample, "\n") {
		if l = strings.TrimRight(l, "\r"); strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
		if len(lines) == 5 {
			break
		}
	}
	best, bestN := ',', 0
	for _, d := range delimiters {
		n := 0
		if len(lines) > 0 {
			n = countOutsideQuotes(lines[0], d)
		}
		consistent := n > 0
		for _, l := range lines {
			if countOutsideQuotes(l, d) != n {
				consistent = false
				break
			}
		}
		if consistent && n > bestN {
			best, bestN = d, n
		}
	}
	return best
}

// countOutsideQuotes cuenta d en la línea ignorando lo que va entre comillas: un separador dentro de un
// campo entrecomillado ("Luis; el grande") no separa columnas. Las comillas dobles ("") alternan dos veces.
func countOutsideQuotes(line string, d rune) int {
	n, in := 0, false
	for _, r := range line {
		switch {
		case r == '"':
			in = !in
		case r == d && !in:
			n++
		}
	}
	return n
}

// Reader lee un CSV como flujo de registros.
type Reader struct {
	f      *os.File
	r      *csv.Reader
	Header []string // vacío si el archivo no tiene cabecera
	line   int
	hasHdr bool
}

// OpenCSV abre path. delim 0 = detectarlo. Si hasHeader, la primera fila se lee como cabecera.
func OpenCSV(path string, delim rune, hasHeader bool) (*Reader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	br := bufio.NewReader(f)
	if b, _ := br.Peek(3); len(b) == 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		br.Discard(3) // BOM UTF-8
	}
	if delim == 0 {
		sample, _ := br.Peek(8192)
		if i := strings.LastIndexByte(string(sample), '\n'); i > 0 && len(sample) == 8192 {
			sample = sample[:i] // no usar una última línea cortada
		}
		delim = DetectDelimiter(string(sample))
	}
	c := csv.NewReader(&crKeeper{r: br})
	c.Comma = delim
	c.FieldsPerRecord = -1 // la longitud de cada fila la comprueba quien importa, con su número de fila
	c.ReuseRecord = false
	r := &Reader{f: f, r: c, hasHdr: hasHeader}
	if hasHeader {
		rec, err := r.Next()
		if errors.Is(err, io.EOF) {
			f.Close()
			return nil, errors.New("el archivo está vacío")
		}
		if err != nil {
			f.Close()
			return nil, err
		}
		r.Header = rec
	}
	return r, nil
}

func (r *Reader) delimiterRune() rune { return r.r.Comma }

// Next devuelve el siguiente registro.
func (r *Reader) Next() ([]string, error) {
	rec, err := r.r.Read()
	if err != nil {
		return nil, err
	}
	r.line++
	if l, _ := r.r.FieldPos(0); l > 0 {
		r.line = l // la línea del archivo donde empieza el registro (un campo con saltos o líneas en blanco la desplazan)
	}
	for i, f := range rec {
		if !utf8.ValidString(f) {
			return nil, fmt.Errorf("línea %d: el archivo no está en UTF-8 (conviértelo antes de importar)", r.line)
		}
		if strings.Contains(f, crMark) {
			rec[i] = strings.ReplaceAll(f, crMark, "\r")
		}
	}
	return rec, nil
}

// Line es la línea del archivo donde empieza el último registro leído (la primera es la 1).
func (r *Reader) Line() int { return r.line }

func (r *Reader) Close() error { return r.f.Close() }

// Preview es lo que muestra el asistente antes de importar.
type Preview struct {
	Delimiter string     `json:"delimiter"`
	Header    []string   `json:"header"` // nombres de columna (generados si el archivo no tiene cabecera)
	Rows      [][]string `json:"rows"`
	Columns   int        `json:"columns"`
	Warnings  []string   `json:"warnings"`
}

// ReadPreview lee las primeras maxRows filas de datos.
func ReadPreview(path string, delim rune, hasHeader bool, maxRows int) (*Preview, error) {
	r, err := OpenCSV(path, delim, hasHeader)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	p := &Preview{Delimiter: string(r.delimiterRune()), Rows: [][]string{}, Warnings: []string{}}
	cols := len(r.Header)
	ragged := false
	for len(p.Rows) < maxRows {
		rec, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		p.Rows = append(p.Rows, rec)
		if cols == 0 {
			cols = len(rec)
		} else if len(rec) != cols {
			ragged = true
		}
		cols = max(cols, len(rec))
	}
	if hasHeader && len(p.Rows) == 0 {
		p.Warnings = append(p.Warnings, "el archivo solo tiene la cabecera, sin filas de datos")
	}
	if ragged {
		p.Warnings = append(p.Warnings, "algunas filas tienen un número de columnas distinto al de la cabecera: revisa el separador")
	}
	p.Columns = cols
	p.Header = r.Header
	for len(p.Header) < cols {
		p.Header = append(p.Header, fmt.Sprintf("columna%d", len(p.Header)+1))
	}
	if p.Header == nil {
		p.Header = []string{}
	}
	return p, nil
}

// crMark sustituye a «\r» dentro de un campo entrecomillado mientras encoding/csv lee el archivo: esa
// biblioteca descarta el «\r» de cada «\r\n», incluso dentro de comillas, y un texto con saltos de línea de
// Windows volvería cambiado. Es un carácter no asignado de Unicode que no aparece en datos reales.
const crMark = "\uFFFF"

// crKeeper cambia «\r» por crMark solo dentro de comillas. Alterna el estado en cada «"»: en un CSV válido
// las comillas de escape («""») se cancelan solas.
type crKeeper struct {
	r       io.Reader
	inQuote bool
	pend    []byte
	err     error // error del lector subyacente, que se entrega cuando pend se vacía
}

func (k *crKeeper) Read(p []byte) (int, error) {
	if len(k.pend) > 0 {
		n := copy(p, k.pend)
		k.pend = k.pend[n:]
		return n, nil
	}
	if k.err != nil {
		return 0, k.err
	}
	buf := make([]byte, max(len(p)/3, 1)) // cada «\r» puede crecer a 3 bytes
	n, err := k.r.Read(buf)
	out := make([]byte, 0, n+8)
	for _, c := range buf[:n] {
		switch {
		case c == '"':
			k.inQuote = !k.inQuote
			out = append(out, c)
		case c == '\r' && k.inQuote:
			out = append(out, crMark...)
		default:
			out = append(out, c)
		}
	}
	m := copy(p, out)
	k.pend = out[m:]
	if len(k.pend) > 0 {
		k.err = err
		return m, nil
	}
	return m, err
}
