package web

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"moneyer/internal/auth"
	"moneyer/internal/config"
	"moneyer/internal/prefs"
	"moneyer/internal/settings"
	"moneyer/internal/store"
)

type tab struct {
	Key, Label string
	Groups     []string
}

var settingTabs = []tab{
	{"appearance", "Appearance", []string{"appearance", "light", "dark"}},
	{"coins", "Coins", []string{"coins"}},
	{"collection", "Collection", []string{"collection"}},
	{"form", "Adding coins", []string{"form"}},
	{"camera", "Camera", []string{"camera"}},
	{"keyboard", "Keyboard", []string{"keyboard"}},
	{"services", "Numista and Claude", nil},
	{"account", "Account", nil},
	{"backup", "Backup and CSS", []string{"advanced"}},
}

var adminTabs = []tab{
	{"users", "People", nil}, {"groups", "Groups", nil}, {"directory", "Directory", nil},
	{"server", "Server", []string{"server", "accounts", "limits"}}, {"sign-on", "Single sign-on", []string{"oidc"}}, {"keys", "Numista and Claude", []string{"numista", "claude"}},
}

type settingForm struct {
	settings.Setting
	Value   string
	Chosen  []string
	Default string
	Fixed   bool
	Error   string
	// Shown is the colour in use where none has been chosen.
	Shown string
}

type groupSettings struct {
	settings.Group
	Forms []settingForm
}

func gather(schema settings.Schema, keys []string, get func(string) string, fixed func(string) bool, typed, wrong map[string]string) []groupSettings {
	var out []groupSettings
	for _, k := range keys {
		for _, g := range schema {
			if g.Key != k {
				continue
			}
			x := groupSettings{Group: g}
			for _, st := range g.Settings {
				f := settingForm{Setting: st, Value: get(st.Key), Default: st.Default, Fixed: fixed(st.Key), Error: wrong[st.Key]}
				if f.Error != "" {
					f.Value = typed[st.Key]
				}
				if st.Kind == settings.List && f.Value != "" {
					f.Chosen = strings.Split(f.Value, ",")
				}
				x.Forms = append(x.Forms, f)
			}
			out = append(out, x)
		}
	}
	return out
}

// readSettings takes what a settings form holds. Unticked boxes are not sent, so the form
// names every setting it has.
func readSettings(r *http.Request, schema settings.Schema) (values, wrong map[string]string) {
	values, wrong = map[string]string{}, map[string]string{}
	for _, key := range r.PostForm["setting"] {
		st, ok := schema.Find(key)
		if !ok {
			continue
		}
		v := strings.TrimSpace(r.PostForm.Get(key))
		switch st.Kind {
		case settings.Bool:
			v = map[bool]string{true: "true", false: "false"}[v != ""]
		case settings.List:
			v = strings.Join(r.PostForm[key], ",")
		case settings.Colour:
			if r.PostForm.Get("auto."+key) != "" {
				v = ""
			}
		}
		if err := st.Valid(v); err != nil {
			wrong[key] = strings.TrimSuffix(sentence(err), ".")
		}
		values[key] = v
	}
	return
}

func findTab(list []tab, key string) (tab, bool) {
	i := slices.IndexFunc(list, func(t tab) bool { return t.Key == key })
	if i < 0 {
		return tab{}, false
	}
	return list[i], true
}

