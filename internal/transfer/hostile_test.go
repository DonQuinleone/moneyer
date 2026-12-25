package transfer

import (
	"archive/zip"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostileFiles(t *testing.T) {
	dir := t.TempDir()
	bomb := func(name, text string) string {
		p := filepath.Join(dir, name)
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		z := zip.NewWriter(f)
		w, _ := z.Create("collection.json")
		w.Write([]byte(text))
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for name, text := range map[string]string{
		"empty coins": `{"moneyer":1,"coins":[` + strings.Repeat("{},", 3_000_000) + `{}]}`,
		"long text":   `{"moneyer":1,"collection":"` + strings.Repeat("a", maxText) + `"}`,
	} {
		if _, err := Open(bomb(name, text)); !errors.Is(err, ErrBig) {
			t.Errorf("%s: %v", name, err)
		}
	}

	path := filepath.Join(dir, "computed.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE photos (id INTEGER PRIMARY KEY, title TEXT, image BLOB);
		CREATE TABLE coins (id INTEGER PRIMARY KEY, title TEXT, native_year TEXT, obverseimg INTEGER, note TEXT AS (hex(zeroblob(30000000))));
		INSERT INTO coins (title) VALUES ('a'), ('b')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if src, err := Open(path); !errors.Is(err, ErrFormat) {
		t.Errorf("computed column: %v %v", src, err)
	}
}
