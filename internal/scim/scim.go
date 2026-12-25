// Package scim lets a directory create, change and deactivate people and groups.
//
// It only ever sees the people it manages. An account made with a password is invisible to
// it, so that whoever holds a token cannot take one over.
package scim

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"moneyer/internal/store"

	lib "github.com/elimity-com/scim"
	scimerrors "github.com/elimity-com/scim/errors"
	"github.com/elimity-com/scim/optional"
	"github.com/elimity-com/scim/schema"
	"github.com/scim2/filter-parser/v2"
)

// Handler serves SCIM 2.0 under the prefix, to requests that carry a valid token.
func Handler(db *store.Store, prefix, publicURL string) (http.Handler, error) {
	// Authentik turns the whole description down if an address in it is empty.
	about, bearer := optional.NewString("https://www.rfc-editor.org/rfc/rfc7644"), optional.NewString("https://www.rfc-editor.org/rfc/rfc6750")
	srv, err := lib.NewServer(&lib.ServerArgs{
		ServiceProviderConfig: &lib.ServiceProviderConfig{
			DocumentationURI: about, SupportFiltering: true, SupportPatch: true, MaxResults: 1000,
			AuthenticationSchemes: []lib.AuthenticationScheme{{Type: lib.AuthenticationTypeOauthBearerToken, Name: "Bearer token", Description: "A token made in Moneyer's settings", Primary: true, DocumentationURI: about, SpecURI: bearer}},
		},
		ResourceTypes: []lib.ResourceType{
			{ID: optional.NewString("User"), Name: "User", Endpoint: "/Users", Schema: schema.CoreUserSchema(), Handler: users{db}},
			{ID: optional.NewString("Group"), Name: "Group", Endpoint: "/Groups", Schema: schema.CoreGroupSchema(), Handler: groups{db}},
		},
	}, lib.WithBaseURL(strings.TrimSuffix(publicURL, "/")+prefix))
	if err != nil {
		return nil, err
	}
	schema.SetAllowStringValues(true)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if ok {
			var err error
			ok, err = db.UseToken(r.Context(), strings.TrimSpace(token))
			if err != nil {
				http.Error(w, "the database is not available", http.StatusServiceUnavailable)
				return
			}
		}
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer realm="Moneyer"`)
			w.Header().Set("Content-Type", "application/scim+json")
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:Error"],"status":"401","detail":"a valid token is needed"}`))
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
		http.StripPrefix(prefix, srv).ServeHTTP(w, r)
	}), nil
}

func fail(id string, err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return scimerrors.ScimErrorResourceNotFound(id)
	case errors.Is(err, store.ErrConflict):
		return scimerrors.ScimErrorUniqueness
	}
	return err
}

func meta(created, updated int64) lib.Meta {
	c, u := time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	return lib.Meta{Created: &c, LastModified: &u}
}

func external(id string) optional.String {
	if id == "" {
		return optional.String{}
	}
	return optional.NewString(id)
}

// page filters resources and cuts one page out of them.
func page(all []lib.Resource, p lib.ListRequestParams) lib.Page {
	match := []lib.Resource{}
	for _, r := range all {
		if p.FilterValidator != nil {
			attrs := map[string]any{"id": r.ID, "externalId": r.ExternalID.Value()}
			for k, v := range r.Attributes {
				attrs[k] = v
			}
			if p.FilterValidator.PassesFilter(attrs) != nil {
				continue
			}
		}
		match = append(match, r)
	}
	start := min(max(p.StartIndex-1, 0), len(match))
	end := min(start+max(p.Count, 0), len(match))
	return lib.Page{TotalResults: len(match), Resources: match[start:end]}
}

type users struct{ db *store.Store }

func userResource(u store.User) lib.Resource {
	a := lib.ResourceAttributes{"userName": u.Username, "active": u.Active}
	if u.Name != "" {
		a["displayName"] = u.Name
		a["name"] = map[string]any{"formatted": u.Name}
	}
	if u.Email != "" {
		a["emails"] = []any{map[string]any{"value": u.Email, "type": "work", "primary": true}}
	}
	return lib.Resource{ID: u.ID, ExternalID: external(u.ExternalID), Attributes: a, Meta: meta(u.Created, u.Updated)}
}

func str(v any) string { s, _ := v.(string); return s }

func truth(v any) bool {
	b, ok := v.(bool)
	return b || (!ok && strings.EqualFold(str(v), "true"))
}

