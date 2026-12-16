package driver

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// PlanNode es un operador de un plan de ejecución. Los motores cuentan cosas distintas; aquí se unifican.
type PlanNode struct {
	Op     string `json:"op"`
	Detail string `json:"detail"`
	// Rows son las filas estimadas (-1 si el motor no las da).
	Rows float64 `json:"rows"`
	// Cost es el coste estimado del operador con todo lo que cuelga de él (0 si el motor no lo da).
	Cost float64 `json:"cost"`
	// Actual indica que hay datos reales (el plan se obtuvo ejecutando la sentencia).
	Actual     bool        `json:"actual"`
	ActualRows float64     `json:"actualRows"` // por vuelta, como lo cuentan los motores
	ActualMs   float64     `json:"actualMs"`   // tiempo total del operador, todas sus vueltas (0 si el motor no lo da)
	Loops      float64     `json:"loops"`
	Children   []*PlanNode `json:"children"`
}

// Plan es el plan de ejecución de una sentencia.
type Plan struct {
	// Root es el árbol de operadores; nil si el motor solo dio texto.
	Root *PlanNode `json:"root"`
	// Raw es el plan tal como lo devolvió el motor (JSON con sangría o texto).
	Raw      string  `json:"raw"`
	Analyzed bool    `json:"analyzed"`
	TotalMs  float64 `json:"totalMs"` // tiempo de ejecución real, si el motor lo da
}

// Querier es lo que comparten *sql.DB, *sql.Conn y *sql.Tx.
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// Explainer lo implementan los motores que saben dar el plan de una sentencia. analyze la ejecuta de verdad
// para traer también los datos reales: quien llama decide si eso es aceptable.
type Explainer interface {
	Explain(ctx context.Context, q Querier, sqlText string, analyze bool) (*Plan, error)
}

func str(m map[string]any, k string) string {
	switch v := m[k].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

func num(m map[string]any, k string) float64 {
	switch v := m[k].(type) {
	case float64:
		return v
	case string:
		f, _ := strconv.ParseFloat(v, 64)
		return f
	}
	return 0
}

func toFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int64:
		return float64(x)
	case int32:
		return float64(x)
	case int:
		return float64(x)
	case []byte:
		f, _ := strconv.ParseFloat(string(x), 64)
		return f
	case string:
		f, _ := strconv.ParseFloat(x, 64)
		return f
	}
	return 0
}

func toStr(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case []byte:
		return string(x)
	case string:
		return x
	}
	return fmt.Sprint(v)
}

func indentJSON(raw []byte) string {
	var b bytes.Buffer
	if json.Indent(&b, raw, "", "  ") != nil {
		return string(raw)
	}
	return b.String()
}

// readMaps lee todas las filas de rows como mapas columna → valor.
func readMaps(rows *sql.Rows) ([]string, []map[string]any, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, nil, err
	}
	var out []map[string]any
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, nil, err
		}
		m := make(map[string]any, len(cols))
		for i, c := range cols {
			m[c] = vals[i]
		}
		out = append(out, m)
	}
	return cols, out, rows.Err()
}

// tableText formatea filas como texto en columnas, para los planes que solo vienen como tabla.
func tableText(cols []string, rows []map[string]any) string {
	var sb strings.Builder
	sb.WriteString(strings.Join(cols, "\t") + "\n")
	for _, r := range rows {
		parts := make([]string, len(cols))
		for i, c := range cols {
			parts[i] = toStr(r[c])
		}
		sb.WriteString(strings.Join(parts, "\t") + "\n")
	}
	return sb.String()
}

// --- PostgreSQL ---