func (s *Server) settings(q *req) error {
	t, ok := findTab(settingTabs, q.path("tab"))
	if !ok {
		return store.ErrNotFound
	}
	var typed, wrong map[string]string
	if q.r.Method == "POST" {
		q.r.Body = http.MaxBytesReader(q.w, q.r.Body, 2<<20)
		if err := q.r.ParseMultipartForm(1 << 20); err != nil && !errors.Is(err, http.ErrNotMultipart) {
			return err
		}
		done, err := "Saved", error(nil)
		switch q.form("action") {
		case "save":
			typed, wrong = readSettings(q.r, prefs.Schema)
			if len(wrong) == 0 {
				err = q.prefs.Set(typed)
			}
		case "reset":
			change := map[string]string{}
			for _, g := range prefs.Schema {
				if slices.Contains(t.Groups, g.Key) {
					for _, st := range g.Settings {
						change[st.Key] = ""
					}
				}
			}
			done, err = "Back to how it came", q.prefs.Set(change)
		case "restore":
			f, _, ferr := q.r.FormFile("file")
			if ferr != nil {
				return say("choose a settings file first")
			}
			defer f.Close()
			b, rerr := io.ReadAll(f)
			if rerr != nil {
				return rerr
			}
			if err := q.prefs.Replace(b); err != nil {
				return problem{err}
			}
			done = "Settings restored"
		default:
			if done, err = s.changeAccount(q); err != nil {
				return err
			}
		}
		if err != nil {
			return problem{err}
		}
		if len(wrong) == 0 {
			q.flash("%s", done)
			return q.redirect("/settings/" + t.Key)
		}
		q.w.WriteHeader(http.StatusUnprocessableEntity)
	}
	d := map[string]any{"Tabs": settingTabs, "Tab": t, "Groups": gather(prefs.Schema, t.Groups, q.prefs.Get, func(string) bool { return false }, typed, wrong), "Wrong": len(wrong)}
	switch t.Key {
	case "appearance":
		for _, g := range d["Groups"].([]groupSettings) {
			for i, f := range g.Forms {
				if group, name, _ := strings.Cut(f.Key, "."); f.Kind == settings.Colour {
					g.Forms[i].Shown = prefs.PaletteFor(q.prefs, group == "dark", false).Colour(name)
				}
			}
		}
		var checks []map[string]any
		for _, dark := range []bool{false, true} {
			checks = append(checks, map[string]any{"Dark": dark, "Checks": prefs.PaletteFor(q.prefs, dark, false).Checks(), "Palette": prefs.PaletteFor(q.prefs, dark, false)})
		}
		d["Checks"] = checks
	case "account":
		d["SSO"], d["SSOName"] = s.sso.Enabled(), s.cfg.Get("oidc.name")
		linked, err := s.db.HasIdentity(q.ctx(), q.user.ID, s.cfg.Get("oidc.issuer"))
		if err != nil {
			return err
		}
		d["Link"] = s.box.Seal("link", q.user.ID)
		d["Linked"], d["Local"] = linked, q.user.Source == "local"
	case "services":
		var list []map[string]any
		for _, k := range []string{"numista", "claude"} {
			own, err := s.db.Secret(q.ctx(), q.user.ID, k)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			calls, err := s.db.Calls(q.ctx(), q.user.ID, k)
			if err != nil {
				return err
			}
			list = append(list, map[string]any{"Key": k, "Name": map[string]string{"numista": "Numista", "claude": "Claude"}[k], "Own": own != "", "Everyone": s.cfg.Get(k+".key") != "", "Calls": calls})
		}
		d["Services"] = list
	}
	return s.render(q, "settings", t.Label, d)
}

func (s *Server) changeAccount(q *req) (string, error) {
	switch q.form("action") {
	case "name":
		if q.user.Source != "local" {
			return "", store.ErrDenied
		}
		u := q.user
		u.Name, u.Email = q.form("name"), q.form("email")
		return "Saved", s.db.UpdateUser(q.ctx(), u)
	case "password":
		if q.user.Source != "local" {
			return "", store.ErrDenied
		}
		u := q.user
		if !s.perName.Try("change " + u.ID) {
			return "", say("too many attempts: wait 15 minutes, then try again")
		}
		if !auth.VerifyPassword(u.Password, q.r.PostFormValue("old")) {
			return "", say("the old password is not right")
		}
		s.perName.Clear("change " + u.ID)
		if q.r.PostFormValue("password") != q.r.PostFormValue("again") {
			return "", say("the two new passwords are not the same")
		}
		if err := auth.CheckPassword(q.r.PostFormValue("password")); err != nil {
			return "", problem{err}
		}
		u.Password = auth.HashPassword(q.r.PostFormValue("password"))
		if err := s.db.UpdateUser(q.ctx(), u); err != nil {
			return "", err
		}
		return "Password changed. You are signed out everywhere else", s.elsewhere(q)
	case "elsewhere":
		return "Signed out everywhere else", s.elsewhere(q)
	case "key":
		service, key := q.form("service"), q.form("key")
		if service != "numista" && service != "claude" {
			return "", store.ErrNotFound
		}
		if q.form("remove") != "" {
			return "Key removed", s.db.SetSecret(q.ctx(), q.user.ID, service, "")
		}
		if key == "" {
			return "", say("paste a key first")
		}
		return "Key saved", s.db.SetSecret(q.ctx(), q.user.ID, service, s.box.Seal(service+":"+q.user.ID, key))
	}
	return "", store.ErrNotFound
}

func (s *Server) elsewhere(q *req) error {
	c, err := q.r.Cookie(s.cookie())
	if err != nil {
		return err
	}
	return s.db.EndOtherSessions(q.ctx(), q.user.ID, c.Value)
}

func (s *Server) settingsFile(q *req) error {
	b, err := q.prefs.Export()
	if err != nil {
		return err
	}
	q.w.Header().Set("Content-Type", "application/toml")
	q.w.Header().Set("Content-Disposition", `attachment; filename="moneyer-settings.toml"`)
	_, err = q.w.Write(b)
	return err
}

