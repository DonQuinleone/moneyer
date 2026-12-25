// Package store holds all of Moneyer's SQL. It runs on SQLite, PostgreSQL and MariaDB.
package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"moneyer/internal/fields"

	"github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
	sqlitedriver "modernc.org/sqlite"
)

func init() {
	// SQLite's own LOWER only knows ASCII, so a search for österreich would miss Österreich.
	sqlitedriver.MustRegisterDeterministicScalarFunction("lower", 1, func(_ *sqlitedriver.FunctionContext, args []driver.Value) (driver.Value, error) {
		if s, ok := args[0].(string); ok {
			return strings.ToLower(s), nil
		}
		return args[0], nil
	})
}

var (
	ErrNotFound = errors.New("not found")
	ErrDenied   = errors.New("not allowed")
	ErrConflict = errors.New("already exists")
)

type dialect int

const (
	sqlite dialect = iota
	postgres
	mariadb
)

type Store struct {
	db *sql.DB
	d  dialect
	// Renamed is called when a person's username has changed.
	Renamed func(from, to string)
}

// Open connects to a database URL: sqlite:/path, postgres://… or mariadb://….
func Open(ctx context.Context, dsn string) (*Store, error) {
	s := &Store{}
	scheme, rest, _ := strings.Cut(dsn, ":")
	var err error
	switch scheme {
	case "sqlite":
		path := strings.TrimPrefix(rest, "//")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		s.db, err = sql.Open("sqlite", (&url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath()}).String()+
			"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_txlock=immediate")
	case "postgres", "postgresql":
		s.d = postgres
		s.db, err = sql.Open("pgx", dsn)
	case "mariadb", "mysql":
		s.d = mariadb
		var cfg *mysql.Config
		if cfg, err = mariaConfig(dsn); err == nil {
			s.db, err = sql.Open("mysql", cfg.FormatDSN())
		}
	default:
		return nil, fmt.Errorf("database %q: use sqlite:, postgres:// or mariadb://", scheme)
	}
	if err != nil {
		return nil, err
	}
	s.db.SetMaxOpenConns(8)
	s.db.SetConnMaxLifetime(30 * time.Minute)
	if err := s.db.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	if err := s.migrate(ctx); err != nil {
		return nil, fmt.Errorf("database schema: %w", err)
	}
	return s, nil
}

func mariaConfig(dsn string) (*mysql.Config, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return nil, errors.New("the MariaDB address is not a valid URL")
	}
	cfg := mysql.NewConfig()
	cfg.User = u.User.Username()
	cfg.Passwd, _ = u.User.Password()
	cfg.Net, cfg.Addr = "tcp", u.Host
	if u.Port() == "" {
		cfg.Addr += ":3306"
	}
	cfg.DBName = strings.TrimPrefix(u.Path, "/")
	cfg.TLSConfig = u.Query().Get("tls")
	cfg.Collation = "utf8mb4_unicode_ci"
	// Rows matched, not rows changed, so that saving without a change is not "not found".
	cfg.ClientFoundRows = true
	return cfg, nil
}

func (s *Store) Close() error                   { return s.db.Close() }
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

