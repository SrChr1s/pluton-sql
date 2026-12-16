package driver

import (
	"strconv"
	"strings"
	"testing"

	"github.com/SrChr1s/pluton-sql/internal/config"
	"github.com/jackc/pgx/v5"
	"github.com/microsoft/go-mssqldb/msdsn"
)

var hostilePasswords = []string{
	"simple", `p@ss:w/ord?x=1#%&;'" \`, "con espacios  ", "ñandú😀", "%41%2F", "+plus+", "=a=b=", "[corchetes]", "{llaves}", "a\tb", "x;Password=other", "&sslmode=disable",
}
var hostileUsers = []string{"user", "us@er:x", "dom\\user", "a b", "ñ", "u/v?w#x", "%40"}
var hostileDBs = []string{"app", "my db", "a/b", "x?sslmode=disable", "ñandú", "a#b", "db%20x", "a;b=c"}

func TestChaosDSNRoundTrip(t *testing.T) {
	for _, pw := range hostilePasswords {
		for _, user := range hostileUsers {
			for _, db := range hostileDBs {
				p := config.ConnectionProfile{Host: "db.example.com", Port: 5555, User: user}

				if cfg, err := pgx.ParseConfig(postgres{}.DSN(p, pw, db)); err != nil {
					t.Errorf("BUG postgres no analiza el DSN (user %q pw %q db %q): %v", user, pw, db, err)
				} else if cfg.User != user || cfg.Password != pw || cfg.Database != db || cfg.Host != "db.example.com" || cfg.Port != 5555 {
					t.Errorf("BUG postgres cambia los datos: user %q→%q pw %q→%q db %q→%q host %q port %d", user, cfg.User, pw, cfg.Password, db, cfg.Database, cfg.Host, cfg.Port)
				}

				if cfg := (mysqlDialect{}).config(p, pw, db); false {
				} else if cfg.User != user || cfg.Passwd != pw || cfg.DBName != db || cfg.Addr != "db.example.com:5555" {
					t.Errorf("BUG mysql cambia los datos: user %q→%q pw %q→%q db %q→%q addr %q", user, cfg.User, pw, cfg.Passwd, db, cfg.DBName, cfg.Addr)
				}

				if cfg, err := msdsn.Parse(mssql{}.DSN(p, pw, db)); err != nil {
					t.Errorf("BUG mssql no analiza el DSN (user %q pw %q db %q): %v", user, pw, db, err)
				} else if cfg.User != user || cfg.Password != pw || cfg.Database != db || cfg.Host != "db.example.com" || cfg.Port != 5555 {
					t.Errorf("BUG mssql cambia los datos: user %q→%q pw %q→%q db %q→%q host %q port %d", user, cfg.User, pw, cfg.Password, db, cfg.Database, cfg.Host, cfg.Port)
				}
			}
		}
	}
}

func TestChaosDSNHosts(t *testing.T) {
	for _, host := range []string{"::1", "[::1]", "fe80::1%eth0", "localhost", "127.0.0.1", "db.ejemplo.es", "ñandú.example", " host ", "host:5432"} {
		p := config.ConnectionProfile{Host: host, Port: 5555, User: "u"}
		want := strings.TrimSpace(host)
		if want == "[::1]" {
			want = "::1"
		}
		if want == "host:5432" {
			want = "host"
		}
		if cfg, err := pgx.ParseConfig(postgres{}.DSN(p, "x", "d")); err != nil {
			t.Errorf("BUG postgres host %q: %v", host, err)
		} else if cfg.Host != want {
			t.Errorf("BUG postgres host %q → %q:%d", host, cfg.Host, cfg.Port)
		}
		if cfg := (mysqlDialect{}).config(p, "x", "d"); false {
		} else if h, port := splitHostPort(cfg.Addr); h != want || port != 5555 {
			t.Errorf("BUG mysql host %q → addr %q", host, cfg.Addr)
		}
		if cfg, err := msdsn.Parse(mssql{}.DSN(p, "x", "d")); err != nil {
			t.Errorf("BUG mssql host %q: %v", host, err)
		} else if cfg.Host != want || cfg.Port != 5555 {
			t.Errorf("BUG mssql host %q → %q:%d", host, cfg.Host, cfg.Port)
		}
	}
}

func splitHostPort(a string) (string, int) {
	for i := len(a) - 1; i >= 0; i-- {
		if a[i] == ':' {
			n, _ := strconv.Atoi(a[i+1:])
			h := a[:i]
			if len(h) > 1 && h[0] == '[' {
				h = h[1 : len(h)-1]
			}
			return h, n
		}
	}
	return a, 0
}
