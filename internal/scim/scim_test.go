package scim

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"moneyer/internal/store"
)

func TestDirectory(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, "sqlite:"+filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h, err := Handler(db, "/scim/v2", "https://coins.example.com")
	if err != nil {
		t.Fatal(err)
	}
	token, _ := db.CreateToken(ctx, "test")
	call := func(want int, method, path, body string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(method, "/scim/v2"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/scim+json")
		req.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		b := res.Body.Bytes()
		if res.Code != want {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, res.Code, want, b)
		}
		out := map[string]any{}
		json.Unmarshal(b, &out)
		return out
	}
	person := func(name, ext string) string {
		return `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"` + name + `","externalId":"` + ext + `","active":true,
			"displayName":"Sam Example","name":{"formatted":"Sam Example"},"emails":[{"value":"sam@example.com","type":"other","primary":true}]}`
	}

	good := token
	token = "wrong"
	call(401, "GET", "/Users", "")
	token = good

	local, _ := db.CreateUser(ctx, store.User{Username: "admin", Source: "local", Admin: true, Active: true})
	call(404, "GET", "/Users/"+local.ID, "")
	call(404, "DELETE", "/Users/"+local.ID, "")
	call(409, "POST", "/Users", person("admin", "x-1"))
	if n := call(200, "GET", "/Users?filter="+url.QueryEscape(`userName eq "admin"`), "")["totalResults"]; n != 0.0 {
		t.Errorf("a password account is visible to the directory: %v", n)
	}

	id := call(201, "POST", "/Users", person("Sam", "ext-1"))["id"].(string)
	call(409, "POST", "/Users", person("sam", "ext-1"))
	call(409, "POST", "/Users", person("sam", "ext-2"))
	for _, q := range []string{`userName eq "SAM"`, `externalId eq "ext-1"`, `emails[value eq "sam@example.com"]`} {
		if n := call(200, "GET", "/Users?filter="+url.QueryEscape(q), "")["totalResults"]; n != 1.0 {
			t.Errorf("%s finds %v", q, n)
		}
	}
	collections, _ := db.Collections(ctx, id)
	session, _ := db.StartSession(ctx, id, "", 1e12)

	for _, off := range []string{
		`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","path":"active","value":false}]}`,
		`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Replace","value":{"active":"False"}}]}`,
	} {
		call(200, "PUT", "/Users/"+id, person("sam", "ext-1"))
		if u := call(200, "PATCH", "/Users/"+id, off); u["active"] != false {
			t.Errorf("still active after %s", off)
		}
		if _, err := db.SessionUser(ctx, session); err == nil {
			t.Error("a deactivated person is still signed in")
		}
	}

	g := call(201, "POST", "/Groups", `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"displayName":"Friends","externalId":"g-1","members":[{"value":"`+id+`"}]}`)
	gid := g["id"].(string)
	members := func(want int) {
		t.Helper()
		if m, _ := call(200, "GET", "/Groups/"+gid, "")["members"].([]any); len(m) != want {
			t.Errorf("%d members, want %d", len(m), want)
		}
	}
	members(1)
	patch := func(op string) string {
		return `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[` + op + `]}`
	}
	call(200, "PATCH", "/Groups/"+gid, patch(`{"op":"remove","path":"members[value eq \"`+id+`\"]"}`))
	members(0)
	call(200, "PATCH", "/Groups/"+gid, patch(`{"op":"add","path":"members","value":[{"value":"`+id+`"}]}`))
	members(1)
	call(200, "PUT", "/Groups/"+gid, `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"displayName":"Good friends","externalId":"g-1"}`)
	members(1)
	call(200, "PATCH", "/Groups/"+gid, patch(`{"op":"remove","path":"members","value":[{"value":"`+id+`"}]}`))
	members(0)

	call(204, "DELETE", "/Users/"+id, "")
	call(404, "GET", "/Users/"+id, "")
	if u, _ := db.User(ctx, id); u.Active || !u.Deprovisioned {
		t.Errorf("a removed person is %+v", u)
	}
	other := call(201, "POST", "/Users", person("sam", "ext-9"))["id"].(string)
	if other == id {
		t.Error("a new person was given a removed person's account")
	}
	if back := call(201, "POST", "/Users", person("sam-old", "ext-1"))["id"].(string); back != id {
		t.Error("a returning person did not get their account back")
	}
	if now, _ := db.Collections(ctx, id); len(now) != 1 || now[0].ID != collections[0].ID {
		t.Error("a returning person lost their collection")
	}
	call(204, "DELETE", "/Groups/"+gid, "")
	call(200, "GET", "/ServiceProviderConfig", "")
	call(200, "GET", "/Schemas", "")
}
