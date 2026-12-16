package service

import (
	"reflect"
	"testing"
)

func TestSplitGoBatches(t *testing.T) {
	cases := []struct {
		name, in string
		want     []batch
	}{
		{"sin GO", "SELECT 1", []batch{{"SELECT 1", 1, 0}}},
		{"USE y ALTER", "-- x\nUSE [A]  -- c\nGO\nALTER PROCEDURE p AS\nSELECT 1\n", []batch{
			{"-- x\nUSE [A]  -- c\n", 1, 0}, {"ALTER PROCEDURE p AS\nSELECT 1\n", 1, 0}}},
		{"GO con minúsculas, CRLF y comentario", "a\r\n  go -- fin\r\nb", []batch{{"a\r\n", 1, 0}, {"b", 1, 0}}},
		{"GO n", "INSERT x\nGO 3\n", []batch{{"INSERT x\n", 3, 0}}},
		{"vacíos", "GO\n\nGO\nSELECT 1\nGO", []batch{{"SELECT 1\n", 1, 0}}},
		{"GO en cadena", "SELECT 'a\nGO\nb'\nGO\nSELECT 2", []batch{{"SELECT 'a\nGO\nb'\n", 1, 0}, {"SELECT 2", 1, 0}}},
		{"GO en comentario de bloque", "/* x\nGO\n*/ SELECT 1", []batch{{"/* x\nGO\n*/ SELECT 1", 1, 0}}},
		{"GO en corchetes", "SELECT [a\nGO\nb]", []batch{{"SELECT [a\nGO\nb]", 1, 0}}},
		{"no es GO", "GOTO x\nGOSUB\nSELECT go FROM t", []batch{{"GOTO x\nGOSUB\nSELECT go FROM t", 1, 0}}},
		{"comilla escapada", "SELECT 'it''s'\nGO\nSELECT 2", []batch{{"SELECT 'it''s'\n", 1, 0}, {"SELECT 2", 1, 0}}},
	}
	for _, c := range cases {
		got := splitGoBatches(c.in)
		for i := range got {
			got[i].from = 0 // el desplazamiento se prueba aparte
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestSplitGoBatchesOffsets(t *testing.T) {
	script := "SELECT 1\nGO\n\nSELECT 'é'\nGO 2\nSELECT 3"
	got := splitGoBatches(script)
	if len(got) != 3 {
		t.Fatalf("lotes: %+v", got)
	}
	for _, b := range got {
		if script[b.from:b.from+len(b.sql)] != b.sql {
			t.Errorf("el desplazamiento %d no apunta al lote %q", b.from, b.sql)
		}
	}
}
