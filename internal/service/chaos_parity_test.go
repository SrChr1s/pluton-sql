package service

import (
	"encoding/json"
	"math/rand"
	"os"
	"strings"
	"testing"
)

// Genera scripts aleatorios y guarda cómo los parte el divisor de Go; un test de vitest compara con el de TypeScript.
// Solo actúa con CHAOS_PARITY_OUT=<archivo>.
func TestChaosParityDump(t *testing.T) {
	out := os.Getenv("CHAOS_PARITY_OUT")
	if out == "" {
		t.Skip("sin CHAOS_PARITY_OUT")
	}
	frags := []string{
		"SELECT 1", "SELECT", " ", "\n", "\r\n", ";", ";", ";", "'", "''", "\"", "`", "[", "]", "--", "-- x\n", "/*", "*/", "/* a */",
		"#", "$$", "$a$", "$1", "E'", "e'", "\\", "\\'", "BEGIN", "END", "CASE", "CREATE TRIGGER t AFTER INSERT ON x ", "CREATE TEMP TRIGGER ",
		"DELIMITER //\n", "DELIMITER ;\n", "delimiter $$\n", "//", "GO\n", "go 3\n", "\nGO\n", "😀", "ñ", "é", "\t", "(", ")", "x", "-", "/", "*",
		"INSERT INTO t VALUES (1)", "TRIGGER", "CREATE PROCEDURE p() ", "CREATE FUNCTION f() ", "CREATE TRIGGER x ", "BEGIN NOT ATOMIC ", " BEGIN ATOMIC ", "NOT", "ATOMIC", "END IF", "END CASE", "END WHILE", "LOOP", "REPEAT", "WHILE", "IF", "CASE WHEN 1 THEN 2 ", "BEGIN SELECT 1; ", "CREATE", "TEMP", " ", " ",
	}
	rng := rand.New(rand.NewSource(42))
	type c struct {
		Driver string   `json:"driver"`
		Script string   `json:"script"`
		Want   []string `json:"want"`
	}
	var all []c
	for _, drv := range []string{"postgres", "mysql", "sqlite", "mssql"} {
		for i := 0; i < 8000; i++ {
			var sb strings.Builder
			for n := rng.Intn(24) + 1; n > 0; n-- {
				sb.WriteString(frags[rng.Intn(len(frags))])
			}
			s := sb.String()
			want := []string{}
			for _, st := range splitStatements(s, drv) {
				want = append(want, st.SQL)
			}
			all = append(all, c{drv, s, want})
		}
	}
	b, _ := json.Marshal(all)
	if err := os.WriteFile(out, b, 0o644); err != nil {
		t.Fatal(err)
	}
}
