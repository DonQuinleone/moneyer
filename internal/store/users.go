package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

type User struct {
	ID, Username, Email, Name, Password string
	Admin, Active, Deprovisioned        bool
	Source, ExternalID                  string
	Created, Updated                    int64
}

// Display is the name shown for a person.
func (u User) Display() string {
	if u.Name != "" {
		return u.Name
	}
	return u.Username
}

const userCols = `id, username, email, name, password, admin, active, deprovisioned, source, external_id, created, updated`

func scanUser(r interface{ Scan(...any) error }) (User, error) {
	var u User
	var email, name, pw, ext sql.NullString
	var admin, active, dep int
	err := r.Scan(&u.ID, &u.Username, &email, &name, &pw, &admin, &active, &dep, &u.Source, &ext, &u.Created, &u.Updated)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	u.Email, u.Name, u.Password, u.ExternalID = email.String, name.String, pw.String, ext.String
	u.Admin, u.Active, u.Deprovisioned = admin == 1, active == 1, dep == 1
	return u, err
}

func null(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}

// CanonicalName is the one spelling of a username; names differ by more than case.
func CanonicalName(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// CreateUser adds a person and their first collection.
func (s *Store) CreateUser(ctx context.Context, u User) (User, error) {
	u.ID, u.Created, u.Updated, u.Username = newID(), now(), now(), CanonicalName(u.Username)
	if u.Username == "" || len(u.Username) > 190 {
		return u, errors.New("a username is needed")
	}
	return u, s.tx(ctx, func(tx querier) error {
		if _, err := s.exec(ctx, tx, `INSERT INTO users (`+userCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
			u.ID, u.Username, null(u.Email), null(u.Name), null(u.Password), bit(u.Admin), bit(u.Active), bit(u.Deprovisioned),
			u.Source, null(u.ExternalID), u.Created, u.Updated); err != nil {
			return err
		}
		_, err := s.exec(ctx, tx, `INSERT INTO collections (id, owner_id, name, created) VALUES (?,?,?,?)`, newID(), u.ID, "My collection", now())
		return err
	})
}

// UpdateUser saves everything but the ID. Deactivating a person ends their sessions.
func (s *Store) UpdateUser(ctx context.Context, u User) error {
	u.Username = CanonicalName(u.Username)
	was, err := s.User(ctx, u.ID)
	if err != nil {
		return err
	}
	err = s.tx(ctx, func(tx querier) error {
		n, err := s.exec(ctx, tx, `UPDATE users SET username=?, email=?, name=?, password=?, admin=?, active=?, deprovisioned=?, source=?, external_id=?, updated=? WHERE id=?`,
			u.Username, null(u.Email), null(u.Name), null(u.Password), bit(u.Admin), bit(u.Active), bit(u.Deprovisioned), u.Source, null(u.ExternalID), now(), u.ID)
		if err == nil && n == 0 {
			err = ErrNotFound
		}
		if err == nil && !u.Active {
			_, err = s.exec(ctx, tx, `DELETE FROM sessions WHERE user_id=?`, u.ID)
		}
		return err
	})
	if err == nil && was.Username != u.Username && s.Renamed != nil {
		s.Renamed(was.Username, u.Username)
	}
	return err
}

func (s *Store) DeleteUser(ctx context.Context, id string) error {
	n, err := s.exec(ctx, s.db, `DELETE FROM users WHERE id=?`, id)
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) userBy(ctx context.Context, col, v string) (User, error) {
	return scanUser(s.db.QueryRowContext(ctx, s.q(`SELECT `+userCols+` FROM users WHERE `+col+`=?`), v))
}

func (s *Store) User(ctx context.Context, id string) (User, error) { return s.userBy(ctx, "id", id) }
func (s *Store) UserByName(ctx context.Context, name string) (User, error) {
	return s.userBy(ctx, "username", CanonicalName(name))
}

// UserByExternalID finds a person provisioned through SCIM.
func (s *Store) UserByExternalID(ctx context.Context, ext string) (User, error) {
	if ext == "" {
		return User{}, ErrNotFound
	}
	return scanUser(s.db.QueryRowContext(ctx, s.q(`SELECT `+userCols+` FROM users WHERE external_id=? AND source='scim'`), ext))
}

func (s *Store) UserByIdentity(ctx context.Context, issuer, subject string) (User, error) {
	return scanUser(s.db.QueryRowContext(ctx, s.q(`SELECT `+userCols+` FROM users WHERE id=(SELECT user_id FROM identities WHERE issuer=? AND subject=?)`), issuer, subject))
}

func (s *Store) LinkIdentity(ctx context.Context, userID, issuer, subject string) error {
	_, err := s.exec(ctx, s.db, `INSERT INTO identities (issuer, subject, user_id) VALUES (?,?,?)`, issuer, subject, userID)
	return err
}

func (s *Store) HasIdentity(ctx context.Context, userID, issuer string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, s.q(`SELECT COUNT(*) FROM identities WHERE user_id=? AND issuer=?`), userID, issuer).Scan(&n)
	return n > 0, err
}