type querier interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// q writes ? placeholders the way the database wants them. No query contains a literal ?.
func (s *Store) q(query string) string {
	if s.d != postgres {
		return query
	}
	var b strings.Builder
	n := 0
	for _, r := range query {
		if r == '?' {
			n++
			b.WriteString("$" + strconv.Itoa(n))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (s *Store) exec(ctx context.Context, tx querier, query string, args ...any) (int64, error) {
	r, err := tx.ExecContext(ctx, s.q(query), args...)
	if err != nil {
		if isDuplicate(err) {
			return 0, ErrConflict
		}
		return 0, err
	}
	return r.RowsAffected()
}

func isDuplicate(err error) bool {
	m := err.Error()
	return strings.Contains(m, "UNIQUE constraint") || strings.Contains(m, "SQLSTATE 23505") || strings.Contains(m, "Error 1062")
}

func (s *Store) tx(ctx context.Context, fn func(querier) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func newID() string { return uuid.Must(uuid.NewV7()).String() }
func now() int64    { return time.Now().Unix() }

func columnType(k fields.Kind) string {
	switch k {
	case fields.Int, fields.Money:
		return "{int}"
	case fields.Num:
		return "{num}"
	}
	return "{text}"
}

var migrations = []string{`
CREATE TABLE users (
	id {id} PRIMARY KEY, username {key} NOT NULL UNIQUE, email {text}, name {text},
	password {text}, admin SMALLINT NOT NULL DEFAULT 0, active SMALLINT NOT NULL DEFAULT 1,
	source VARCHAR(10) NOT NULL, external_id {key}, deprovisioned SMALLINT NOT NULL DEFAULT 0,
	created {int} NOT NULL, updated {int} NOT NULL);
CREATE TABLE identities (
	issuer {key} NOT NULL, subject {key} NOT NULL, user_id {id} NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	PRIMARY KEY (issuer, subject));
CREATE TABLE user_groups (
	id {id} PRIMARY KEY, name {key} NOT NULL UNIQUE, external_id {key}, created {int} NOT NULL, updated {int} NOT NULL);
CREATE TABLE group_members (
	group_id {id} NOT NULL REFERENCES user_groups(id) ON DELETE CASCADE,
	user_id {id} NOT NULL REFERENCES users(id) ON DELETE CASCADE, PRIMARY KEY (group_id, user_id));
CREATE TABLE sessions (
	id {id2} PRIMARY KEY, user_id {id} NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	created {int} NOT NULL, expires {int} NOT NULL, agent {text});
CREATE TABLE scim_tokens (
	id {id} PRIMARY KEY, name {text}, hash {id2} NOT NULL UNIQUE, created {int} NOT NULL, used {int});
CREATE TABLE secrets (
	user_id {id} NOT NULL REFERENCES users(id) ON DELETE CASCADE, name VARCHAR(30) NOT NULL, value {text} NOT NULL,
	PRIMARY KEY (user_id, name));
CREATE TABLE usage_counts (
	user_id {id} NOT NULL REFERENCES users(id) ON DELETE CASCADE, service VARCHAR(30) NOT NULL, month CHAR(7) NOT NULL,
	calls {int} NOT NULL, PRIMARY KEY (user_id, service, month));
CREATE TABLE collections (
	id {id} PRIMARY KEY, owner_id {id} NOT NULL REFERENCES users(id) ON DELETE CASCADE, name {text} NOT NULL,
	created {int} NOT NULL);
CREATE TABLE shares (
	id {id} PRIMARY KEY, collection_id {id} NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
	user_id {id} REFERENCES users(id) ON DELETE CASCADE, group_id {id} REFERENCES user_groups(id) ON DELETE CASCADE,
	can_edit SMALLINT NOT NULL DEFAULT 0, show_private SMALLINT NOT NULL DEFAULT 0);
CREATE TABLE coin_sets (
	id {id} PRIMARY KEY, collection_id {id} NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
	source_key {key}, deleted {int}, created {int} NOT NULL, updated {int} NOT NULL);
CREATE TABLE coins (
	id {id} PRIMARY KEY, collection_id {id} NOT NULL REFERENCES collections(id) ON DELETE CASCADE,
	set_id {id} REFERENCES coin_sets(id) ON DELETE SET NULL, set_position INTEGER NOT NULL DEFAULT 0,
	source_key {key}, deleted {int}, created {int} NOT NULL, updated {int} NOT NULL);
CREATE INDEX coins_collection ON coins (collection_id, deleted);
CREATE INDEX coins_set ON coins (set_id);
CREATE INDEX sets_collection ON coin_sets (collection_id, deleted);
CREATE TABLE tags (
	coin_id {id} NOT NULL REFERENCES coins(id) ON DELETE CASCADE, tag {key} NOT NULL, PRIMARY KEY (coin_id, tag));
CREATE TABLE trades (
	id {id} PRIMARY KEY, coin_id {id} REFERENCES coins(id) ON DELETE CASCADE,
	set_id {id} REFERENCES coin_sets(id) ON DELETE CASCADE, position INTEGER NOT NULL,
	action VARCHAR(10) NOT NULL, traded {text}, quantity {int}, price {int}, total {int}, shipping {int},
	currency CHAR(3), party {text}, place {text}, lot {text}, grade {text}, url {text}, note {text});
CREATE INDEX trades_coin ON trades (coin_id);
CREATE INDEX trades_set ON trades (set_id);
CREATE TABLE photos (
	id {id} PRIMARY KEY, coin_id {id} REFERENCES coins(id) ON DELETE CASCADE,
	set_id {id} REFERENCES coin_sets(id) ON DELETE CASCADE, kind VARCHAR(12) NOT NULL, position INTEGER NOT NULL,
	hash CHAR(64) NOT NULL, mime VARCHAR(20) NOT NULL, width INTEGER NOT NULL, height INTEGER NOT NULL,
	caption {text}, author {text}, licence {text}, source {text});
CREATE INDEX photos_coin ON photos (coin_id);
CREATE INDEX photos_set ON photos (set_id);
`}

func (s *Store) ddl(q string) string {
	r := map[dialect][]string{
		sqlite:   {"{id2}", "TEXT", "{id}", "TEXT", "{key}", "TEXT", "{text}", "TEXT", "{int}", "INTEGER", "{num}", "REAL"},
		postgres: {"{id2}", "VARCHAR(64)", "{id}", "VARCHAR(36)", "{key}", "VARCHAR(190)", "{text}", "TEXT", "{int}", "BIGINT", "{num}", "DOUBLE PRECISION"},
		// Names and IDs must match exactly, as in the other two; text may ignore case.
		mariadb: {"{id2}", "VARCHAR(64) COLLATE utf8mb4_nopad_bin", "{id}", "VARCHAR(36)", "{key}", "VARCHAR(190) COLLATE utf8mb4_nopad_bin", "{text}", "TEXT", "{int}", "BIGINT", "{num}", "DOUBLE"},
	}[s.d]
	return strings.NewReplacer(r...).Replace(q)
}

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
		return err
	}
	var v int
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_version`).Scan(&v); err != nil {
		return err
	}
	if v > len(migrations) {
		return fmt.Errorf("version %d was made by a newer Moneyer", v)
	}
	for ; v < len(migrations); v++ {
		err := s.tx(ctx, func(tx querier) error {
			for _, stmt := range strings.Split(migrations[v], ";\n") {
				if strings.TrimSpace(stmt) == "" {
					continue
				}
				stmt = s.ddl(stmt)
				if s.d == mariadb && strings.Contains(stmt, "CREATE TABLE") {
					stmt += " DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci"
				}
				if _, err := tx.ExecContext(ctx, stmt); err != nil {
					return fmt.Errorf("%w in %s", err, stmt)
				}
			}
			_, err := s.exec(ctx, tx, `INSERT INTO schema_version (version) VALUES (?)`, v+1)
			return err
		})
		if err != nil {
			return err
		}
	}
	return s.syncFields(ctx)
}

// syncFields adds a column for every field in the registry that the tables lack.
func (s *Store) syncFields(ctx context.Context) error {
	for table, list := range map[string][]fields.Field{"coins": fields.All, "coin_sets": fields.ForSet()} {
		rows, err := s.db.QueryContext(ctx, `SELECT * FROM `+table+` WHERE 1 = 0`)
		if err != nil {
			return err
		}
		have, err := rows.Columns()
		rows.Close()
		if err != nil {
			return err
		}
		exists := map[string]bool{}
		for _, c := range have {
			exists[c] = true
		}
		var add []string
		for _, f := range list {
			if !exists[f.Key] {
				add = append(add, "ADD COLUMN "+f.Key+" "+s.ddl(columnType(f.Kind)))
			}
		}
		if len(add) == 0 {
			continue
		}
		if s.d == sqlite {
			for _, a := range add {
				if _, err := s.db.ExecContext(ctx, "ALTER TABLE "+table+" "+a); err != nil {
					return err
				}
			}
		} else if _, err := s.db.ExecContext(ctx, "ALTER TABLE "+table+" "+strings.Join(add, ", ")); err != nil {
			return err
		}
	}
	cols := []string{"c.id", "c.collection_id", "c.set_id", "c.set_position", "c.source_key", "c.created", "c.updated",
		"CASE WHEN c.deleted IS NULL THEN s.deleted ELSE c.deleted END AS deleted", "s.title AS set_title"}
	for _, f := range fields.All {
		if f.Shared {
			cols = append(cols, fmt.Sprintf("COALESCE(c.%s, s.%s) AS %s", f.Key, f.Key, f.Key), "c."+f.Key+" AS own_"+f.Key)
		} else {
			cols = append(cols, "c."+f.Key)
		}
	}
	if _, err := s.db.ExecContext(ctx, `DROP VIEW IF EXISTS coin_view`); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `CREATE VIEW coin_view AS SELECT `+strings.Join(cols, ", ")+
		` FROM coins c LEFT JOIN coin_sets s ON s.id = c.set_id`)
	return err
}