func (s *Server) administer(q *req) error {
	t, ok := findTab(adminTabs, q.path("tab"))
	if !ok {
		return store.ErrNotFound
	}
	var typed, wrong map[string]string
	d := map[string]any{"Tabs": adminTabs, "Tab": t, "URL": strings.TrimSuffix(s.cfg.Get("server.url"), "/")}
	if q.r.Method == "POST" {
		if err := q.r.ParseForm(); err != nil {
			return say("the form could not be read")
		}
		done := "Saved"
		switch q.form("action") {
		case "save":
			if typed, wrong = readSettings(q.r, config.Schema); len(wrong) == 0 {
				restart := false
				for k, v := range typed {
					st, _ := config.Schema.Find(k)
					restart = restart || st.Restart && !s.cfg.Fixed(k) && v != s.cfg.Get(k) && (st.Kind != settings.Secret || v != "")
				}
				if err := s.cfg.Set(typed); err != nil {
					return problem{err}
				}
				if restart {
					done = "Saved. Restart Moneyer to use the new server settings"
				}
			}
		case "token":
			if q.form("name") == "" {
				return say("give the token a name")
			}
			token, err := s.db.CreateToken(q.ctx(), q.form("name"))
			if err != nil {
				return err
			}
			d["Token"] = token
		case "drop-token":
			if err := s.db.DeleteToken(q.ctx(), q.form("id")); err != nil {
				return err
			}
			done = "Token deleted"
		case "group":
			members := q.r.PostForm["member"]
			g := store.Group{ID: q.form("id"), Name: q.form("name")}
			if g.Name == "" {
				return say("give the group a name")
			}
			if g.ID != "" {
				old, err := s.db.Group(q.ctx(), g.ID)
				if err != nil {
					return err
				}
				if old.ExternalID != "" {
					return say("the directory manages this group")
				}
			}
			if _, err := s.db.SaveGroup(q.ctx(), g, members); err != nil {
				if errors.Is(err, store.ErrConflict) {
					return say("there is already a group with that name")
				}
				return err
			}
		case "drop-group":
			if err := s.db.DeleteGroup(q.ctx(), q.form("id")); err != nil {
				return err
			}
			done = "Group deleted"
		default:
			var err error
			if done, err = s.changeUser(q); err != nil {
				return err
			}
		}
		if len(wrong) == 0 && d["Token"] == nil {
			q.flash("%s", done)
			return q.redirect("/admin/" + t.Key)
		}
		if len(wrong) > 0 {
			q.w.WriteHeader(http.StatusUnprocessableEntity)
		}
	}
	var err error
	switch t.Key {
	case "users":
		d["Users"], err = s.db.Users(q.ctx())
	case "groups":
		if d["Groups"], err = s.db.Groups(q.ctx()); err == nil {
			d["Users"], err = s.db.Users(q.ctx())
		}
	case "directory":
		d["Tokens"], err = s.db.Tokens(q.ctx())
	default:
		get := func(k string) string {
			if st, _ := config.Schema.Find(k); st.Kind == settings.Secret && s.cfg.Get(k) != "" {
				return "saved"
			}
			return s.cfg.Get(k)
		}
		d["Schema"] = gather(config.Schema, t.Groups, get, s.cfg.Fixed, typed, wrong)
		if p := s.cfg.Problem(); p != nil {
			d["Problem"] = p.Error()
		}
	}
	if err != nil {
		return err
	}
	return s.render(q, "admin", t.Label, d)
}

func (s *Server) changeUser(q *req) (string, error) {
	if q.form("action") == "add-user" {
		if err := auth.CheckPassword(q.r.PostFormValue("password")); err != nil {
			return "", problem{err}
		}
		u, err := s.db.CreateUser(q.ctx(), store.User{Username: q.form("username"), Name: q.form("name"), Email: q.form("email"), Password: auth.HashPassword(q.r.PostFormValue("password")), Admin: q.form("admin") != "", Active: true, Source: "local"})
		if errors.Is(err, store.ErrConflict) {
			return "", say("there is already somebody with that username")
		}
		if err != nil {
			return "", problem{err}
		}
		return "Added " + u.Display(), nil
	}
	u, err := s.db.User(q.ctx(), q.form("id"))
	if err != nil {
		return "", err
	}
	self := u.ID == q.user.ID
	switch q.form("action") {
	case "user":
		if self && (q.form("admin") == "" || q.form("active") == "") {
			return "", say("another administrator has to do that to your own account")
		}
		u.Admin = q.form("admin") != ""
		if u.Source == "local" {
			u.Name, u.Email = q.form("name"), q.form("email")
		}
		if u.Source != "scim" {
			u.Active = q.form("active") != ""
		}
		return "Saved " + u.Display(), s.db.UpdateUser(q.ctx(), u)
	case "reset-password":
		if u.Source != "local" {
			return "", store.ErrDenied
		}
		if err := auth.CheckPassword(q.r.PostFormValue("password")); err != nil {
			return "", problem{err}
		}
		u.Password = auth.HashPassword(q.r.PostFormValue("password"))
		if err := s.db.UpdateUser(q.ctx(), u); err != nil {
			return "", err
		}
		return "New password for " + u.Display(), s.db.EndOtherSessions(q.ctx(), u.ID, "")
	case "hand-over":
		if self {
			return "", say("another administrator has to do that to your own account")
		}
		u.Source, u.Password = "scim", ""
		return "The directory manages " + u.Display() + " now", s.db.UpdateUser(q.ctx(), u)
	case "delete-user":
		if self {
			return "", say("another administrator has to do that to your own account")
		}
		if q.form("confirm") != u.Username {
			return "", say("type the username exactly to delete the account")
		}
		if err := s.db.DeleteUser(q.ctx(), u.ID); err != nil {
			return "", err
		}
		s.prefs.Remove(u.Username)
		return "Deleted " + u.Display(), nil
	}
	return "", store.ErrNotFound
}