func (s *Store) Users(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userCols+` FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func hashToken(t string) string { h := sha256.Sum256([]byte(t)); return hex.EncodeToString(h[:]) }

// StartSession returns the cookie value; only its hash is stored.
func (s *Store) StartSession(ctx context.Context, userID, agent string, life time.Duration) (string, error) {
	token := rand.Text()
	if _, err := s.exec(ctx, s.db, `DELETE FROM sessions WHERE expires<?`, now()); err != nil {
		return "", err
	}
	_, err := s.exec(ctx, s.db, `INSERT INTO sessions (id, user_id, created, expires, agent) VALUES (?,?,?,?,?)`,
		hashToken(token), userID, now(), time.Now().Add(life).Unix(), null(agent))
	return token, err
}

// SessionUser returns the active person a session belongs to.
func (s *Store) SessionUser(ctx context.Context, token string) (User, error) {
	return scanUser(s.db.QueryRowContext(ctx, s.q(`SELECT `+userCols+` FROM users WHERE active=1 AND id=(SELECT user_id FROM sessions WHERE id=? AND expires>?)`), hashToken(token), now()))
}

func (s *Store) EndSession(ctx context.Context, token string) error {
	_, err := s.exec(ctx, s.db, `DELETE FROM sessions WHERE id=?`, hashToken(token))
	return err
}

// EndOtherSessions signs a person out everywhere but here.
func (s *Store) EndOtherSessions(ctx context.Context, userID, keep string) error {
	_, err := s.exec(ctx, s.db, `DELETE FROM sessions WHERE user_id=? AND id<>?`, userID, hashToken(keep))
	return err
}

type Group struct {
	ID, Name, ExternalID string
	Created, Updated     int64
	Members              []User
}

func (s *Store) Groups(ctx context.Context) ([]Group, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, external_id, created, updated FROM user_groups ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Group
	for rows.Next() {
		var g Group
		var ext sql.NullString
		if err := rows.Scan(&g.ID, &g.Name, &ext, &g.Created, &g.Updated); err != nil {
			return nil, err
		}
		g.ExternalID = ext.String
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		if out[i].Members, err = s.members(ctx, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) members(ctx context.Context, groupID string) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT `+userCols+` FROM users WHERE id IN (SELECT user_id FROM group_members WHERE group_id=?) ORDER BY username`), groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) Group(ctx context.Context, id string) (Group, error) {
	var g Group
	var ext sql.NullString
	err := s.db.QueryRowContext(ctx, s.q(`SELECT id, name, external_id, created, updated FROM user_groups WHERE id=?`), id).
		Scan(&g.ID, &g.Name, &ext, &g.Created, &g.Updated)
	if errors.Is(err, sql.ErrNoRows) {
		return g, ErrNotFound
	}
	if err != nil {
		return g, err
	}
	g.ExternalID = ext.String
	g.Members, err = s.members(ctx, id)
	return g, err
}

