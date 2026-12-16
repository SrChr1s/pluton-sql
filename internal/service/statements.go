package service

import "strings"

// Stmt es una sentencia de un script con su posición en el texto original.
type Stmt struct {
	SQL   string // sin el separador final ni espacios en los extremos (en SQL Server, el lote tal cual)
	From  int    // desplazamiento en bytes de SQL dentro del script
	Count int    // veces que se ejecuta (>1 solo con «GO n» en SQL Server)
}

// splitStatements parte un script en sentencias. Los motores no aceptan varias sentencias en una sola
// llamada (pgx usa el protocolo extendido y el driver de MySQL no activa multiStatements), así que se
// separan aquí y se ejecutan una a una. El separador es «;», salvo en SQL Server, que se parte por las
// líneas GO (ver splitGoBatches).
//
// Un «;» no separa dentro de cadenas, identificadores entre comillas, comentarios, cuerpos entre $$
// (PostgreSQL), después de un DELIMITER (MySQL) ni dentro de BEGIN…END de un trigger (SQLite).
func splitStatements(script, drv string) []Stmt {
	if drv == "mssql" {
		var out []Stmt
		for _, b := range splitGoBatches(script) {
			out = append(out, Stmt{SQL: b.sql, From: b.from, Count: b.count})
		}
		return out
	}
	return splitBySemicolon(script, drv)
}

func isSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v'
}

