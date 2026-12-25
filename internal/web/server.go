// Package web is Moneyer's interface: pages rendered on the server, which work without
// scripts except for the live camera.
package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"moneyer/internal/auth"
	"moneyer/internal/config"
	"moneyer/internal/photo"
	"moneyer/internal/prefs"
	"moneyer/internal/scim"
	"moneyer/internal/settings"
	"moneyer/internal/store"
	assets "moneyer/web"
)

type Server struct {
	cfg       *config.Config
	db        *store.Store
	photos    photo.Dir
	prefs     *prefs.Store
	sso       *auth.SSO
	box       *auth.Box
	pages     map[string]*template.Template
	static    http.Handler
	stamp     string
	perName   auth.Limiter
	perSource auth.Limiter
	jobs      jobs
	setup     string
	secure    bool
	log       *slog.Logger
}

func New(ctx context.Context, cfg *config.Config, db *store.Store, log *slog.Logger) (*Server, error) {
	box, err := auth.OpenBox(cfg.Data)
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, db: db, photos: photo.Open(cfg.Data), prefs: prefs.New(cfg.Data), sso: auth.NewSSO(cfg), box: box, log: log,
		perName:   auth.Limiter{Max: 8, Window: 15 * time.Minute},
		perSource: auth.Limiter{Max: 40, Window: 15 * time.Minute},
		secure:    strings.HasPrefix(cfg.Get("server.url"), "https://")}
	db.Renamed = s.prefs.Rename
	static, err := fs.Sub(assets.Static, "static")
	if err != nil {
		return nil, err
	}
	s.static = http.StripPrefix("/static/", http.FileServerFS(static))
	sum := sha256.New()
	err = fs.WalkDir(static, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(static, p)
		sum.Write(b)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.stamp = hex.EncodeToString(sum.Sum(nil))[:12]
	if err := s.parse(); err != nil {
		return nil, err
	}
	users, err := db.Users(ctx)
	if err != nil {
		return nil, err
	}
	if len(users) == 0 && cfg.Bool("accounts.local") {
		if s.setup, err = setupCode(cfg.Data); err != nil {
			return nil, err
		}
		log.Info("Make the first account", "address", strings.TrimSuffix(cfg.Get("server.url"), "/")+"/setup?code="+s.setup)
	}
	return s, nil
}

// SetupAddress is where the first account is made, or empty once there is one.
func (s *Server) SetupAddress() string {
	if s.setup == "" {
		return ""
	}
	return strings.TrimSuffix(s.cfg.Get("server.url"), "/") + "/setup?code=" + s.setup
}

func setupCode(data string) (string, error) {
	path := filepath.Join(data, "setup-code")
	if b, err := os.ReadFile(path); err == nil && len(b) > 20 {
		return string(b), nil
	}
	code := auth.NewCode()
	return code, settings.WriteFile(path, []byte(code))
}

// req is one request by a signed-in person.
type req struct {
	w     http.ResponseWriter
	r     *http.Request
	user  store.User
	prefs *settings.File
	view  store.Viewer
	// secure is whether people reach Moneyer over HTTPS.
	secure bool
}

func (q *req) ctx() context.Context     { return q.r.Context() }
func (q *req) form(k string) string     { return strings.TrimSpace(q.r.FormValue(k)) }
func (q *req) path(k string) string     { return q.r.PathValue(k) }
func (q *req) redirect(to string) error { http.Redirect(q.w, q.r, to, http.StatusSeeOther); return nil }
func (q *req) home() string             { return "/c/" + q.view.CollectionID }
func (q *req) flash(format string, a ...any) {
	http.SetCookie(q.w, &http.Cookie{Name: "flash", Value: base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, format, a...)), Path: "/", MaxAge: 60, HttpOnly: true, Secure: q.secure, SameSite: http.SameSiteLaxMode})
}

type handler func(*req) error

// problem is a mistake the person can put right, shown as it is.
type problem struct{ error }

func say(format string, a ...any) error { return problem{fmt.Errorf(format, a...)} }

func (s *Server) cookie() string {
	if s.secure {
		return "__Host-moneyer"
	}
	return "moneyer"
}