// set applies one attribute to a person. Attributes Moneyer has no use for are ignored.
func set(u *store.User, key string, v any) {
	m, _ := v.(map[string]any)
	switch strings.ToLower(key) {
	case "username":
		u.Username = str(v)
	case "externalid":
		u.ExternalID = str(v)
	case "active":
		u.Active = truth(v)
	case "displayname":
		u.Name = str(v)
	case "name":
		if s := str(m["formatted"]); s != "" {
			u.Name = s
		} else if s := strings.TrimSpace(str(m["givenName"]) + " " + str(m["familyName"])); s != "" {
			u.Name = s
		}
	case "name.formatted":
		u.Name = str(v)
	case "emails":
		list, _ := v.([]any)
		u.Email = ""
		for _, e := range list {
			if e, ok := e.(map[string]any); ok && (u.Email == "" || truth(e["primary"])) {
				u.Email = str(e["value"])
			}
		}
	case "emails.value":
		u.Email = str(v)
	}
}

func apply(u *store.User, a map[string]any) {
	set(u, "name", a["name"])
	for k, v := range a {
		if k != "name" {
			set(u, k, v)
		}
	}
}

func (h users) find(ctx context.Context, id string) (store.User, error) {
	u, err := h.db.User(ctx, id)
	if err == nil && (u.Source != "scim" || u.Deprovisioned) {
		err = store.ErrNotFound
	}
	return u, fail(id, err)
}

func (h users) Create(r *http.Request, a lib.ResourceAttributes) (lib.Resource, error) {
	ctx := r.Context()
	u := store.User{Active: true, Source: "scim"}
	apply(&u, a)
	// Someone who was removed and is back gets their collection back, as does someone who
	// signed in through the same provider before the directory was connected.
	old, err := h.db.UserByExternalID(ctx, u.ExternalID)
	if errors.Is(err, store.ErrNotFound) {
		old, err = h.db.SignedInAs(ctx, u.ExternalID)
	}
	if err == nil {
		if old.Source == "scim" && !old.Deprovisioned {
			return lib.Resource{}, scimerrors.ScimErrorUniqueness
		}
		old.Deprovisioned, old.Source, old.Active = false, "scim", true
		apply(&old, a)
		if err := h.db.UpdateUser(ctx, old); err != nil {
			return lib.Resource{}, fail("", err)
		}
		return h.Get(r, old.ID)
	}
	if !errors.Is(err, store.ErrNotFound) {
		return lib.Resource{}, err
	}
	// A name left behind by somebody else who was removed is free to use again.
	if old, err := h.db.UserByName(ctx, u.Username); err == nil && old.Deprovisioned {
		old.Username += "-" + old.ID
		if err := h.db.UpdateUser(ctx, old); err != nil {
			return lib.Resource{}, err
		}
	}
	u, err = h.db.CreateUser(ctx, u)
	return userResource(u), fail("", err)
}

func (h users) Get(r *http.Request, id string) (lib.Resource, error) {
	u, err := h.find(r.Context(), id)
	return userResource(u), err
}

func (h users) GetAll(r *http.Request, p lib.ListRequestParams) (lib.Page, error) {
	all, err := h.db.Users(r.Context())
	if err != nil {
		return lib.Page{}, err
	}
	var list []lib.Resource
	for _, u := range all {
		if u.Source == "scim" && !u.Deprovisioned {
			list = append(list, userResource(u))
		}
	}
	return page(list, p), nil
}

func (h users) save(r *http.Request, u store.User) (lib.Resource, error) {
	if err := h.db.UpdateUser(r.Context(), u); err != nil {
		return lib.Resource{}, fail(u.ID, err)
	}
	return h.Get(r, u.ID)
}

func (h users) Replace(r *http.Request, id string, a lib.ResourceAttributes) (lib.Resource, error) {
	u, err := h.find(r.Context(), id)
	if err != nil {
		return lib.Resource{}, err
	}
	u.Name, u.Email = "", ""
	apply(&u, a)
	return h.save(r, u)
}

func (h users) Delete(r *http.Request, id string) error {
	u, err := h.find(r.Context(), id)
	if err != nil {
		return err
	}
	u.Active, u.Deprovisioned, u.Admin = false, true, false
	return fail(id, h.db.UpdateUser(r.Context(), u))
}

func (h users) Patch(r *http.Request, id string, ops []lib.PatchOperation) (lib.Resource, error) {
	u, err := h.find(r.Context(), id)
	if err != nil {
		return lib.Resource{}, err
	}
	for _, op := range ops {
		if op.Path == nil {
			if m, ok := op.Value.(map[string]any); ok {
				apply(&u, m)
			}
			continue
		}
		key := op.Path.AttributePath.AttributeName
		if sub := subAttribute(op.Path); sub != "" {
			key += "." + sub
		}
		if op.Op == lib.PatchOperationRemove {
			switch strings.ToLower(key) {
			case "username", "active":
				return lib.Resource{}, scimerrors.ScimErrorMutability
			}
			op.Value = nil
		}
		set(&u, key, op.Value)
	}
	return h.save(r, u)
}

