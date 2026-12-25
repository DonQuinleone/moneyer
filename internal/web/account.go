package web

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"crypto/subtle"

	"moneyer/internal/auth"
	"moneyer/internal/store"
)

// next is where to go after signing in: only ever a page of this site.
func next(v string) string {
	u, err := url.Parse(v)
	if err != nil || u.IsAbs() || u.Host != "" || !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") || strings.Contains(v, `\`) {
		return "/"
	}
	return v
}

func (s *Server) begin(w http.ResponseWriter, r *http.Request, u store.User) error {
	life := time.Duration(s.cfg.Int("accounts.session_days")) * 24 * time.Hour
	token, err := s.db.StartSession(r.Context(), u.ID, r.UserAgent(), life)
	if err == nil {
		s.setCookie(w, s.cookie(), token, life)
	}
	return err
}

type signInPage struct {
	Local, SSO           bool
	SSOName, Next, Error string
	Username             string
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request) {
	q := &req{w: w, r: r}
	p := signInPage{Local: s.cfg.Bool("accounts.local"), SSO: s.sso.Enabled(), SSOName: s.cfg.Get("oidc.name"), Next: next(r.FormValue("next")), Username: r.PostFormValue("username")}
	if _, err := s.person(r); err == nil && r.Method == http.MethodGet {
		http.Redirect(w, r, p.Next, http.StatusSeeOther)
		return
	}
	if r.Method == http.MethodPost {
		if !p.Local {
			s.answer(q, store.ErrNotFound)
			return
		}
		source := s.source(r)
		// Counted by name and place, so that a stranger cannot lock somebody else out.
		name := store.CanonicalName(p.Username)
		attempt := name + " " + source
		if !s.perSource.Try(source) || !s.perName.Try(attempt) {
			w.WriteHeader(http.StatusTooManyRequests)
			p.Error = "Too many attempts. Wait 15 minutes, then try again."
		} else {
			u, err := s.db.UserByName(r.Context(), name)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				s.answer(q, err)
				return
			}
			if ok := auth.VerifyPassword(u.Password, r.PostFormValue("password")); ok && u.Active {
				s.perName.Clear(attempt)
				s.perSource.Undo(source)
				if err := s.begin(w, r, u); err != nil {
					s.answer(q, err)
					return
				}
				http.Redirect(w, r, p.Next, http.StatusSeeOther)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			p.Error = "That username and password do not match an account."
		}
	}
	s.answer(q, s.render(q, "sign-in", "Sign in", p))
}

func (s *Server) signOut(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(s.cookie()); err == nil {
		s.db.EndSession(r.Context(), c.Value)
	}
	s.setCookie(w, s.cookie(), "", 0)
	http.Redirect(w, r, "/sign-in", http.StatusSeeOther)
}

