package web

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"moneyer/internal/config"
	"moneyer/internal/store"
)

type site struct {
	t *testing.T
	s *Server
	h http.Handler
}

type visitor struct {
	site
	cookies map[string]string
}

func open(t *testing.T) site {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(t.Context(), "sqlite:"+filepath.Join(dir, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(t.Context(), cfg, db, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	h, err := s.Handler()
	if err != nil {
		t.Fatal(err)
	}
	return site{t, s, h}
}

func (v *visitor) do(r *http.Request) *httptest.ResponseRecorder {
	v.t.Helper()
	for k, x := range v.cookies {
		r.AddCookie(&http.Cookie{Name: k, Value: x})
	}
	w := httptest.NewRecorder()
	v.h.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.MaxAge < 0 {
			delete(v.cookies, c.Name)
		} else {
			v.cookies[c.Name] = c.Value
		}
	}
	return w
}

func (v *visitor) get(path string, want int) string {
	v.t.Helper()
	w := v.do(httptest.NewRequest("GET", path, nil))
	if w.Code != want {
		v.t.Fatalf("GET %s gave %d, not %d: %s", path, w.Code, want, strings.Join(strings.Fields(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(w.Body.String(), " ")), " "))
	}
	return w.Body.String()
}

// post sends a form and returns where it leads.
func (v *visitor) post(path string, want int, form url.Values, files ...string) string {
	v.t.Helper()
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	for k, list := range form {
		for _, x := range list {
			m.WriteField(k, x)
		}
	}
	for i, f := range files {
		p, _ := m.CreateFormFile(f, f+".png")
		png.Encode(p, image.NewGray(image.Rect(0, 0, 40+i, 40)))
	}
	m.Close()
	r := httptest.NewRequest("POST", path, &b)
	r.Header.Set("Content-Type", m.FormDataContentType())
	if files == nil {
		r = httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	w := v.do(r)
	if w.Code != want {
		v.t.Fatalf("POST %s gave %d, not %d: %s", path, w.Code, want, strings.Join(strings.Fields(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(w.Body.String(), " ")), " "))
	}
	return w.Header().Get("Location")
}

const password = "correct horse battery"

func (s site) first() *visitor {
	s.t.Helper()
	v := &visitor{s, map[string]string{}}
	v.get("/setup?code=wrong", 403)
	v.post("/setup", 303, url.Values{"code": {s.s.setup}, "username": {"alex"}, "name": {"Alex Example"}, "password": {password}, "again": {password}})
	return v
}

func (s site) person(name string) *visitor {
	s.t.Helper()
	v := &visitor{s, map[string]string{}}
	v.post("/sign-in", 303, url.Values{"username": {name}, "password": {password}})
	return v
}

func (v *visitor) collection() string {
	return v.do(httptest.NewRequest("GET", "/", nil)).Header().Get("Location")
}

var maundy = url.Values{"kind": {"Maundy set"}, "year": {"1671"}, "country": {"England"}, "ruler": {"Charles II"}, "material": {"Silver"}, "storage": {"Secret drawer"}, "piece": {"0", "1", "2"},
	"p0.title": {"Fourpence"}, "p0.value": {"4"}, "p0.unit": {"Pence"}, "p0.status": {"owned"}, "p0.obverse_legend": {"CAROLVS"}, "p0.country": {"England"}, "p1.title": {"Threepence"}, "p1.value": {"3"}, "p1.unit": {"Pence"}, "p1.status": {"missing"},
	"trade_action": {"buy"}, "trade_date": {"2025-03-03"}, "trade_price": {"325"}, "trade_currency": {"GBP"}, "trade_party": {"Example Coins"}}

func TestPages(t *testing.T) {
	s := open(t)
	v := s.first()
	c := v.collection()
	v.get(c, 200)
	coin := v.post(c+"/coins/new", 303, url.Values{"title": {"<b>Écu</b>"}, "country": {"France"}, "value": {"1"}, "unit": {"Écu"}, "year": {"1784"}, "status": {"owned"}, "tags": {"Silver, Big"}, "url": {"javascript:alert(1)"}, "value_vf": {"£1,250.50"},
		"trade_action": {"buy"}, "trade_price": {"100"}, "trade_currency": {"EUR"}}, "photo_obverse", "photo_reverse", "photo_other", "photo_other")
	page := v.get(coin, 200)
	for _, want := range []string{"&lt;b&gt;Écu", "£1,250.50", "€100.00", `alt="Reverse"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the coin's page lacks %q", want)
		}
	}
	if strings.Contains(page, `href="javascript`) {
		t.Error("a script address became a link")
	}
	if n := strings.Count(page, "<figure>"); n != 4 {
		t.Errorf("%d photographs", n)
	}
	set := v.post(c+"/sets/new", 303, maundy)
	page = v.get(set, 200)
	for _, want := range []string{"Maundy set 1671", "1 of 2", "Still to find:", "Charles II", "£325.00", "Example Coins"} {
		if !strings.Contains(page, want) {
			t.Errorf("the set's page lacks %q", want)
		}
	}
	x, err := s.s.db.Set(t.Context(), v.viewer(c), strings.TrimPrefix(set, "/set/"))
	if err != nil || x.Pieces[0].Own["country"] != "" || x.Pieces[0].V("country") != "England" || x.Pieces[0].Own["obverse_legend"] != "CAROLVS" {
		t.Errorf("the first piece is %+v, %v", x.Pieces[0], err)
	}
	v.post(set+"/edit", 422, url.Values{"year": {"soon"}, "piece": {"0"}, "p0.id": {x.Pieces[0].ID}})
	v.post(set+"/edit", 303, url.Values{"title": {"Maundy"}, "piece": {"0", "1"}, "p0.id": {x.Pieces[1].ID}, "p0.status": {"owned"}, "p1.id": {x.Pieces[0].ID}, "p1.weight": {"1.9"}})
	if y, err := s.s.db.Set(t.Context(), v.viewer(c), x.ID); err != nil || y.Name() != "Maundy" || y.Have() != 2 || y.Pieces[0].Name() != "Threepence" || y.Pieces[1].Own["weight"] != "1.9" || y.Pieces[1].Own["obverse_legend"] != "CAROLVS" {
		t.Errorf("the set became %+v, %v", y, err)
	}
	photo := regexp.MustCompile(`/photo/[^/"?]+/view`).FindString(v.get(coin, 200))
	for _, p := range []string{c + "?view=table&q=charles", c + "?country=England&tag=Big&from=1600&to=1800&sets=in&photos=without&sort=year&order=up", c + "?q=nothing+at+all", c + "/statistics", c + "/transfer", c + "/print", c + "/print?labels=1", c + "/bin", c + "/settings",
		c + "/identify", c + "/look-up", c + "/coins/new?like=" + strings.TrimPrefix(coin, "/coin/"), c + "/coins/new?set=" + x.ID, c + "/sets/new?from=set:" + x.ID, c + "/sets/new?from=euro", c + "/sets/new?from=empty",
		c + "/known?field=country&q=fr", c + "/export/csv", c + "/export/backup", c + "/export/opennumismat", coin + "/edit", set + "/edit", photo, strings.TrimSuffix(photo, "/view") + "?size=240", "/theme.css", "/theme.css?preview=1&appearance.text_size=200", "/healthz",
		"/settings/file/moneyer-settings.toml", "/static/app.css"} {
		v.get(p, 200)
	}
	for _, x := range settingTabs {
		v.get("/settings/"+x.Key, 200)
	}
	for _, x := range adminTabs {
		v.get("/admin/"+x.Key, 200)
	}
	if !strings.Contains(v.get("/theme.css?preview=1&appearance.text_size=200", 200), "font-size:200%") {
		t.Error("the preview does not change the text size")
	}
	v.post(c+"/coins/new", 422, url.Values{"title": {"Écu"}, "country": {"France"}, "value": {"1"}, "unit": {"Écu"}, "year": {"1784"}})
	v.post(c+"/coins/new", 422, url.Values{"title": {"x"}, "year": {"never"}})
	v.post("/settings/appearance", 422, url.Values{"action": {"save"}, "setting": {"appearance.text_size"}, "appearance.text_size": {"9"}})
	v.post("/settings/appearance", 303, url.Values{"action": {"save"}, "setting": {"appearance.text_size", "appearance.underline"}, "appearance.text_size": {"150"}, "appearance.underline": {"true"}})
	if !strings.Contains(v.get("/theme.css", 200), "font-size:150%") {
		t.Error("the text size was not saved")
	}
	v.post(coin+"/remove", 303, nil)
	v.get(c+"/bin", 200)
	v.post(c+"/bin", 303, url.Values{"coin": {strings.TrimPrefix(coin, "/coin/")}})
	v.get(coin, 200)
}

func (v *visitor) viewer(c string) store.Viewer {
	v.t.Helper()
	u, err := v.s.db.SessionUser(v.t.Context(), v.cookies["moneyer"])
	if err != nil {
		v.t.Fatal(err)
	}
	x, err := v.s.db.View(v.t.Context(), u.ID, strings.TrimPrefix(c, "/c/"))
	if err != nil {
		v.t.Fatal(err)
	}
	return x
}

// price is the whole number, as a random ID can hold the same digits.
var price = regexp.MustCompile(`\b325\b`)

func TestWhoMayDoWhat(t *testing.T) {
	s := open(t)
	v := s.first()
	c := v.collection()
	for _, name := range []string{"sam", "kim"} {
		v.post("/admin/users", 303, url.Values{"action": {"add-user"}, "username": {name}, "password": {password}})
	}
	set := v.post(c+"/sets/new", 303, maundy)
	coin := v.post(c+"/coins/new", 303, url.Values{"title": {"Sovereign"}, "storage": {"Secret drawer"}}, "photo_obverse")
	photo := strings.TrimSuffix(regexp.MustCompile(`/photo/[^/"?]+/view`).FindString(v.get(coin, 200)), "/view")

	if !price.MatchString(v.get(set, 200)) {
		t.Fatal("the owner should see the price")
	}
	sam := s.person("sam")
	for _, p := range []string{c, coin, set, photo, photo + "/view", c + "/export/csv", c + "/statistics", c + "/known?field=storage&q=s", "/admin/users", "/admin/server"} {
		sam.get(p, 404)
	}
	sam.post(coin+"/edit", 404, url.Values{"title": {"Mine"}})
	sam.post("/admin/users", 404, url.Values{"action": {"add-user"}, "username": {"eve"}, "password": {password}})

	u, _ := s.s.db.UserByName(t.Context(), "sam")
	v.post(c+"/settings", 303, url.Values{"action": {"share"}, "with": {"user:" + u.ID}, "level": {"view"}})
	sam.get(photo, 200)
	for _, p := range []string{c, c + "?view=table", c + "?storage=Secret+drawer", coin, set, c + "/statistics", c + "/export/csv", c + "/print"} {
		if page := sam.get(p, 200); strings.Contains(strings.ReplaceAll(page, "storage=Secret", ""), "Secret drawer") || price.MatchString(page) {
			t.Errorf("%s shows what is private", p)
		}
	}
	sam.get(c+"/known?field=storage&q=s", 404)
	for _, p := range []string{coin + "/edit", c + "/coins/new", c + "/bin", c + "/identify", set + "/edit"} {
		sam.get(p, 403)
	}
	for _, p := range []string{coin + "/edit", coin + "/remove", coin + "/photos", set + "/remove", set + "/ungroup", photo + "/remove", c + "/bulk", c + "/coins/new"} {
		sam.post(p, 403, url.Values{"title": {"Mine"}})
	}
	sam.post(c+"/settings", 200, url.Values{"action": {"delete"}, "confirm": {"My collection"}})
	v.get(coin, 200)

	// Somebody who may change the collection still cannot reach into another one.
	v.post(c+"/settings", 303, url.Values{"action": {"share"}, "with": {"user:" + u.ID}, "level": {"edit"}})
	sam.post(coin+"/edit", 303, url.Values{"title": {"Half sovereign"}})
	if x, _ := s.s.db.Coin(t.Context(), v.viewer(c), strings.TrimPrefix(coin, "/coin/")); x.V("title") != "Half sovereign" || x.V("storage") != "Secret drawer" {
		t.Errorf("after a change by somebody else the coin is %v", x.Values)
	}
	own := sam.collection()
	list, _ := s.s.db.Collections(t.Context(), u.ID)
	for _, x := range list {
		if x.OwnerID == u.ID {
			own = "/c/" + x.ID
		}
	}
	kim := s.person("kim")
	kim.get(coin, 404)
	sam.post(own+"/coins/new", 404, url.Values{"title": {"x"}, "set": {strings.TrimPrefix(set, "/set/")}})
	sam.get(own+"/coins/new?like="+strings.TrimPrefix(coin, "/coin/"), 404)

	// Nobody who may not sign in keeps a session.
	v.post("/admin/users", 303, url.Values{"action": {"user"}, "id": {u.ID}})
	if to := sam.do(httptest.NewRequest("GET", coin, nil)).Header().Get("Location"); !strings.HasPrefix(to, "/sign-in") {
		t.Errorf("a deactivated person was sent to %q", to)
	}
	sam.post("/sign-in", 401, url.Values{"username": {"sam"}, "password": {password}})
	me, _ := s.s.db.UserByName(t.Context(), "alex")
	v.post("/admin/users", 400, url.Values{"action": {"user"}, "id": {me.ID}, "active": {"1"}})
}

func TestSignIn(t *testing.T) {
	s := open(t)
	v := s.first()
	v.get("/setup", 303)
	for in, want := range map[string]string{"/coin/1": "/coin/1", "//evil.example": "/", "https://evil.example": "/", `/\evil.example`: "/", "javascript:x": "/"} {
		x := &visitor{s, map[string]string{}}
		if to := x.post("/sign-in", 303, url.Values{"username": {"ALEX"}, "password": {password}, "next": {in}}); to != want {
			t.Errorf("after signing in, %q led to %q", in, to)
		}
	}
	r := httptest.NewRequest("POST", "/sign-out", nil)
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	if w := v.do(r); w.Code != 403 {
		t.Errorf("a form on another site gave %d", w.Code)
	}
	x := &visitor{s, map[string]string{}}
	for i := 0; i < 8; i++ {
		x.post("/sign-in", 401, url.Values{"username": {"alex"}, "password": {fmt.Sprint("wrong", i)}})
	}
	x.post("/sign-in", 429, url.Values{"username": {"alex"}, "password": {password}})
	v.post("/sign-out", 303, nil)
	v.get("/settings/account", 303)
}

func TestImport(t *testing.T) {
	s := open(t)
	v := s.first()
	c := v.collection()
	send := func(name, body string, want int) string {
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		p, _ := m.CreateFormFile("file", name)
		p.Write([]byte(body))
		m.Close()
		r := httptest.NewRequest("POST", c+"/import", &b)
		r.Header.Set("Content-Type", m.FormDataContentType())
		w := v.do(r)
		if w.Code != want {
			t.Fatalf("importing %s gave %d", name, w.Code)
		}
		return w.Header().Get("Location")
	}
	send("x.db", "SQLite format 3\x00", 400)
	send("x.jpg", "\xff\xd8\x00", 400)
	var b strings.Builder
	b.WriteString("Country,Value,Unit,Year,Tags\n")
	for i, u := range []string{"Fourpence", "Threepence", "Twopence", "Penny"} {
		fmt.Fprintf(&b, "England,%d,%s,1671,Maundy\n", 4-i, u)
	}
	job := send("coins.csv", b.String(), 303)
	if page := v.get(job, 200); !strings.Contains(page, "Maundy (4 pieces)") {
		t.Error("the set is not suggested")
	}
	v.post(job, 303, url.Values{"group": {"0"}})
	for i := 0; i < 100 && strings.Contains(v.get(job, 200), "data-job"); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if page := v.get(job, 200); !strings.Contains(page, "Added 4 coins, 1 set") {
		t.Error("the import did not finish")
	}
}