func isWordByte(c byte) bool {
	return c == '_' || c == '$' || c >= 0x80 || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isWordStart(c byte) bool {
	return c == '_' || c >= 0x80 || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// skipQuoted devuelve la posición siguiente al cierre de la cadena o identificador que abre s[i] (== q).
// La comilla duplicada es un escape; con backslash, «\x» también (MySQL y las cadenas con prefijo E de PostgreSQL).
func skipQuoted(s string, i int, q byte, backslash bool) int {
	for j := i + 1; j < len(s); j++ {
		switch {
		case backslash && s[j] == '\\':
			j++
		case s[j] == q:
			if j+1 < len(s) && s[j+1] == q {
				j++
				continue
			}
			return j + 1
		}
	}
	return len(s)
}

// skipBlockComment devuelve la posición siguiente al «*/» que cierra el comentario que abre s[i:]. PostgreSQL
// los anida.
func skipBlockComment(s string, i int, nested bool) int {
	depth := 1
	for j := i + 2; j < len(s); j++ {
		switch {
		case s[j] == '*' && j+1 < len(s) && s[j+1] == '/':
			depth--
			j++
			if depth == 0 {
				return j + 1
			}
		case nested && s[j] == '/' && j+1 < len(s) && s[j+1] == '*':
			depth++
			j++
		}
	}
	return len(s)
}

func skipLine(s string, i int) int {
	if k := strings.IndexByte(s[i:], '\n'); k >= 0 {
		return i + k
	}
	return len(s)
}

// nextWord devuelve en mayúsculas la palabra que sigue a s[i:] (tras espacios), o "".
func nextWord(s string, i int) string {
	for i < len(s) && isSpaceByte(s[i]) {
		i++
	}
	j := i
	for j < len(s) && isWordByte(s[j]) {
		j++
	}
	return strings.ToUpper(s[i:j])
}

// skipNextWord devuelve la posición siguiente a la palabra que sigue a s[i:].
func skipNextWord(s string, i int) int {
	for i < len(s) && isSpaceByte(s[i]) {
		i++
	}
	for i < len(s) && isWordByte(s[i]) {
		i++
	}
	return i
}

// dollarTag devuelve la etiqueta «$tag$» que abre s[i:], o "" si no es un delimitador de cuerpo ($1 es un parámetro).
func dollarTag(s string, i int) string {
	j := i + 1
	if j < len(s) && s[j] != '$' {
		if !isWordStart(s[j]) {
			return ""
		}
		for j < len(s) && isWordByte(s[j]) && s[j] != '$' {
			j++
		}
	}
	if j < len(s) && s[j] == '$' {
		return s[i : j+1]
	}
	return ""
}

func splitBySemicolon(s, drv string) []Stmt {
	var out []Stmt
	delim := ";"
	start := 0
	has := false // la sentencia en curso ya tiene código (no solo espacios y comentarios)
	var first []string
	isTrigger, inBegin, caseDepth := false, false, 0
	body, depth := false, 0 // dentro de un cuerpo con «;» (BEGIN ATOMIC, rutina de MySQL): los «;» no separan
	reset := func(next int) {
		start, has = next, false
		first, isTrigger, inBegin, caseDepth = first[:0], false, false, 0
		body, depth = false, 0
	}
	emit := func(end int) {
		if !has {
			return
		}
		a, b := start, end
		for a < b && isSpaceByte(s[a]) {
			a++
		}
		for b > a && isSpaceByte(s[b-1]) {
			b--
		}
		if a < b {
			out = append(out, Stmt{SQL: s[a:b], From: a, Count: 1})
		}
	}

	n := len(s)
	for i := 0; i < n; {
		c := s[i]
		switch {
		case isSpaceByte(c):
			i++
		case drv == "mysql" && !has && len(s)-i >= 9 && strings.EqualFold(s[i:i+9], "delimiter") && (i+9 == n || isSpaceByte(s[i+9])):
			// Línea DELIMITER del cliente mysql: no es SQL, cambia el separador.
			eol := skipLine(s, i)
			if arg := strings.TrimSpace(s[i+9 : eol]); arg != "" {
				delim = arg
			}
			i = eol
			reset(i)
		case c == '-' && i+1 < n && s[i+1] == '-' && (drv != "mysql" || i+2 >= n || isSpaceByte(s[i+2]) || s[i+2] < ' '):
			i = skipLine(s, i)
		case c == '#' && drv == "mysql":
			i = skipLine(s, i)
		case c == '/' && i+1 < n && s[i+1] == '*':
			i = skipBlockComment(s, i, drv == "postgres")
		case c == '\'':
			has = true
			esc := drv == "mysql" || (drv == "postgres" && i > 0 && (s[i-1] == 'E' || s[i-1] == 'e') && (i < 2 || !isWordByte(s[i-2])))
			i = skipQuoted(s, i, '\'', esc)
		case c == '"':
			has = true
			i = skipQuoted(s, i, '"', drv == "mysql")
		case c == '`' && (drv == "mysql" || drv == "sqlite"):
			has = true
			i = skipQuoted(s, i, '`', false)
		case c == '[' && drv == "sqlite":
			has = true
			if k := strings.IndexByte(s[i:], ']'); k >= 0 {
				i += k + 1
			} else {
				i = n
			}
		case c == '$' && drv == "postgres" && (i == 0 || !isWordByte(s[i-1])) && dollarTag(s, i) != "":
			has = true
			tag := dollarTag(s, i)
			if k := strings.Index(s[i+len(tag):], tag); k >= 0 {
				i += len(tag) + k + len(tag)
			} else {
				i = n
			}
		case !(isTrigger && inBegin) && !body && strings.HasPrefix(s[i:], delim):
			emit(i)
			i += len(delim)
			reset(i)
		case isWordStart(c):
			has = true
			j := i + 1
			for j < n && isWordByte(s[j]) {
				j++
			}
			if drv == "postgres" || (drv == "mysql" && delim == ";") {
				// Cuerpos con «;» dentro y sin $$ ni DELIMITER: BEGIN ATOMIC (PostgreSQL 14+), y en MySQL/MariaDB el BEGIN
				// de CREATE PROCEDURE/FUNCTION/TRIGGER/EVENT o BEGIN NOT ATOMIC. Se cuentan BEGIN, CASE y END.
				w := strings.ToUpper(s[i:j])
				if drv == "mysql" && len(first) < 12 {
					first = append(first, w)
				}
				switch {
				case w == "BEGIN" && !body:
					next := nextWord(s, j)
					if drv == "postgres" {
						body = next == "ATOMIC"
					} else if len(first) == 1 {
						body = next == "NOT" // BEGIN NOT ATOMIC
					} else if first[0] == "CREATE" {
						for _, f := range first[1:min(len(first), 7)] {
							body = body || f == "PROCEDURE" || f == "FUNCTION" || f == "TRIGGER" || f == "EVENT"
						}
					}
					if body {
						depth = 1
					}
				case body && (w == "BEGIN" || w == "CASE"):
					depth++
				case body && w == "END":
					dec := true
					if drv == "mysql" {
						switch nextWord(s, j) {
						case "IF", "LOOP", "WHILE", "REPEAT": // cierran construcciones que no se cuentan al abrir
							dec = false
						case "CASE": // END CASE: el CASE de después no abre otro
							j = skipNextWord(s, j)
						}
					}
					if dec {
						if depth--; depth <= 0 {
							body = false
						}
					}
				}
			}
			if drv == "sqlite" {
				w := strings.ToUpper(s[i:j])
				if len(first) < 3 {
					first = append(first, w)
					if w == "TRIGGER" && len(first) >= 2 && first[0] == "CREATE" && (len(first) == 2 || first[1] == "TEMP" || first[1] == "TEMPORARY") {
						isTrigger = true
					}
				}
				if isTrigger {
					switch {
					case w == "BEGIN":
						inBegin = true
					case w == "CASE" && inBegin:
						caseDepth++
					case w == "END" && inBegin:
						if caseDepth > 0 {
							caseDepth--
						} else {
							inBegin = false
						}
					}
				}
			}
			i = j
		default:
			has = true
			i++
		}
	}
	emit(n)
	return out
}

// utf16Offsets convierte desplazamientos en bytes (ordenados de menor a mayor) a unidades UTF-16, que es
// como cuenta las posiciones el editor del frontend.
func utf16Offsets(s string, from []int) []int {
	out := make([]int, len(from))
	pos, u := 0, 0
	for k, f := range from {
		for _, r := range s[pos:f] {
			if r >= 0x10000 {
				u += 2
			} else {
				u++
			}
		}
		pos = f
		out[k] = u
	}
	return out
}

// sqlWords devuelve las palabras de la sentencia en mayúsculas, sin las que están dentro de cadenas,
// identificadores entre comillas ni comentarios.
func sqlWords(s, drv string) []string {
	var out []string
	n := len(s)
	for i := 0; i < n; {
		c := s[i]
		switch {
		case c == '-' && i+1 < n && s[i+1] == '-':
			i = skipLine(s, i)
		case c == '#' && drv == "mysql":
			i = skipLine(s, i)
		case c == '/' && i+1 < n && s[i+1] == '*':
			i = skipBlockComment(s, i, drv == "postgres")
		case c == '\'':
			esc := drv == "mysql" || (drv == "postgres" && i > 0 && (s[i-1] == 'E' || s[i-1] == 'e'))
			i = skipQuoted(s, i, '\'', esc)
		case c == '"':
			i = skipQuoted(s, i, '"', drv == "mysql")
		case c == '`':
			i = skipQuoted(s, i, '`', false)
		case c == '[' && (drv == "sqlite" || drv == "mssql"):
			if k := strings.IndexByte(s[i:], ']'); k >= 0 {
				i += k + 1
			} else {
				i = n
			}
		case c == '$' && drv == "postgres" && (i == 0 || !isWordByte(s[i-1])) && dollarTag(s, i) != "":
			tag := dollarTag(s, i)
			if k := strings.Index(s[i+len(tag):], tag); k >= 0 {
				i += len(tag) + k + len(tag)
			} else {
				i = n
			}
		case isWordStart(c):
			j := i + 1
			for j < n && isWordByte(s[j]) {
				j++
			}
			out = append(out, strings.ToUpper(s[i:j]))
			i = j
		default:
			i++
		}
	}
	return out
}

// isReadOnlySelect dice si volver a ejecutar la sentencia es inocuo: empieza como una consulta y no
// contiene INSERT, UPDATE, DELETE, MERGE ni INTO (una CTE de PostgreSQL puede escribir; SELECT … INTO crea una tabla),
// ni toma bloqueos (FOR SHARE) ni llama a funciones con efectos conocidas (nextval, advisory locks…). Una función de
// usuario que escribe no se puede detectar leyendo el texto.
func isReadOnlySelect(sql, drv string) bool {
	words := sqlWords(sql, drv)
	if len(words) == 0 {
		return false
	}
	switch words[0] {
	case "SELECT", "WITH", "VALUES", "TABLE", "SHOW", "DESCRIBE", "DESC", "EXPLAIN":
	default:
		return false
	}
	for _, w := range words {
		switch w {
		case "INSERT", "UPDATE", "DELETE", "MERGE", "INTO",
			"SHARE",                                                                                    // FOR SHARE, LOCK IN SHARE MODE: bloquean filas
			"NEXTVAL", "SETVAL", "SET_CONFIG", "GET_LOCK", "PG_TERMINATE_BACKEND", "PG_CANCEL_BACKEND": // funciones con efectos
			return false
		}
		if strings.HasPrefix(w, "PG_ADVISORY") || strings.HasPrefix(w, "PG_TRY_ADVISORY") {
			return false
		}
	}
	return true
}