func (s *Server) setCookie(w http.ResponseWriter, name, value string, age time.Duration) {
	c := &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteLaxMode, MaxAge: int(age.Seconds())}
	if value == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func (s *Server) person(r *http.Request) (store.User, error) {
	c, err := r.Cookie(s.cookie())
	if err != nil {
		return store.User{}, store.ErrNotFound
	}
	return s.db.SessionUser(r.Context(), c.Value)
}

// signedIn runs a page for a signed-in person, and sends anybody else to sign in.
func (s *Server) signedIn(h handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, err := s.person(r)
		if errors.Is(err, store.ErrNotFound) {
			if s.setup != "" {
				http.Redirect(w, r, "/setup", http.StatusSeeOther)
				return
			}
			to := "/sign-in"
			if r.Method == http.MethodGet && r.URL.Path != "/" {
				to += "?next=" + url.QueryEscape(r.URL.RequestURI())
			}
			http.Redirect(w, r, to, http.StatusSeeOther)
			return
		}
		q := &req{w: w, r: r, user: u, prefs: s.prefs.Of(u.Username), secure: s.secure}
		if err == nil {
			err = h(q)
		}
		s.answer(q, err)
	}
}

func (s *Server) answer(q *req, err error) {
	if err == nil {
		return
	}
	var p problem
	var big *http.MaxBytesError
	code, title, text := http.StatusInternalServerError, "Something went wrong", "Nothing was changed. The log has the details."
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, fs.ErrNotExist):
		code, title, text = http.StatusNotFound, "Not found", "It may have been removed, or it may not be shared with you."
	case errors.Is(err, store.ErrDenied):
		code, title, text = http.StatusForbidden, "Not allowed", "You can look at this collection but not change it."
	case errors.As(err, &big):
		code, title, text = http.StatusRequestEntityTooLarge, "Too large", "That upload is larger than the limit in the settings."
	case errors.As(err, &p):
		code, title, text = http.StatusBadRequest, "That did not work", strings.ToUpper(p.Error()[:1])+p.Error()[1:]
	case errors.Is(err, context.Canceled):
		return
	default:
		s.log.Error("request failed", "path", q.r.URL.Path, "error", err)
	}
	if strings.Contains(q.r.Header.Get("Accept"), "application/json") {
		writeJSON(q.w, code, map[string]string{"error": text})
		return
	}
	q.w.WriteHeader(code)
	if err := s.render(q, "message", title, map[string]string{"Text": text}); err != nil {
		s.log.Error("request failed", "path", q.r.URL.Path, "error", err)
	}
}

// in runs a page about the collection in the address.
func (s *Server) in(h handler) http.HandlerFunc {
	return s.signedIn(func(q *req) (err error) {
		if q.view, err = s.db.View(q.ctx(), q.user.ID, q.path("cid")); err != nil {
			return err
		}
		return h(q)
	})
}

// about runs a page about one coin, set or photograph, after finding whose it is.
func (s *Server) about(kind string, h handler) http.HandlerFunc {
	return s.signedIn(func(q *req) error {
		c, err := s.db.CollectionOf(q.ctx(), kind, q.path("id"))
		if err != nil {
			return err
		}
		if q.view, err = s.db.View(q.ctx(), q.user.ID, c); err != nil {
			return err
		}
		return h(q)
	})
}

// change is a page only for people who may change the collection.
func change(h handler) handler {
	return func(q *req) error {
		if !q.view.Edit {
			return store.ErrDenied
		}
		return h(q)
	}
}

func admin(h handler) handler {
	return func(q *req) error {
		if !q.user.Admin {
			return store.ErrNotFound
		}
		return h(q)
	}
}

func (s *Server) source(r *http.Request) string {
	from, _ := netip.ParseAddrPort(r.RemoteAddr)
	ip := from.Addr()
	if s.cfg.Bool("server.trust_proxy") {
		list := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
		if a, err := netip.ParseAddr(strings.TrimSpace(list[len(list)-1])); err == nil {
			ip = a
		}
	}
	// One household or server usually has a whole IPv6 /64 to itself.
	if ip = ip.Unmap().WithZone(""); ip.Is6() {
		if net, err := ip.Prefix(64); err == nil {
			return net.String()
		}
	}
	return ip.String()
}