func (postgres) Explain(ctx context.Context, q Querier, sqlText string, analyze bool) (*Plan, error) {
	opts := "FORMAT JSON"
	if analyze {
		opts = "ANALYZE, BUFFERS, FORMAT JSON"
	}
	rows, err := q.QueryContext(ctx, "EXPLAIN ("+opts+") "+sqlText)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var raw string
	for rows.Next() {
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return parsePostgresPlan([]byte(raw), analyze)
}

func parsePostgresPlan(raw []byte, analyze bool) (*Plan, error) {
	var docs []struct {
		Plan          map[string]any `json:"Plan"`
		ExecutionTime float64        `json:"Execution Time"`
	}
	if err := json.Unmarshal(raw, &docs); err != nil || len(docs) == 0 || docs[0].Plan == nil {
		return nil, errors.New("PostgreSQL no devolvió un plan que se pueda leer")
	}
	return &Plan{Root: pgNode(docs[0].Plan), Raw: indentJSON(raw), Analyzed: analyze, TotalMs: docs[0].ExecutionTime}, nil
}

func pgNode(m map[string]any) *PlanNode {
	n := &PlanNode{Op: str(m, "Node Type"), Rows: num(m, "Plan Rows"), Cost: num(m, "Total Cost"), Children: []*PlanNode{}}
	var parts []string
	if jt := str(m, "Join Type"); jt != "" {
		parts = append(parts, "Join: "+jt)
	}
	if rel := str(m, "Relation Name"); rel != "" {
		s := "en " + rel
		if alias := str(m, "Alias"); alias != "" && alias != rel {
			s += " " + alias
		}
		parts = append(parts, s)
	}
	if idx := str(m, "Index Name"); idx != "" {
		parts = append(parts, "índice "+idx)
	}
	for _, k := range []string{"Index Cond", "Recheck Cond", "Hash Cond", "Merge Cond", "Join Filter", "Filter"} {
		if s := str(m, k); s != "" {
			parts = append(parts, k+": "+s)
		}
	}
	for _, k := range []string{"Sort Key", "Group Key"} {
		if keys, ok := m[k].([]any); ok && len(keys) > 0 {
			ss := make([]string, len(keys))
			for i, v := range keys {
				ss[i] = fmt.Sprint(v)
			}
			parts = append(parts, k+": "+strings.Join(ss, ", "))
		}
	}
	n.Detail = strings.Join(parts, " · ")
	if _, ok := m["Actual Rows"]; ok {
		n.Actual = true
		n.ActualRows = num(m, "Actual Rows")
		n.Loops = num(m, "Actual Loops")
		n.ActualMs = num(m, "Actual Total Time") * max(n.Loops, 1)
	}
	if kids, ok := m["Plans"].([]any); ok {
		for _, k := range kids {
			if km, ok := k.(map[string]any); ok {
				n.Children = append(n.Children, pgNode(km))
			}
		}
	}
	return n
}

// --- MySQL y MariaDB ---

func (mysqlDialect) Explain(ctx context.Context, q Querier, sqlText string, analyze bool) (*Plan, error) {
	var version string
	if rows, err := q.QueryContext(ctx, "SELECT VERSION()"); err == nil {
		for rows.Next() {
			_ = rows.Scan(&version)
		}
		rows.Close()
	}
	maria := strings.Contains(strings.ToLower(version), "mariadb")

	query := "EXPLAIN FORMAT=JSON " + sqlText
	switch {
	case analyze && maria:
		query = "ANALYZE FORMAT=JSON " + sqlText
	case analyze:
		// MySQL solo da el plan analizado como un árbol de texto.
		return mysqlTextPlan(ctx, q, "EXPLAIN ANALYZE "+sqlText, true)
	}
	rows, err := q.QueryContext(ctx, query)
	if err != nil {
		if analyze {
			return nil, err
		}
		// Un servidor antiguo (sin FORMAT=JSON): el EXPLAIN de siempre, como texto.
		if p, err2 := mysqlTextPlan(ctx, q, "EXPLAIN "+sqlText, false); err2 == nil {
			return p, nil
		}
		return nil, err
	}
	defer rows.Close()
	var raw string
	for rows.Next() {
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return parseMySQLPlan([]byte(raw), analyze)
}

func mysqlTextPlan(ctx context.Context, q Querier, query string, analyzed bool) (*Plan, error) {
	rows, err := q.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, data, err := readMaps(rows)
	if err != nil {
		return nil, err
	}
	var raw string
	if len(cols) == 1 { // EXPLAIN ANALYZE: una columna con el árbol
		for _, r := range data {
			raw += toStr(r[cols[0]]) + "\n"
		}
	} else {
		raw = tableText(cols, data)
	}
	return &Plan{Raw: raw, Analyzed: analyzed}, nil
}

// Claves del JSON de MySQL/MariaDB que envuelven a otros operadores, en el orden en que se recorren.
var myWrappers = []struct{ key, label string }{
	{"ordering_operation", "Ordenación"}, {"grouping_operation", "Agrupación"}, {"duplicates_removal", "Eliminar duplicados"},
	{"windowing", "Ventana"}, {"buffer_result", "Buffer"}, {"union_result", "Unión"},
	{"materialized_from_subquery", "Materializar subconsulta"}, {"table", "table"}, {"query_block", "Bloque de consulta"},
}

var myArrays = []string{"nested_loop", "attached_subqueries", "optimized_away_subqueries", "query_specifications", "subqueries"}

func parseMySQLPlan(raw []byte, analyze bool) (*Plan, error) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, errors.New("el servidor no devolvió un plan que se pueda leer")
	}
	qb, _ := doc["query_block"].(map[string]any)
	if qb == nil {
		return nil, errors.New("el plan no trae query_block")
	}
	root := myNode("query_block", qb)
	if c := num(mapOf(qb, "cost_info"), "query_cost"); c > 0 {
		root.Cost = c
	} else if c := num(qb, "cost"); c > 0 {
		root.Cost = c
	}
	return &Plan{Root: root, Raw: indentJSON(raw), Analyzed: analyze, TotalMs: num(qb, "r_total_time_ms")}, nil
}

