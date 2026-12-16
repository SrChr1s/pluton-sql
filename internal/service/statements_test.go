package service

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// testdata/statements.json lo comparten este test y el del divisor del frontend, para que no diverjan.
func TestSplitStatements(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/statements.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name     string   `json:"name"`
		Driver   string   `json:"driver"`
		Script   string   `json:"script"`
		Expected []string `json:"expected"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		got := []string{}
		for _, st := range splitStatements(c.Script, c.Driver) {
			if c.Script[st.From:st.From+len(st.SQL)] != st.SQL {
				t.Errorf("%s: el desplazamiento %d no apunta a %q", c.Name, st.From, st.SQL)
			}
			got = append(got, strings.TrimSpace(st.SQL))
		}
		if !reflect.DeepEqual(got, c.Expected) {
			t.Errorf("%s:\n got  %q\n want %q", c.Name, got, c.Expected)
		}
	}
}

func TestUTF16Offsets(t *testing.T) {
	s := "aé😀b; c"
	got := utf16Offsets(s, []int{0, strings.Index(s, "b"), strings.Index(s, "c")})
	if want := []int{0, 4, 7}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