// SaveGroup creates or replaces a group and its members. Unknown members are ignored.
func (s *Store) SaveGroup(ctx context.Context, g Group, members []string) (Group, error) {
	err := s.tx(ctx, func(tx querier) error {
		if g.ID == "" {
			g.ID = newID()
			if _, err := s.exec(ctx, tx, `INSERT INTO user_groups (id, name, external_id, created, updated) VALUES (?,?,?,?,?)`,
				g.ID, g.Name, null(g.ExternalID), now(), now()); err != nil {
				return err
			}
		} else if n, err := s.exec(ctx, tx, `UPDATE user_groups SET name=?, external_id=?, updated=? WHERE id=?`, g.Name, null(g.ExternalID), now(), g.ID); err != nil {
			return err
		} else if n == 0 {
			return ErrNotFound
		}
		if _, err := s.exec(ctx, tx, `DELETE FROM group_members WHERE group_id=?`, g.ID); err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, m := range members {
			if seen[m] {
				continue
			}
			seen[m] = true
			if _, err := s.exec(ctx, tx, `INSERT INTO group_members (group_id, user_id) SELECT CAST(? AS CHAR(36)), id FROM users WHERE id=?`, g.ID, m); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return g, err
	}
	return s.Group(ctx, g.ID)
}

func (s *Store) DeleteGroup(ctx context.Context, id string) error {
	n, err := s.exec(ctx, s.db, `DELETE FROM user_groups WHERE id=?`, id)
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) InGroup(ctx context.Context, userID, name string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, s.q(`SELECT COUNT(*) FROM group_members m JOIN user_groups g ON g.id=m.group_id WHERE m.user_id=? AND g.name=?`), userID, name).Scan(&n)
	return n > 0, err
}

type Token struct {
	ID, Name      string
	Created, Used int64
}

// CreateToken returns a new SCIM token, which is never shown again.
func (s *Store) CreateToken(ctx context.Context, name string) (string, error) {
	t := "moneyer_" + rand.Text() + rand.Text()
	_, err := s.exec(ctx, s.db, `INSERT INTO scim_tokens (id, name, hash, created) VALUES (?,?,?,?)`, newID(), name, hashToken(t), now())
	return t, err
}

func (s *Store) Tokens(ctx context.Context) ([]Token, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, created, COALESCE(used, 0) FROM scim_tokens ORDER BY created`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Token
	for rows.Next() {
		var t Token
		if err := rows.Scan(&t.ID, &t.Name, &t.Created, &t.Used); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) DeleteToken(ctx context.Context, id string) error {
	_, err := s.exec(ctx, s.db, `DELETE FROM scim_tokens WHERE id=?`, id)
	return err
}

// UseToken says whether a SCIM token is valid, and notes when it was last used.
func (s *Store) UseToken(ctx context.Context, token string) (bool, error) {
	n, err := s.exec(ctx, s.db, `UPDATE scim_tokens SET used=? WHERE hash=?`, now(), hashToken(token))
	return n == 1, err
}

func (s *Store) Secret(ctx context.Context, userID, name string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, s.q(`SELECT value FROM secrets WHERE user_id=? AND name=?`), userID, name).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// SetSecret stores an already sealed value; an empty one removes it.
func (s *Store) SetSecret(ctx context.Context, userID, name, value string) error {
	return s.tx(ctx, func(tx querier) error {
		if _, err := s.exec(ctx, tx, `DELETE FROM secrets WHERE user_id=? AND name=?`, userID, name); err != nil || value == "" {
			return err
		}
		_, err := s.exec(ctx, tx, `INSERT INTO secrets (user_id, name, value) VALUES (?,?,?)`, userID, name, value)
		return err
	})
}

// CountCall adds to this month's calls to an outside service.
func (s *Store) CountCall(ctx context.Context, userID, service string) error {
	month := time.Now().UTC().Format("2006-01")
	return s.tx(ctx, func(tx querier) error {
		n, err := s.exec(ctx, tx, `UPDATE usage_counts SET calls=calls+1 WHERE user_id=? AND service=? AND month=?`, userID, service, month)
		if err != nil || n > 0 {
			return err
		}
		_, err = s.exec(ctx, tx, `INSERT INTO usage_counts (user_id, service, month, calls) VALUES (?,?,?,1)`, userID, service, month)
		return err
	})
}

func (s *Store) Calls(ctx context.Context, userID, service string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, s.q(`SELECT COALESCE(SUM(calls), 0) FROM usage_counts WHERE user_id=? AND service=? AND month=?`),
		userID, service, time.Now().UTC().Format("2006-01")).Scan(&n)
	return n, err
}

// ProvisionedByEmail finds the one SCIM-provisioned person with an e-mail address.
func (s *Store) ProvisionedByEmail(ctx context.Context, email string) (User, error) {
	if email == "" {
		return User{}, ErrNotFound
	}
	all, err := s.Users(ctx)
	if err != nil {
		return User{}, err
	}
	var found []User
	for _, u := range all {
		if u.Source == "scim" && strings.EqualFold(u.Email, email) {
			found = append(found, u)
		}
	}
	if len(found) != 1 {
		return User{}, ErrNotFound
	}
	return found[0], nil
}

// SignedInAs finds somebody whose account was made by single sign-on with this subject.
func (s *Store) SignedInAs(ctx context.Context, subject string) (User, error) {
	if subject == "" {
		return User{}, ErrNotFound
	}
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT `+userCols+` FROM users WHERE source='oidc' AND id IN (SELECT user_id FROM identities WHERE subject=?)`), subject)
	if err != nil {
		return User{}, err
	}
	defer rows.Close()
	var found []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return User{}, err
		}
		found = append(found, u)
	}
	if len(found) != 1 {
		return User{}, errors.Join(ErrNotFound, rows.Err())
	}
	return found[0], nil
}