func mapOf(m map[string]any, k string) map[string]any {
	v, _ := m[k].(map[string]any)
	return v
}

var myAccess = map[string]string{
	"ALL": "Recorrido de la tabla", "index": "Recorrido del índice", "range": "Rango del índice", "ref": "Búsqueda por índice",
	"eq_ref": "Búsqueda única por índice", "const": "Fila constante", "system": "Fila constante", "fulltext": "Texto completo",
	"ref_or_null": "Búsqueda por índice (o NULL)", "index_merge": "Combinar índices", "unique_subquery": "Subconsulta única", "index_subquery": "Subconsulta por índice",
}

func myNode(key string, m map[string]any) *PlanNode {
	n := &PlanNode{Op: key, Rows: -1, Children: []*PlanNode{}}
	for _, w := range myWrappers {
		if w.key == key {
			n.Op = w.label
		}
	}
	var parts []string
	if key == "table" {
		n.Op = str(m, "access_type")
		if label, ok := myAccess[n.Op]; ok {
			n.Op = label
		}
		if t := str(m, "table_name"); t != "" {
			parts = append(parts, "en "+t)
		}
		if k := str(m, "key"); k != "" {
			parts = append(parts, "índice "+k)
		}
		for _, c := range []string{"attached_condition", "index_condition"} {
			if s := str(m, c); s != "" {
				parts = append(parts, "Condición: "+s)
			}
		}
		for _, k := range []string{"rows_examined_per_scan", "rows"} {
			if _, ok := m[k]; ok {
				n.Rows = num(m, k)
				break
			}
		}
		ci := mapOf(m, "cost_info") // MySQL
		n.Cost = num(ci, "read_cost") + num(ci, "eval_cost")
		if n.Cost == 0 {
			n.Cost = num(m, "cost") // MariaDB
		}
		if _, ok := m["r_loops"]; ok { // ANALYZE de MariaDB
			n.Actual = true
			n.ActualRows = num(m, "r_rows")
			n.Loops = num(m, "r_loops")
			n.ActualMs = num(m, "r_total_time_ms")
			if n.ActualMs == 0 {
				n.ActualMs = num(m, "r_table_time_ms") + num(m, "r_other_time_ms")
			}
		}
	}
	if b, _ := m["using_filesort"].(bool); b {
		parts = append(parts, "filesort")
	}
	if b, _ := m["using_temporary_table"].(bool); b {
		parts = append(parts, "tabla temporal")
	}
	n.Detail = strings.Join(parts, " · ")

	add := func(c *PlanNode) { n.Children = append(n.Children, c) }
	for _, w := range myWrappers {
		if w.key == "table" && key == "table" {
			continue
		}
		if sub := mapOf(m, w.key); sub != nil {
			add(myNode(w.key, sub))
		}
	}
	for _, a := range myArrays {
		items, _ := m[a].([]any)
		for _, it := range items {
			im, _ := it.(map[string]any)
			keys := make([]string, 0, len(im))
			for k := range im {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if sub, ok := im[k].(map[string]any); ok {
					add(myNode(k, sub))
				}
			}
		}
	}
	// Los operadores envolventes no traen coste propio: el de lo que contienen.
	if n.Cost == 0 && len(n.Children) > 0 {
		for _, c := range n.Children {
			n.Cost += c.Cost
		}
	}
	return n
}

// --- SQLite ---

