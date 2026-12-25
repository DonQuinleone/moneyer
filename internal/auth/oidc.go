package auth

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"moneyer/internal/config"
	"moneyer/internal/store"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

var (
	ErrRefused = errors.New("this account may not sign in")
	ErrNoUser  = errors.New("there is no account for you here yet")
)

// SSO signs people in with an OpenID Connect provider.
type SSO struct {
	cfg      *config.Config
	mu       sync.Mutex
	issuer   string
	provider *oidc.Provider
}

func NewSSO(cfg *config.Config) *SSO { return &SSO{cfg: cfg} }

func (s *SSO) Enabled() bool {
	return s.cfg.Get("oidc.issuer") != "" && s.cfg.Get("oidc.client_id") != ""
}

// connect finds the provider the first time it is needed, so that Moneyer starts without it.
func (s *SSO) connect(ctx context.Context) (*oidc.Provider, *oauth2.Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	issuer := s.cfg.Get("oidc.issuer")
	if s.provider == nil || s.issuer != issuer {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		p, err := oidc.NewProvider(ctx, issuer)
		if err != nil {
			return nil, nil, fmt.Errorf("single sign-on provider: %w", err)
		}
		s.provider, s.issuer = p, issuer
	}
	return s.provider, &oauth2.Config{
		ClientID: s.cfg.Get("oidc.client_id"), ClientSecret: s.cfg.Get("oidc.client_secret"),
		Endpoint: s.provider.Endpoint(), Scopes: strings.Fields(s.cfg.Get("oidc.scopes")),
		RedirectURL: strings.TrimSuffix(s.cfg.Get("server.url"), "/") + "/auth/callback",
	}, nil
}

// Attempt is one sign-in under way, kept sealed in the browser until the provider answers.
type Attempt struct {
	State, Nonce, Verifier, Next string
	// Link is the signed-in person who is connecting single sign-on to their account.
	Link    string
	Expires int64
}

func (s *SSO) Start(ctx context.Context, next, link string) (Attempt, string, error) {
	_, conf, err := s.connect(ctx)
	if err != nil {
		return Attempt{}, "", err
	}
	a := Attempt{State: rand.Text(), Nonce: rand.Text(), Verifier: oauth2.GenerateVerifier(), Next: next, Link: link, Expires: time.Now().Add(10 * time.Minute).Unix()}
	return a, conf.AuthCodeURL(a.State, oidc.Nonce(a.Nonce), oauth2.S256ChallengeOption(a.Verifier)), nil
}

// Claims is what the provider says about a person.
type Claims struct {
	Issuer, Subject, Email, Username, Name string
	EmailVerified                          bool
	Groups                                 []string
}

func (s *SSO) Finish(ctx context.Context, a Attempt, state, code string) (Claims, error) {
	if a.State == "" || state != a.State || time.Now().Unix() > a.Expires {
		return Claims{}, errors.New("the sign-in took too long or was started somewhere else")
	}
	p, conf, err := s.connect(ctx)
	if err != nil {
		return Claims{}, err
	}
	tok, err := conf.Exchange(ctx, code, oauth2.VerifierOption(a.Verifier))
	if err != nil {
		return Claims{}, fmt.Errorf("single sign-on: %w", err)
	}
	raw, _ := tok.Extra("id_token").(string)
	id, err := p.Verifier(&oidc.Config{ClientID: conf.ClientID}).Verify(ctx, raw)
	if err != nil {
		return Claims{}, fmt.Errorf("single sign-on: %w", err)
	}
	if id.Nonce != a.Nonce {
		return Claims{}, errors.New("single sign-on: the answer belongs to another sign-in")
	}
	all := map[string]any{}
	if err := id.Claims(&all); err != nil {
		return Claims{}, err
	}
	group := s.cfg.Get("oidc.groups_claim")
	if all["email"] == nil || all[group] == nil {
		if info, err := p.UserInfo(ctx, conf.TokenSource(ctx, tok)); err == nil && info.Subject == id.Subject {
			more := map[string]any{}
			if info.Claims(&more) == nil {
				for k, v := range more {
					if all[k] == nil {
						all[k] = v
					}
				}
			}
		}
	}
	str := func(k string) string { v, _ := all[k].(string); return v }
	verified, _ := all["email_verified"].(bool)
	c := Claims{Issuer: id.Issuer, Subject: id.Subject, Email: str("email"), EmailVerified: verified, Username: str("preferred_username"), Name: str("name")}
	list, _ := all[group].([]any)
	for _, g := range list {
		if g, ok := g.(string); ok {
			c.Groups = append(c.Groups, g)
		}
	}
	return c, nil
}

// SignIn finds or creates the account for these claims. An account made with a password is
// never matched by name or e-mail: its owner connects single sign-on while signed in.
func (s *SSO) SignIn(ctx context.Context, db *store.Store, c Claims) (store.User, error) {
	if g := s.cfg.Get("oidc.required_group"); g != "" && !slices.Contains(c.Groups, g) {
		return store.User{}, ErrRefused
	}
	u, err := db.UserByIdentity(ctx, c.Issuer, c.Subject)
	if errors.Is(err, store.ErrNotFound) {
		u, err = db.UserByExternalID(ctx, c.Subject)
		if errors.Is(err, store.ErrNotFound) && c.EmailVerified {
			u, err = db.ProvisionedByEmail(ctx, c.Email)
		}
		if err == nil {
			// One provisioned account belongs to one person at the provider.
			if taken, err := db.HasIdentity(ctx, u.ID, c.Issuer); err != nil || taken {
				return store.User{}, errors.Join(ErrRefused, err)
			}
			err = db.LinkIdentity(ctx, u.ID, c.Issuer, c.Subject)
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		if !s.cfg.Bool("oidc.create") {
			return store.User{}, ErrNoUser
		}
		u, err = create(ctx, db, c)
	}
	if err != nil {
		return store.User{}, err
	}
	if !u.Active {
		return store.User{}, ErrRefused
	}
	was := u
	if u.Source == "oidc" {
		u.Email, u.Name = c.Email, c.Name
	}
	if g := s.cfg.Get("oidc.admin_group"); g != "" && u.Source != "local" {
		u.Admin = slices.Contains(c.Groups, g)
	}
	if u != was {
		err = db.UpdateUser(ctx, u)
	}
	return u, err
}

func create(ctx context.Context, db *store.Store, c Claims) (store.User, error) {
	base := c.Username
	if base == "" {
		base, _, _ = strings.Cut(c.Email, "@")
	}
	if base == "" {
		base = "collector"
	}
	name := base
	for n := 2; ; n++ {
		u, err := db.CreateUser(ctx, store.User{Username: name, Email: c.Email, Name: c.Name, Active: true, Source: "oidc"})
		if errors.Is(err, store.ErrConflict) && n < 100 {
			name = fmt.Sprintf("%s-%d", base, n)
			continue
		}
		if err != nil {
			return u, err
		}
		return u, db.LinkIdentity(ctx, u.ID, c.Issuer, c.Subject)
	}
}

func (a Attempt) String() string { b, _ := json.Marshal(a); return string(b) }

func ParseAttempt(s string) (a Attempt, err error) { err = json.Unmarshal([]byte(s), &a); return }
