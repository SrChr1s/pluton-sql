package driver

import (
	"os"
	"strings"
	"testing"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../testdata/plans/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func find(n *PlanNode, pred func(*PlanNode) bool) *PlanNode {
	if pred(n) {
		return n
	}
	for _, c := range n.Children {
		if f := find(c, pred); f != nil {
			return f
		}
	}
	return nil
}

func TestParsePostgresPlan(t *testing.T) {
	p, err := parsePostgresPlan(fixture(t, "postgres.json"), false)
	if err != nil {
		t.Fatal(err)
	}
	if p.Root == nil || p.Root.Op == "" || p.Root.Cost <= 0 || p.Root.Rows <= 0 || p.Analyzed {
		t.Fatalf("raíz: %+v", p.Root)
	}
	if p.Root.Actual {
		t.Error("sin ANALYZE no hay datos reales")
	}
	scan := find(p.Root, func(n *PlanNode) bool {
		return strings.Contains(n.Op, "Scan") && strings.Contains(n.Detail, "clientes")
	})
	if scan == nil {
		t.Fatalf("debe haber un recorrido de clientes: %s", p.Raw)
	}
	if !strings.HasPrefix(strings.TrimSpace(p.Raw), "[") || !strings.Contains(p.Raw, "\n  ") {
		t.Error("Raw debe ser el JSON con sangría")
	}
	// El coste de un padre incluye el de sus hijos.
	var check func(n *PlanNode)
	check = func(n *PlanNode) {
		for _, c := range n.Children {
			if c.Cost > n.Cost+1e-9 {
				t.Errorf("%s cuesta menos (%v) que su hijo %s (%v)", n.Op, n.Cost, c.Op, c.Cost)
			}
			check(c)
		}
	}
	check(p.Root)
}

func TestParsePostgresAnalyze(t *testing.T) {
	p, err := parsePostgresPlan(fixture(t, "postgres_analyze.json"), true)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Analyzed || p.TotalMs <= 0 || !p.Root.Actual || p.Root.Loops < 1 {
		t.Errorf("datos reales: %+v totalMs=%v", p.Root, p.TotalMs)
	}
}

func TestParsePostgresPlanRejectsGarbage(t *testing.T) {
	for _, in := range []string{"", "no es json", "[]", `[{"x":1}]`} {
		if _, err := parsePostgresPlan([]byte(in), false); err == nil {
			t.Errorf("%q debía fallar", in)
		}
	}
}

func TestParseMySQLPlan(t *testing.T) {
	p, err := parseMySQLPlan(fixture(t, "mariadb.json"), false)
	if err != nil {
		t.Fatal(err)
	}
	if p.Root.Op != "Bloque de consulta" || p.Root.Cost <= 0 {
		t.Fatalf("raíz: %+v", p.Root)
	}
	c := find(p.Root, func(n *PlanNode) bool { return strings.Contains(n.Detail, "en c") })
	d := find(p.Root, func(n *PlanNode) bool { return strings.Contains(n.Detail, "en d") })
	if c == nil || d == nil {
		t.Fatalf("faltan las tablas c y d: %s", p.Raw)
	}
	if c.Op != "Rango del índice" || d.Op != "Búsqueda por índice" || c.Rows != 2 || c.Cost <= 0 {
		t.Errorf("c=%+v d=%+v", c, d)
	}
	if !strings.Contains(c.Detail, "índice PRIMARY") || !strings.Contains(c.Detail, "Condición:") {
		t.Errorf("detalle de c: %q", c.Detail)
	}
}

func TestParseMySQLAnalyze(t *testing.T) {
	p, err := parseMySQLPlan(fixture(t, "mariadb_analyze.json"), true)
	if err != nil {
		t.Fatal(err)
	}
	c := find(p.Root, func(n *PlanNode) bool { return strings.Contains(n.Detail, "en c") })
	if c == nil || !c.Actual || c.ActualRows != 2 || c.Loops != 1 || c.ActualMs <= 0 || p.TotalMs <= 0 {
		t.Errorf("c=%+v totalMs=%v", c, p.TotalMs)
	}
}

func TestParseMySQLPlanWrappers(t *testing.T) {
	// Forma de MySQL 8: cost_info, ordenación y agrupación envolviendo al bucle anidado.
	raw := `{"query_block":{"select_id":1,"cost_info":{"query_cost":"4.50"},"ordering_operation":{"using_filesort":true,
	  "grouping_operation":{"using_temporary_table":true,"nested_loop":[{"table":{"table_name":"t","access_type":"ALL",
	  "rows_examined_per_scan":10,"cost_info":{"read_cost":"1.0","eval_cost":"1.0"},"attached_condition":"(t.a > 1)"}}]}}}}`
	p, err := parseMySQLPlan([]byte(raw), false)
	if err != nil {
		t.Fatal(err)
	}
	if p.Root.Cost != 4.5 {
		t.Errorf("coste de la raíz: %v", p.Root.Cost)
	}
	ord := p.Root.Children[0]
	grp := ord.Children[0]
	tbl := grp.Children[0]
	if ord.Op != "Ordenación" || !strings.Contains(ord.Detail, "filesort") || grp.Op != "Agrupación" || tbl.Op != "Recorrido de la tabla" || tbl.Cost != 2 || tbl.Rows != 10 {
		t.Errorf("árbol: %q %q %q %+v", ord.Op, ord.Detail, grp.Op, tbl)
	}
	if ord.Cost != 2 || grp.Cost != 2 {
		t.Errorf("los envolventes suman el coste de lo que contienen: %v %v", ord.Cost, grp.Cost)
	}
}

func TestBuildMSSQLPlan(t *testing.T) {
	rows := []map[string]any{
		{"StmtText": "SELECT * FROM t", "StmtId": int64(1), "NodeId": int64(1), "Parent": int64(0), "PhysicalOp": nil, "Type": "SELECT", "EstimateRows": 5.0, "TotalSubtreeCost": 0.03},
		{"StmtText": "  |--Clustered Index Scan(OBJECT:([t].[PK]))", "StmtId": int64(1), "NodeId": int64(2), "Parent": int64(1), "PhysicalOp": "Clustered Index Scan", "Argument": "OBJECT:([t].[PK])", "EstimateRows": 5.0, "TotalSubtreeCost": 0.03},
	}
	p := buildMSSQLPlan(rows, false)
	if p.Root.Op != "SELECT" || len(p.Root.Children) != 1 || p.Root.Children[0].Op != "Clustered Index Scan" || p.Root.Children[0].Detail != "OBJECT:([t].[PK])" {
		t.Fatalf("%+v", p.Root)
	}
	if !strings.Contains(p.Raw, "\n  ") {
		t.Errorf("Raw con sangría: %q", p.Raw)
	}
	// ANALYZE: las filas reales y las ejecuciones.
	rows[1]["Rows"], rows[1]["Executes"] = int64(5), int64(1)
	p = buildMSSQLPlan(rows, true)
	if c := p.Root.Children[0]; !c.Actual || c.ActualRows != 5 || c.Loops != 1 {
		t.Errorf("%+v", c)
	}
}
