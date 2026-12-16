package service

import (
	"fmt"
	"strings"
	"testing"
)

func numbered(n int, mut func(i int, line string) string) string {
	var b strings.Builder
	b.WriteString("id,nombre\n")
	for i := 1; i <= n; i++ {
		l := fmt.Sprintf("%d,persona %d", i, i)
		if mut != nil {
			l = mut(i, l)
		}
		b.WriteString(l + "\n")
	}
	return b.String()
}

// Los tamaños alrededor del límite del lote (500 filas) insertan todas las filas, ni una más ni una menos.
func TestImportBatchBoundaries(t *testing.T) {
	for _, n := range []int{1, 2, 499, 500, 501, 999, 1000, 1001, 2503} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			s, db := newImport(t)
			res, err := s.Run("i", importReq(csvFile(t, numbered(n, nil)), ImportMap{"id", 0}, ImportMap{"nombre", 1}))
			if err != nil || res.Inserted != int64(n) {
				t.Fatalf("%v %+v", err, res)
			}
			if got := rowCount(t, db, "destino"); got != n {
				t.Errorf("hay %d filas, se esperaban %d", got, n)
			}
			var sum int
			db.QueryRow(`SELECT sum(id) FROM destino`).Scan(&sum)
			if sum != n*(n+1)/2 {
				t.Errorf("BUG las filas no son las del archivo: suma de ids %d", sum)
			}
		})
	}
}

// Un error en medio del lote da la línea exacta y no deja nada; también un choque entre filas de lotes distintos.
func TestImportBatchErrorLines(t *testing.T) {
	cases := []struct {
		name string
		csv  string
		want string
	}{
		{"id inválido en la fila 700", numbered(1200, func(i int, l string) string {
			if i == 700 {
				return "abc,fila rota"
			}
			return l
		}), "línea 701"},
		{"id repetido en el mismo lote", numbered(1200, func(i int, l string) string {
			if i == 620 {
				return "619,duplicado"
			}
			return l
		}), "línea 621"},
		{"id repetido entre lotes distintos", numbered(1200, func(i int, l string) string {
			if i == 1100 {
				return "3,duplicado"
			}
			return l
		}), "no se importó nada"},
		{"última fila del archivo", numbered(501, func(i int, l string) string {
			if i == 501 {
				return "1,otra"
			}
			return l
		}), "no se importó nada"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, db := newImport(t)
			_, err := s.Run("i", importReq(csvFile(t, c.csv), ImportMap{"id", 0}, ImportMap{"nombre", 1}))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("se esperaba %q: %v", c.want, err)
			}
			if n := rowCount(t, db, "destino"); n != 0 {
				t.Errorf("BUG la importación fallida dejó %d filas", n)
			}
			// y el pool sigue sirviendo: un import correcto después funciona
			if res, err := s.Run("i", importReq(csvFile(t, numbered(10, nil)), ImportMap{"id", 0}, ImportMap{"nombre", 1})); err != nil || res.Inserted != 10 {
				t.Errorf("tras el fallo: %v %+v", err, res)
			}
		})
	}
}

// Con muchas columnas el lote se reduce para no pasar del máximo de parámetros del motor.
func TestImportWideTable(t *testing.T) {
	s, db := newImport(t)
	var cols []string
	for i := 0; i < 40; i++ {
		cols = append(cols, fmt.Sprintf("c%d TEXT", i))
	}
	if _, err := db.Exec("CREATE TABLE ancha (" + strings.Join(cols, ", ") + ")"); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	var maps []ImportMap
	for i := 0; i < 40; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "c%d", i)
		maps = append(maps, ImportMap{fmt.Sprintf("c%d", i), i})
	}
	b.WriteByte('\n')
	for r := 0; r < 1500; r++ {
		for i := 0; i < 40; i++ {
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, "v%d_%d", r, i)
		}
		b.WriteByte('\n')
	}
	req := ImportRequest{Table: ref("ancha"), Path: csvFile(t, b.String()), HasHeader: true, Mapping: maps}
	if res, err := s.Run("i", req); err != nil || res.Inserted != 1500 {
		t.Fatalf("%v %+v", err, res)
	}
	var last string
	db.QueryRow(`SELECT c39 FROM ancha WHERE c0 = 'v1499_0'`).Scan(&last)
	if last != "v1499_39" {
		t.Errorf("fila final mal importada: %q", last)
	}
}