func (sqlite) Explain(ctx context.Context, q Querier, sqlText string, analyze bool) (*Plan, error) {
	rows, err := q.QueryContext(ctx, "EXPLAIN QUERY PLAN "+sqlText)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	_, data, err := readMaps(rows)
	if err != nil {
		return nil, err
	}
	root := &PlanNode{Op: "Consulta", Rows: -1, Children: []*PlanNode{}}
	byID := map[int64]*PlanNode{0: root}
	var raw strings.Builder
	depth := map[int64]int{0: -1}
	for _, r := range data {
		id, parent := int64(toFloat(r["id"])), int64(toFloat(r["parent"]))
		detail := toStr(r["detail"])
		n := &PlanNode{Op: detail, Rows: -1, Children: []*PlanNode{}}
		// SCAN y SEARCH son el verbo; el resto de la línea, lo que recorren.
		if op, rest, ok := strings.Cut(detail, " "); ok && (op == "SCAN" || op == "SEARCH") {
			n.Op, n.Detail = op, rest
		}
		p := byID[parent]
		if p == nil {
			p = root
		}
		p.Children = append(p.Children, n)
		byID[id] = n
		depth[id] = depth[parent] + 1
		raw.WriteString(strings.Repeat("  ", max(depth[id], 0)) + detail + "\n")
	}
	return &Plan{Root: root, Raw: raw.String()}, nil
}

// --- SQL Server ---

func (mssql) Explain(ctx context.Context, q Querier, sqlText string, analyze bool) (*Plan, error) {
	// Estos SET deben ir solos en su lote y valen para toda la sesión (la conexión): se apagan siempre.
	set, off := "SET SHOWPLAN_ALL ON", "SET SHOWPLAN_ALL OFF"
	if analyze {
		set, off = "SET STATISTICS PROFILE ON", "SET STATISTICS PROFILE OFF"
	}
	if _, err := q.ExecContext(ctx, set); err != nil {
		return nil, err
	}
	defer q.ExecContext(context.WithoutCancel(ctx), off)

	rows, err := q.QueryContext(ctx, sqlText)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var planRows []map[string]any
	for {
		cols, data, err := readPlanSet(rows)
		if err != nil {
			return nil, err
		}
		if isPlanSet(cols) {
			planRows = data
		}
		if !rows.NextResultSet() {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(planRows) == 0 {
		return nil, errors.New("SQL Server no devolvió un plan")
	}
	return buildMSSQLPlan(planRows, analyze), nil
}

func isPlanSet(cols []string) bool {
	var node, op bool
	for _, c := range cols {
		node = node || c == "NodeId"
		op = op || c == "PhysicalOp"
	}
	return node && op
}

// readPlanSet lee el conjunto de filas actual; los de datos (con ANALYZE) se descartan sin guardarlos.
func readPlanSet(rows *sql.Rows) ([]string, []map[string]any, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, nil, err
	}
	if !isPlanSet(cols) {
		for rows.Next() {
		}
		return cols, nil, rows.Err()
	}
	return readMaps(rows)
}

func buildMSSQLPlan(data []map[string]any, analyze bool) *Plan {
	type key struct{ stmt, node int64 }
	nodes := map[key]*PlanNode{}
	var roots []*PlanNode
	var raw strings.Builder
	depthOf := map[key]int{}
	for _, r := range data {
		k := key{int64(toFloat(r["StmtId"])), int64(toFloat(r["NodeId"]))}
		parent := int64(toFloat(r["Parent"]))
		text := strings.TrimSpace(toStr(r["StmtText"]))
		op := toStr(r["PhysicalOp"])
		if op == "" {
			op = toStr(r["Type"]) // la fila de la sentencia (SELECT, INSERT…)
		}
		n := &PlanNode{Op: op, Detail: strings.TrimSpace(toStr(r["Argument"])), Rows: toFloat(r["EstimateRows"]), Cost: toFloat(r["TotalSubtreeCost"]), Children: []*PlanNode{}}
		if toStr(r["PhysicalOp"]) == "" {
			n.Detail = text
		}
		if _, ok := r["Executes"]; ok && analyze {
			n.Actual = true
			n.ActualRows = toFloat(r["Rows"])
			n.Loops = toFloat(r["Executes"])
		}
		nodes[k] = n
		if p := nodes[key{k.stmt, parent}]; parent != 0 && p != nil {
			p.Children = append(p.Children, n)
			depthOf[k] = depthOf[key{k.stmt, parent}] + 1
		} else {
			roots = append(roots, n)
		}
		raw.WriteString(strings.Repeat("  ", depthOf[k]) + text + "\n")
	}
	root := roots[0]
	if len(roots) > 1 {
		root = &PlanNode{Op: "Lote", Rows: -1, Children: roots}
	}
	return &Plan{Root: root, Raw: raw.String(), Analyzed: analyze}
}
