package driver

import (
	"encoding/json"
	"math/rand"
	"strings"
	"testing"
)

// Los analizadores de plan reciben lo que diga el servidor: JSON vacío, de otro tipo, truncado, profundo o absurdo.
// Nada debe provocar un pánico, y lo que salga debe poder serializarse (un ciclo en el árbol tumbaría el proceso).
func TestChaosPlanParsersGarbage(t *testing.T) {
	inputs := []string{
		``, `null`, `[]`, `{}`, `[null]`, `[{}]`, `[{"Plan":null}]`, `[{"Plan":[]}]`, `[{"Plan":"x"}]`, `[{"Plan":{"Plans":"x"}}]`,
		`[{"Plan":{"Plans":[null,1,"a",[]]}}]`, `[{"Plan":{"Node Type":5,"Plan Rows":"7","Total Cost":null,"Plans":[{}]}}]`,
		`{"query_block":null}`, `{"query_block":[]}`, `{"query_block":{"table":"x"}}`, `{"query_block":{"nested_loop":"x"}}`,
		`{"query_block":{"nested_loop":[null,{"table":null},{"table":{"table_name":5}}]}}`,
		`{"query_block":{"ordering_operation":{"ordering_operation":{"grouping_operation":null}}}}`,
		`[1,2,3]`, `"texto"`, `12`, `{"query_block":{"cost_info":{"query_cost":"abc"}}}`, `[{"Plan":{"Node Type":"x"}}`,
		strings.Repeat(`[`, 5000), `[{"Plan":` + strings.Repeat(`{"Plans":[`, 1000) + `{}` + strings.Repeat(`]}`, 1000) + `}]`,
	}
	for _, in := range inputs {
		for _, analyze := range []bool{false, true} {
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("BUG pánico con %.60q (analyze=%v): %v", in, analyze, r)
					}
				}()
				for name, parse := range map[string]func([]byte, bool) (*Plan, error){"pg": parsePostgresPlan, "mysql": parseMySQLPlan} {
					p, err := parse([]byte(in), analyze)
					if err == nil {
						if p == nil || p.Root == nil {
							t.Errorf("BUG %s: sin error pero sin plan con %.60q", name, in)
						} else if _, err := json.Marshal(p); err != nil {
							t.Errorf("BUG %s: el plan no se puede serializar con %.60q: %v", name, in, err)
						}
					}
				}
			}()
		}
	}
}

// Filas de SHOWPLAN con padres que no existen, repetidos o que apuntan a sí mismos.
func TestChaosPlanMSSQLWeirdRows(t *testing.T) {
	row := func(stmt, node, parent int, op string) map[string]any {
		return map[string]any{"StmtId": int64(stmt), "NodeId": int64(node), "Parent": int64(parent), "PhysicalOp": op, "StmtText": op, "EstimateRows": 1.0, "TotalSubtreeCost": 1.0}
	}
	cases := map[string][]map[string]any{
		"padre es él mismo":      {row(1, 1, 0, "Select"), row(1, 2, 2, "Scan")},
		"ciclo de dos":           {row(1, 1, 3, "A"), row(1, 3, 1, "B")},
		"padre inexistente":      {row(1, 1, 0, "Select"), row(1, 2, 99, "Scan")},
		"id repetido":            {row(1, 1, 0, "Select"), row(1, 1, 1, "Scan"), row(1, 1, 1, "Scan")},
		"sin columnas":           {{}, {}},
		"tipos raros":            {{"StmtId": "x", "NodeId": nil, "Parent": []int{1}, "PhysicalOp": 5, "StmtText": nil}},
		"varias sentencias":      {row(1, 1, 0, "A"), row(2, 1, 0, "B"), row(2, 2, 1, "C")},
		"padre apunta a un hijo": {row(1, 1, 2, "A"), row(1, 2, 1, "B")},
	}
	for name, rows := range cases {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("BUG %s: pánico %v", name, r)
				}
			}()
			p := buildMSSQLPlan(rows, true)
			if p == nil || p.Root == nil {
				t.Errorf("BUG %s: sin plan", name)
				return
			}
			// Un ciclo haría que esto no termine o desborde la pila.
			seen := map[*PlanNode]bool{}
			var walk func(n *PlanNode, depth int)
			walk = func(n *PlanNode, depth int) {
				if depth > 100 || seen[n] {
					t.Errorf("BUG %s: el árbol tiene un ciclo o es absurdamente profundo", name)
					return
				}
				seen[n] = true
				for _, c := range n.Children {
					walk(c, depth+1)
				}
			}
			walk(p.Root, 0)
		}()
	}
}

// Mutaciones aleatorias de un plan real: nada debe romper.
func TestChaosPlanFuzz(t *testing.T) {
	seed := []string{
		`[{"Plan":{"Node Type":"Hash Join","Plan Rows":10,"Total Cost":5.5,"Plans":[{"Node Type":"Seq Scan","Relation Name":"t","Plan Rows":3,"Total Cost":1,"Actual Rows":3,"Actual Loops":1,"Actual Total Time":0.1}]},"Execution Time":1.2}]`,
		`{"query_block":{"select_id":1,"cost_info":{"query_cost":"2.40"},"nested_loop":[{"table":{"table_name":"a","access_type":"ALL","rows_examined_per_scan":5}}]}}`,
	}
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 20000; i++ {
		b := []byte(seed[rng.Intn(len(seed))])
		for k := rng.Intn(4); k >= 0; k-- {
			switch rng.Intn(3) {
			case 0:
				b[rng.Intn(len(b))] = "{}[]\",:0nt"[rng.Intn(10)]
			case 1:
				at := rng.Intn(len(b))
				b = append(b[:at], b[min(len(b), at+1+rng.Intn(5)):]...)
			case 2:
				at := rng.Intn(len(b))
				b = append(b[:at], append([]byte(`null`), b[at:]...)...)
			}
			if len(b) == 0 {
				break
			}
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("BUG pánico con %q: %v", b, r)
				}
			}()
			parsePostgresPlan(b, true)
			parseMySQLPlan(b, true)
		}()
	}
}