func (s *Server) firstAccount(w http.ResponseWriter, r *http.Request) {
	q := &req{w: w, r: r}
	if users, err := s.db.Users(r.Context()); s.setup == "" || err != nil || len(users) > 0 {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	code := r.FormValue("code")
	p := map[string]string{"Code": code, "Username": r.PostFormValue("username"), "Name": r.PostFormValue("name")}
	if subtle.ConstantTimeCompare([]byte(code), []byte(s.setup)) != 1 {
		w.WriteHeader(http.StatusForbidden)
		s.answer(q, s.render(q, "message", "Set up Moneyer", map[string]string{"Text": "Open the setup address that Moneyer wrote to its log when it started."}))
		return
	}
	if r.Method == http.MethodPost {
		err := auth.CheckPassword(r.PostFormValue("password"))
		if err == nil && r.PostFormValue("password") != r.PostFormValue("again") {
			err = errors.New("the two passwords are not the same")
		}
		var u store.User
		if err == nil {
			u, err = s.db.CreateUser(r.Context(), store.User{Username: p["Username"], Name: strings.TrimSpace(p["Name"]), Password: auth.HashPassword(r.PostFormValue("password")), Admin: true, Active: true, Source: "local"})
		}
		if err == nil {
			s.setup = ""
			os.Remove(filepath.Join(s.cfg.Data, "setup-code"))
			if err = s.begin(w, r, u); err == nil {
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
		}
		w.WriteHeader(http.StatusBadRequest)
		p["Error"] = sentence(err)
	}
	s.answer(q, s.render(q, "setup", "Set up Moneyer", p))
}

func sentence(err error) string {
	m := err.Error()
	return strings.ToUpper(m[:1]) + m[1:] + "."
}

const ssoCookie = "moneyer-sso"

func (s *Server) ssoStart(w http.ResponseWriter, r *http.Request) {
	q := &req{w: w, r: r}
	if !s.sso.Enabled() {
		s.answer(q, store.ErrNotFound)
		return
	}
	link := ""
	if sealed := r.FormValue("link"); sealed != "" {
		u, err := s.person(r)
		if want, ok := s.box.Open("link", sealed); err != nil || !ok || want != u.ID {
			http.Redirect(w, r, "/sign-in", http.StatusSeeOther)
			return
		}
		link = u.ID
	}
	a, address, err := s.sso.Start(r.Context(), next(r.FormValue("next")), link)
	if err != nil {
		s.log.Error("single sign-on", "error", err)
		s.answer(q, say("the sign-in provider cannot be reached"))
		return
	}
	s.setCookie(w, ssoCookie, s.box.Seal("sso", a.String()), 10*time.Minute)
	http.Redirect(w, r, address, http.StatusSeeOther)
}

func (s *Server) ssoFinish(w http.ResponseWriter, r *http.Request) {
	q := &req{w: w, r: r}
	refuse := func(code int, text string) {
		w.WriteHeader(code)
		s.answer(q, s.render(q, "message", "You are not signed in", map[string]string{"Text": text, "Retry": "/sign-in"}))
	}
	c, err := r.Cookie(ssoCookie)
	s.setCookie(w, ssoCookie, "", 0)
	if err != nil {
		refuse(http.StatusBadRequest, "The sign-in took too long, or was started in another window.")
		return
	}
	plain, ok := s.box.Open("sso", c.Value)
	a, err := auth.ParseAttempt(plain)
	if !ok || err != nil {
		refuse(http.StatusBadRequest, "The sign-in took too long, or was started in another window.")
		return
	}
	if e := r.FormValue("error"); e != "" {
		s.log.Warn("single sign-on refused", "error", e)
		refuse(http.StatusForbidden, "The sign-in provider refused.")
		return
	}
	claims, err := s.sso.Finish(r.Context(), a, r.FormValue("state"), r.FormValue("code"))
	if err != nil {
		s.log.Error("single sign-on", "error", err)
		refuse(http.StatusBadGateway, "The sign-in provider's answer could not be used.")
		return
	}
	if a.Link != "" {
		u, err := s.person(r)
		if err != nil || u.ID != a.Link {
			refuse(http.StatusForbidden, "Sign in with your password first, then connect single sign-on.")
			return
		}
		q.user = u
		if err := s.db.LinkIdentity(r.Context(), u.ID, claims.Issuer, claims.Subject); err != nil {
			if errors.Is(err, store.ErrConflict) {
				err = say("that single sign-on account is already connected to somebody")
			}
			s.answer(q, err)
			return
		}
		q.flash("Single sign-on is connected")
		http.Redirect(w, r, "/settings/account", http.StatusSeeOther)
		return
	}
	u, err := s.sso.SignIn(r.Context(), s.db, claims)
	switch {
	case errors.Is(err, auth.ErrRefused):
		s.log.Warn("single sign-on refused", "subject", claims.Subject)
		refuse(http.StatusForbidden, "Your account may not use Moneyer. Ask whoever runs it.")
		return
	case errors.Is(err, auth.ErrNoUser):
		refuse(http.StatusForbidden, "There is no account for you here yet. Ask whoever runs it.")
		return
	case err != nil:
		s.answer(q, err)
		return
	}
	if err := s.begin(w, r, u); err != nil {
		s.answer(q, err)
		return
	}
	http.Redirect(w, r, a.Next, http.StatusSeeOther)
}