func subAttribute(p *filter.Path) string {
	if p.SubAttribute != nil {
		return *p.SubAttribute
	}
	return p.AttributePath.SubAttributeName()
}

type groups struct{ db *store.Store }

func groupResource(g store.Group) lib.Resource {
	members := []any{}
	for _, m := range g.Members {
		if m.Source == "scim" && !m.Deprovisioned {
			members = append(members, map[string]any{"value": m.ID, "display": m.Display()})
		}
	}
	return lib.Resource{ID: g.ID, ExternalID: external(g.ExternalID), Meta: meta(g.Created, g.Updated),
		Attributes: lib.ResourceAttributes{"displayName": g.Name, "members": members}}
}

func memberIDs(v any) []string {
	var out []string
	switch v := v.(type) {
	case []any:
		for _, x := range v {
			out = append(out, memberIDs(x)...)
		}
	case map[string]any:
		out = append(out, str(v["value"]))
	case string:
		out = append(out, v)
	}
	return out
}

func (h groups) save(r *http.Request, g store.Group, members map[string]bool) (lib.Resource, error) {
	var ids []string
	for id, in := range members {
		if in {
			ids = append(ids, id)
		}
	}
	g, err := h.db.SaveGroup(r.Context(), g, ids)
	return groupResource(g), fail(g.ID, err)
}

func (h groups) Create(r *http.Request, a lib.ResourceAttributes) (lib.Resource, error) {
	members := map[string]bool{}
	for _, id := range memberIDs(a["members"]) {
		members[id] = true
	}
	return h.save(r, store.Group{Name: str(a["displayName"]), ExternalID: str(a["externalId"])}, members)
}

func (h groups) Get(r *http.Request, id string) (lib.Resource, error) {
	g, err := h.db.Group(r.Context(), id)
	return groupResource(g), fail(id, err)
}

func (h groups) GetAll(r *http.Request, p lib.ListRequestParams) (lib.Page, error) {
	all, err := h.db.Groups(r.Context())
	if err != nil {
		return lib.Page{}, err
	}
	var list []lib.Resource
	for _, g := range all {
		list = append(list, groupResource(g))
	}
	return page(list, p), nil
}

func (h groups) load(r *http.Request, id string) (store.Group, map[string]bool, error) {
	g, err := h.db.Group(r.Context(), id)
	members := map[string]bool{}
	for _, m := range g.Members {
		members[m.ID] = true
	}
	return g, members, fail(id, err)
}

func (h groups) Replace(r *http.Request, id string, a lib.ResourceAttributes) (lib.Resource, error) {
	g, members, err := h.load(r, id)
	if err != nil {
		return lib.Resource{}, err
	}
	g.Name, g.ExternalID = str(a["displayName"]), str(a["externalId"])
	// Some directories leave members out here and send them separately.
	if v, ok := a["members"]; ok {
		clear(members)
		for _, m := range memberIDs(v) {
			members[m] = true
		}
	}
	return h.save(r, g, members)
}

func (h groups) Delete(r *http.Request, id string) error {
	return fail(id, h.db.DeleteGroup(r.Context(), id))
}

func (h groups) Patch(r *http.Request, id string, ops []lib.PatchOperation) (lib.Resource, error) {
	g, members, err := h.load(r, id)
	if err != nil {
		return lib.Resource{}, err
	}
	for _, op := range ops {
		values := map[string]any{}
		if op.Path == nil {
			values, _ = op.Value.(map[string]any)
		} else {
			values[op.Path.AttributePath.AttributeName] = op.Value
		}
		for key, v := range values {
			switch strings.ToLower(key) {
			case "displayname":
				if s := str(v); s != "" {
					g.Name = s
				}
			case "externalid":
				g.ExternalID = str(v)
			case "members":
				ids := memberIDs(v)
				if op.Path != nil && op.Path.ValueExpression != nil {
					e, ok := op.Path.ValueExpression.(*filter.AttributeExpression)
					if !ok || e.Operator != filter.EQ || e.AttributePath.AttributeName != "value" {
						return lib.Resource{}, scimerrors.ScimErrorInvalidPath
					}
					ids = []string{str(e.CompareValue)}
				} else if op.Op == lib.PatchOperationReplace || (op.Op == lib.PatchOperationRemove && op.Value == nil) {
					clear(members)
				}
				for _, m := range ids {
					members[m] = op.Op != lib.PatchOperationRemove
				}
			}
		}
	}
	return h.save(r, g, members)
}
