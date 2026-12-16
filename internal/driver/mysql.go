package driver

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"regexp"
	"strings"

	"github.com/go-sql-driver/mysql"

	"github.com/SrChr1s/pluton-sql/internal/config"
)

type mysqlDialect struct{}

func init() { register(mysqlDialect{}) }

func (mysqlDialect) Name() string       { return "mysql" }
func (mysqlDialect) DriverName() string { return "mysql" }
func (mysqlDialect) DefaultPort() int   { return 3306 }

func (d mysqlDialect) DSN(p config.ConnectionProfile, password, database string) string {
	return d.config(p, password, database).FormatDSN()
}

// Open abre el pool con un conector y no con una cadena DSN: el formato DSN de este driver no puede representar un
// usuario con «:» (lo parte en usuario y contraseña).
func (d mysqlDialect) Open(p config.ConnectionProfile, password, database string) (*sql.DB, error) {
	c, err := mysql.NewConnector(d.config(p, password, database))
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(c), nil
}

func (mysqlDialect) config(p config.ConnectionProfile, password, database string) *mysql.Config {
	host, port := hostPort(p, 3306)
	cfg := mysql.NewConfig()
	cfg.User = p.User
	cfg.Passwd = password
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(host, port)
	cfg.DBName = pick(database, p.Database)
	cfg.ParseTime = true
	// RowsAffected cuenta filas coincidentes y no solo modificadas: un UPDATE que deja
	// el mismo valor devolvería 0 y se tomaría por fila no encontrada.
	cfg.ClientFoundRows = true
	if v := legacyTLS(p.TLSMinVersion); v != "" {
		name := "pluton-tls-" + v
		if err := mysql.RegisterTLSConfig(name, legacyTLSConfig(tlsVersions[v])); err == nil {
			cfg.TLSConfig = name
		}
	}
	return cfg
}

func (mysqlDialect) ListDatabases(ctx context.Context, db *sql.DB) ([]string, error) {
	return queryStrings(ctx, db, `SELECT schema_name FROM information_schema.schemata
		WHERE schema_name NOT IN ('information_schema','performance_schema','mysql','sys') ORDER BY schema_name`)
}

// MySQL no tiene nivel de esquema separado de la base de datos.
func (mysqlDialect) ListSchemas(context.Context, *sql.DB) ([]string, error) { return []string{""}, nil }

func (mysqlDialect) ListTables(ctx context.Context, db *sql.DB, _ string) ([]TableInfo, error) {
	rows, err := db.QueryContext(ctx, `SELECT table_name, table_type FROM information_schema.tables
		WHERE table_schema=DATABASE() ORDER BY table_name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TableInfo
	for rows.Next() {
		var n, t string
		if err := rows.Scan(&n, &t); err != nil {
			return nil, err
		}
		out = append(out, TableInfo{Name: n, Type: tableType(t)})
	}
	return out, rows.Err()
}

func (mysqlDialect) ListColumns(ctx context.Context, db *sql.DB, _, table string) ([]ColumnInfo, error) {
	rows, err := db.QueryContext(ctx, `SELECT column_name, column_type, is_nullable='YES', COALESCE(NULLIF(column_default,'NULL'),''), column_key='PRI', extra LIKE '%auto_increment%', column_comment
		FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name=? ORDER BY ordinal_position`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanColumns(rows)
}

func (mysqlDialect) ListIndexes(ctx context.Context, db *sql.DB, _, table string) ([]IndexInfo, error) {
	rows, err := db.QueryContext(ctx, `SELECT index_name, column_name, non_unique=0, index_name='PRIMARY'
		FROM information_schema.statistics WHERE table_schema=DATABASE() AND table_name=?
		ORDER BY index_name, seq_in_index`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanIndexes(rows)
}

func (mysqlDialect) Quote(ident string) string { return quoteWith("`", "`", ident) }
func (mysqlDialect) Param(n int) string        { return "?" }
func (mysqlDialect) PageSQL(from, where, order string, limit, offset int) (string, int) {
	return limitOffsetSQL(from, where, order, limit, offset)
}

// ListAllColumns no cruza columns con information_schema.tables: ese JOIN abre la definición de cada tabla y con 3000
// tablas tarda 6 s (frente a 0,15 s). Las vistas se detectan con information_schema.views, que es barata.
func (mysqlDialect) ListAllColumns(ctx context.Context, db *sql.DB) ([]ColumnRef, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT '', c.table_name,
		  CASE WHEN c.table_name IN (SELECT v.table_name FROM information_schema.views v WHERE v.table_schema = DATABASE()) THEN 'VIEW' ELSE 'BASE TABLE' END,
		  c.column_name, c.data_type
		FROM information_schema.columns c
		WHERE c.table_schema = DATABASE()
		ORDER BY c.table_name, c.ordinal_position`)
	if err != nil {
		return nil, err
	}
	return scanColumnRefs(rows, maxAllColumns)
}

