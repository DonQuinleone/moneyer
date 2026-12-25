package auth

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"moneyer/internal/config"
	"moneyer/internal/store"
)

const issuer = "https://auth.example.com/"

func TestSignIn(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	set := func(kv ...string) {
		t.Helper()
		m := map[string]string{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		if err := cfg.Set(m); err != nil {
			t.Fatal(err)
		}
	}
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	add := func(u store.User) store.User {
		t.Helper()
		u, err := db.CreateUser(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	s := NewSSO(cfg)
	try := func(c Claims, want error) store.User {
		t.Helper()
		c.Issuer = issuer
		u, err := s.SignIn(ctx, db, c)
		if !errors.Is(err, want) || (want == nil && err != nil) {
			t.Fatalf("%s: got %v, want %v", c.Subject, err, want)
		}
		return u
	}

	alex := add(store.User{Username: "alex", Email: "alex@example.com", Active: true, Admin: true, Source: "local"})
	mallory := try(Claims{Subject: "1", Username: "alex", Email: "alex@example.com", EmailVerified: true}, nil)
	if mallory.ID == alex.ID || mallory.Admin {
		t.Fatalf("a provider took over a local account: %+v", mallory)
	}

	set("oidc.required_group", "coins", "oidc.admin_group", "coin-admins")
	try(Claims{Subject: "2", Username: "eve"}, ErrRefused)
	try(Claims{Subject: "2", Username: "eve", Groups: []string{"coins "}}, ErrRefused)
	if u := try(Claims{Subject: "3", Username: "ada", Groups: []string{"coins", "coin-admins"}}, nil); !u.Admin {
		t.Error("ada should be an administrator")
	}
	ada := try(Claims{Subject: "3", Username: "ada", Groups: []string{"coins"}}, nil)
	if ada.Admin {
		t.Error("ada left the administrators group")
	}
	ada.Active = false
	if err := db.UpdateUser(ctx, ada); err != nil {
		t.Fatal(err)
	}
	try(Claims{Subject: "3", Username: "ada", Groups: []string{"coins"}}, ErrRefused)

	in := []string{"coins"}
	ben := add(store.User{Username: "ben", Email: "ben@example.com", ExternalID: "4", Active: true, Source: "scim"})
	if u := try(Claims{Subject: "4", Username: "other", Groups: in}, nil); u.ID != ben.ID {
		t.Error("the directory's account should match on its ID")
	}
	cat := add(store.User{Username: "cat", Email: "cat@example.com", ExternalID: "other-kind-of-id", Active: true, Source: "scim"})
	if u := try(Claims{Subject: "5", Username: "impostor", Email: "cat@example.com", Groups: in}, nil); u.ID == cat.ID {
		t.Error("an e-mail address nobody has checked matched an account")
	}
	if u := try(Claims{Subject: "6", Username: "cat", Email: "cat@example.com", EmailVerified: true, Groups: in}, nil); u.ID != cat.ID {
		t.Error("a checked e-mail address should match the directory's account")
	}
	try(Claims{Subject: "7", Username: "second", Email: "cat@example.com", EmailVerified: true, Groups: in}, ErrRefused)

	set("oidc.create", "false")
	try(Claims{Subject: "8", Username: "new", Groups: in}, ErrNoUser)
}