func (s *Server) Handler() (http.Handler, error) {
	m := http.NewServeMux()
	page := func(pattern string, h http.HandlerFunc) { m.HandleFunc(pattern, h) }

	page("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := s.db.Ping(r.Context()); err != nil {
			http.Error(w, "the database does not answer", http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte("ok"))
	})
	page("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("v") == s.stamp {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		s.static.ServeHTTP(w, r)
	})
	page("GET /theme.css", s.theme)
	page("GET /sign-in", s.signIn)
	page("POST /sign-in", s.signIn)
	page("POST /sign-out", s.signOut)
	page("GET /setup", s.firstAccount)
	page("POST /setup", s.firstAccount)
	page("GET /auth/start", s.ssoStart)
	page("GET /auth/callback", s.ssoFinish)

	page("GET /{$}", s.signedIn(s.start))
	page("POST /collections", s.signedIn(s.newCollection))
	page("GET /c/{cid}", s.in(s.collection))
	page("GET /c/{cid}/statistics", s.in(s.statistics))
	page("GET /c/{cid}/coins/new", s.in(change(s.newCoin)))
	page("POST /c/{cid}/coins/new", s.in(change(s.newCoin)))
	page("GET /c/{cid}/sets/new", s.in(change(s.newSet)))
	page("POST /c/{cid}/sets/new", s.in(change(s.newSet)))
	page("POST /c/{cid}/bulk", s.in(change(s.bulk)))
	page("GET /c/{cid}/bin", s.in(change(s.bin)))
	page("POST /c/{cid}/bin", s.in(change(s.bin)))
	page("GET /c/{cid}/print", s.in(s.print))
	page("GET /c/{cid}/known", s.in(s.known))
	page("GET /c/{cid}/look-up", s.in(change(s.lookUp)))
	page("GET /c/{cid}/identify", s.in(change(s.camera)))
	page("POST /c/{cid}/identify", s.in(change(s.identify)))
	page("GET /c/{cid}/identify/{capture}", s.in(change(s.identified)))
	page("GET /c/{cid}/identify/{capture}/{face}", s.in(change(s.captured)))
	page("GET /c/{cid}/transfer", s.in(s.transfer))
	page("POST /c/{cid}/import", s.in(change(s.upload)))
	page("GET /c/{cid}/import/{job}", s.in(change(s.importJob)))
	page("POST /c/{cid}/import/{job}", s.in(change(s.importJob)))
	page("GET /c/{cid}/export/{kind}", s.in(s.export))
	page("GET /c/{cid}/settings", s.in(s.collectionSettings))
	page("POST /c/{cid}/settings", s.in(s.collectionSettings))
	page("POST /c/{cid}/searches", s.in(s.saveSearch))

	page("GET /coin/{id}", s.about("coin", s.coin))
	page("GET /coin/{id}/edit", s.about("coin", change(s.editCoin)))
	page("POST /coin/{id}/edit", s.about("coin", change(s.editCoin)))
	page("POST /coin/{id}/remove", s.about("coin", change(s.removeCoin)))
	page("POST /coin/{id}/photos", s.about("coin", change(s.addPhotos)))
	page("GET /set/{id}", s.about("set", s.set))
	page("GET /set/{id}/edit", s.about("set", change(s.editSet)))
	page("POST /set/{id}/edit", s.about("set", change(s.editSet)))
	page("POST /set/{id}/remove", s.about("set", change(s.removeSet)))
	page("POST /set/{id}/ungroup", s.about("set", change(s.ungroup)))
	page("POST /set/{id}/photos", s.about("set", change(s.addPhotos)))
	page("GET /photo/{id}", s.about("photo", s.photo))
	page("GET /photo/{id}/view", s.about("photo", s.viewPhoto))
	page("POST /photo/{id}/remove", s.about("photo", change(s.removePhoto)))
	page("GET /picture", s.signedIn(s.catalogPicture))

	page("GET /settings", s.signedIn(func(q *req) error { return q.redirect("/settings/appearance") }))
	page("GET /settings/{tab}", s.signedIn(s.settings))
	page("POST /settings/{tab}", s.signedIn(s.settings))
	page("GET /settings/file/moneyer-settings.toml", s.signedIn(s.settingsFile))
	page("GET /admin/{tab}", s.signedIn(admin(s.administer)))
	page("POST /admin/{tab}", s.signedIn(admin(s.administer)))
	page("/", s.signedIn(func(*req) error { return store.ErrNotFound }))

	directory, err := scim.Handler(s.db, "/scim/v2", s.cfg.Get("server.url"))
	if err != nil {
		return nil, err
	}
	m.Handle("/scim/v2/", directory)
	return s.guard(http.NewCrossOriginProtection().Handler(m)), nil
}