// inList devuelve «?,?,?» y los argumentos para una lista IN.
func inList(names []string) (string, []any) {
	args := make([]any, len(names))
	for i, n := range names {
		args[i] = n
	}
	return strings.TrimSuffix(strings.Repeat("?,", len(names)), ","), args
}

func (mysqlDialect) ListColumnsFor(ctx context.Context, db *sql.DB, _ string, tables []string) (map[string][]ColumnInfo, error) {
	out := map[string][]ColumnInfo{}
	if len(tables) == 0 {
		return out, nil
	}
	in, args := inList(tables)
	rows, err := db.QueryContext(ctx, `SELECT table_name, column_name, column_type, is_nullable='YES', COALESCE(NULLIF(column_default,'NULL'),''), column_key='PRI', extra LIKE '%auto_increment%', column_comment
		FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name IN (`+in+`) ORDER BY table_name, ordinal_position`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t string
		var c ColumnInfo
		if err := rows.Scan(&t, &c.Name, &c.Type, &c.Nullable, &c.Default, &c.PrimaryKey, &c.AutoIncrement, &c.Comment); err != nil {
			return nil, err
		}
		out[t] = append(out[t], c)
	}
	return out, rows.Err()
}

func (mysqlDialect) ListForeignKeysFor(ctx context.Context, db *sql.DB, _ string, tables []string) (map[string][]ForeignKeyInfo, error) {
	out := map[string][]ForeignKeyInfo{}
	if len(tables) == 0 {
		return out, nil
	}
	in, args := inList(tables)
	rows, err := db.QueryContext(ctx, `
		SELECT k.table_name, k.constraint_name, k.column_name, k.referenced_table_schema, k.referenced_table_name, k.referenced_column_name,
		       r.update_rule, r.delete_rule
		FROM information_schema.key_column_usage k
		JOIN information_schema.referential_constraints r
		  ON r.constraint_schema = k.constraint_schema AND r.constraint_name = k.constraint_name AND r.table_name = k.table_name
		WHERE k.table_schema = DATABASE() AND k.table_name IN (`+in+`) AND k.referenced_table_name IS NOT NULL
		ORDER BY k.table_name, k.constraint_name, k.ordinal_position`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byTable := map[string][]fkRow{}
	for rows.Next() {
		var t string
		var r fkRow
		if err := rows.Scan(&t, &r.name, &r.column, &r.refSchema, &r.refTable, &r.refColumn, &r.onUpdate, &r.onDelete); err != nil {
			return nil, err
		}
		r.onUpdate, r.onDelete = fkAction(r.onUpdate), fkAction(r.onDelete)
		byTable[t] = append(byTable[t], r)
	}
	for t, rs := range byTable {
		out[t] = groupForeignKeys(rs)
	}
	return out, rows.Err()
}

func (mysqlDialect) ListForeignKeys(ctx context.Context, db *sql.DB, _, table string) ([]ForeignKeyInfo, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT k.constraint_name, k.column_name, k.referenced_table_schema, k.referenced_table_name, k.referenced_column_name,
		       r.update_rule, r.delete_rule
		FROM information_schema.key_column_usage k
		JOIN information_schema.referential_constraints r
		  ON r.constraint_schema = k.constraint_schema AND r.constraint_name = k.constraint_name AND r.table_name = k.table_name
		WHERE k.table_schema = DATABASE() AND k.table_name = ? AND k.referenced_table_name IS NOT NULL
		ORDER BY k.constraint_name, k.ordinal_position`, table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var rs []fkRow
	for rows.Next() {
		var r fkRow
		if err := rows.Scan(&r.name, &r.column, &r.refSchema, &r.refTable, &r.refColumn, &r.onUpdate, &r.onDelete); err != nil {
			return nil, err
		}
		r.onUpdate, r.onDelete = fkAction(r.onUpdate), fkAction(r.onDelete)
		rs = append(rs, r)
	}
	return groupForeignKeys(rs), rows.Err()
}

// TableDDL usa SHOW CREATE: la segunda columna es el SQL (tablas y vistas devuelven distinto número de columnas).
func (d mysqlDialect) TableDDL(ctx context.Context, db *sql.DB, _, table string, isView bool) (string, error) {
	kind := "TABLE"
	if isView {
		kind = "VIEW"
	}
	rows, err := db.QueryContext(ctx, "SHOW CREATE "+kind+" "+d.Quote(table))
	if err != nil {
		return "", err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return "", err
	}
	if !rows.Next() {
		return "", rows.Err()
	}
	vals := make([]sql.RawBytes, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return "", err
	}
	if len(vals) < 2 {
		return "", fmt.Errorf("SHOW CREATE %s devolvió %d columnas", kind, len(vals))
	}
	return string(vals[1]) + ";", nil
}

// TableScript: SHOW CREATE TABLE ya incluye índices y claves foráneas, así que todo va en Create; el script
// desactiva FOREIGN_KEY_CHECKS mientras crea las tablas y carga los datos.
func (d mysqlDialect) TableScript(ctx context.Context, db *sql.DB, _, table string) (TableScript, error) {
	var ts TableScript
	create, err := d.TableDDL(ctx, db, "", table, false)
	if err != nil {
		return ts, err
	}
	ts.Create = create
	ts.Triggers = d.tableTriggers(ctx, db, table)
	// De mejor esfuerzo. "DEFAULT_GENERATED" (valor por defecto con expresión) sí se puede insertar.
	if names, err := queryStrings(ctx, db, `SELECT column_name FROM information_schema.columns
		WHERE table_schema=DATABASE() AND table_name=?
		  AND (extra LIKE '%VIRTUAL%' OR extra LIKE '%STORED%' OR extra LIKE '%PERSISTENT%') ORDER BY ordinal_position`, table); err == nil {
		ts.SkipColumns = names
	}
	return ts, nil
}

var mysqlDefiner = regexp.MustCompile("(?i)\\sDEFINER\\s*=\\s*(`[^`]*`|'[^']*'|[\\w%.$-]+)@(`[^`]*`|'[^']*'|[\\w%.$-]+)")

// tableTriggers devuelve el CREATE TRIGGER de cada trigger de la tabla, sin la cláusula DEFINER: el usuario que
// los creó puede no existir donde se ejecute el script. Es de mejor esfuerzo.
func (d mysqlDialect) tableTriggers(ctx context.Context, db *sql.DB, table string) []string {
	names, err := queryStrings(ctx, db, `SELECT trigger_name FROM information_schema.triggers
		WHERE trigger_schema = DATABASE() AND event_object_table = ? ORDER BY trigger_name`, table)
	if err != nil {
		return nil
	}
	var out []string
	for _, n := range names {
		rows, err := db.QueryContext(ctx, "SHOW CREATE TRIGGER "+d.Quote(n))
		if err != nil {
			continue
		}
		cols, _ := rows.Columns()
		if rows.Next() {
			vals := make([]sql.NullString, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if rows.Scan(ptrs...) == nil {
				for i, c := range cols {
					if strings.HasPrefix(c, "SQL Original Statement") && vals[i].Valid {
						out = append(out, strings.TrimSpace(mysqlDefiner.ReplaceAllString(vals[i].String, "")))
					}
				}
			}
		}
		rows.Close()
	}
	return out
}