const policy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' blob: data:; media-src 'self' blob:; font-src 'self'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"

func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", policy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(self), microphone=(), geolocation=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if s.secure {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if !strings.HasPrefix(r.URL.Path, "/static/") {
			h.Set("Cache-Control", "private, no-cache")
		}
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				s.log.Error("panic", "path", r.URL.Path, "error", v, "stack", string(debug.Stack()))
				http.Error(w, "Something went wrong", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// Tidy empties bins and clears away files nobody needs. It runs once a day.
func (s *Server) Tidy(ctx context.Context) {
	for {
		before := time.Now().AddDate(0, 0, -s.cfg.Int("limits.bin_days")).Unix()
		err := s.db.Purge(ctx, before)
		if err == nil {
			var used map[string]bool
			if used, err = s.db.PhotoHashes(ctx); err == nil {
				err = s.photos.Clean(used)
			}
		}
		if err != nil {
			s.log.Error("tidying up", "error", err)
		}
		s.clearOld("captures", 24*time.Hour)
		s.clearOld("imports", 48*time.Hour)
		select {
		case <-ctx.Done():
			return
		case <-time.After(24 * time.Hour):
		}
	}
}

func (s *Server) clearOld(dir string, age time.Duration) {
	list, _ := os.ReadDir(filepath.Join(s.cfg.Data, dir))
	for _, e := range list {
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > age {
			os.RemoveAll(filepath.Join(s.cfg.Data, dir, e.Name()))
		}
	}
}

func (s *Server) theme(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	f := settings.Open("", prefs.Schema)
	if u, err := s.person(r); err == nil {
		f = s.prefs.Of(u.Username)
		if r.URL.Query().Has("preview") {
			change := map[string]string{}
			for k, v := range r.URL.Query() {
				if strings.Contains(k, ".") {
					change[k] = v[len(v)-1]
				}
			}
			for k := range r.URL.Query() {
				if auto, ok := strings.CutPrefix(k, "auto."); ok {
					change[auto] = ""
				}
			}
			f = f.With(change)
		}
	}
	css := prefs.Theme(f)
	sum := sha256.Sum256([]byte(css))
	tag := `"` + hex.EncodeToString(sum[:12]) + `"`
	w.Header().Set("ETag", tag)
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Write([]byte(css))
}

type page struct {
	Title    string
	Name     string
	User     store.User
	View     store.Viewer
	Prefs    *settings.File
	Flash    string
	Problem  string
	Stamp    string
	Path     string
	Next     string
	Shortcut map[string]string
	Data     any
}

func (s *Server) render(q *req, name, title string, data any) error {
	p := page{Title: title, Name: name, User: q.user, View: q.view, Prefs: q.prefs, Stamp: s.stamp, Path: q.r.URL.Path, Data: data}
	if q.prefs == nil {
		p.Prefs = settings.Open("", prefs.Schema)
	} else if err := q.prefs.Refresh(); err != nil {
		p.Problem = "Your settings file has a mistake in it. " + strings.ReplaceAll(err.Error(), "\n", "; ")
	}
	if c, err := q.r.Cookie("flash"); err == nil {
		if b, err := base64.RawURLEncoding.DecodeString(c.Value); err == nil {
			p.Flash = string(b)
		}
		s.setCookie(q.w, "flash", "", 0)
	}
	if q.user.ID != "" && q.view.CollectionID == "" {
		// Pages outside a collection still lead back to one.
		if list, err := s.db.Collections(q.ctx(), q.user.ID); err == nil && len(list) > 0 {
			p.Next = list[0].ID
		}
	} else {
		p.Next = q.view.CollectionID
	}
	t := s.pages[name]
	if t == nil {
		return fmt.Errorf("no page called %s", name)
	}
	var b bytes.Buffer
	if err := t.ExecuteTemplate(&b, "base", p); err != nil {
		return err
	}
	q.w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, err := b.WriteTo(q.w)
	return err
}
