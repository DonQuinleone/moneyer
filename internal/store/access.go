package store

import (
	"context"
	"database/sql"
	"errors"

	"moneyer/internal/fields"
)

// Viewer is what one person may see and do in one collection. Every read and write of
// coins, sets and photographs takes one, so nothing is reached without a check.
type Viewer struct {
	UserID, CollectionID, OwnerID string
	Collection, OwnerName         string
	Owner, Edit, Private          bool
}

// Sees says whether the viewer may see a field.
func (v Viewer) Sees(f fields.Field) bool { return v.Private || !f.Private }

type Collection struct {
	ID, Name, OwnerID, OwnerName string
	Owner                        bool
	Coins                        int
}

// Collections lists the person's own collections, then those shared with them.
func (s *Store) Collections(ctx context.Context, userID string) ([]Collection, error) {
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT c.id, c.name, c.owner_id, COALESCE(u.name, u.username),
		(SELECT COUNT(*) FROM coin_view v WHERE v.collection_id=c.id AND v.deleted IS NULL)
		FROM collections c JOIN users u ON u.id=c.owner_id
		WHERE c.owner_id=? OR c.id IN (SELECT collection_id FROM shares WHERE user_id=?
			OR group_id IN (SELECT group_id FROM group_members WHERE user_id=?))
		ORDER BY CASE WHEN c.owner_id=? THEN 0 ELSE 1 END, c.created, c.name`), userID, userID, userID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Collection
	for rows.Next() {
		var c Collection
		if err := rows.Scan(&c.ID, &c.Name, &c.OwnerID, &c.OwnerName, &c.Coins); err != nil {
			return nil, err
		}
		c.Owner = c.OwnerID == userID
		out = append(out, c)
	}
	return out, rows.Err()
}

// View returns what a person may do in a collection, or ErrNotFound if they may do nothing.
func (s *Store) View(ctx context.Context, userID, collectionID string) (Viewer, error) {
	v := Viewer{UserID: userID, CollectionID: collectionID}
	err := s.db.QueryRowContext(ctx, s.q(`SELECT c.owner_id, c.name, COALESCE(u.name, u.username) FROM collections c JOIN users u ON u.id=c.owner_id WHERE c.id=?`), collectionID).
		Scan(&v.OwnerID, &v.Collection, &v.OwnerName)
	if errors.Is(err, sql.ErrNoRows) {
		return Viewer{}, ErrNotFound
	}
	if err != nil {
		return Viewer{}, err
	}
	if v.OwnerID == userID {
		v.Owner, v.Edit, v.Private = true, true, true
		return v, nil
	}
	var edit, private sql.NullInt64
	err = s.db.QueryRowContext(ctx, s.q(`SELECT MAX(can_edit), MAX(show_private) FROM shares WHERE collection_id=? AND
		(user_id=? OR group_id IN (SELECT group_id FROM group_members WHERE user_id=?))`), collectionID, userID, userID).Scan(&edit, &private)
	if err != nil {
		return Viewer{}, err
	}
	if !edit.Valid {
		return Viewer{}, ErrNotFound
	}
	v.Edit = edit.Int64 == 1
	v.Private = v.Edit || private.Int64 == 1
	return v, nil
}

func (s *Store) CreateCollection(ctx context.Context, userID, name string) (string, error) {
	id := newID()
	_, err := s.exec(ctx, s.db, `INSERT INTO collections (id, owner_id, name, created) VALUES (?,?,?,?)`, id, userID, name, now())
	return id, err
}

func (s *Store) RenameCollection(ctx context.Context, v Viewer, name string) error {
	if !v.Owner {
		return ErrDenied
	}
	_, err := s.exec(ctx, s.db, `UPDATE collections SET name=? WHERE id=?`, name, v.CollectionID)
	return err
}

func (s *Store) DeleteCollection(ctx context.Context, v Viewer) error {
	if !v.Owner {
		return ErrDenied
	}
	_, err := s.exec(ctx, s.db, `DELETE FROM collections WHERE id=?`, v.CollectionID)
	return err
}

type Share struct {
	ID, UserID, GroupID, With string
	Edit, Private             bool
}

func (s *Store) Shares(ctx context.Context, v Viewer) ([]Share, error) {
	if !v.Owner {
		return nil, ErrDenied
	}
	rows, err := s.db.QueryContext(ctx, s.q(`SELECT s.id, COALESCE(s.user_id, ''), COALESCE(s.group_id, ''), COALESCE(g.name, u.name, u.username), s.can_edit, s.show_private
		FROM shares s LEFT JOIN users u ON u.id=s.user_id LEFT JOIN user_groups g ON g.id=s.group_id WHERE s.collection_id=? ORDER BY 4`), v.CollectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Share
	for rows.Next() {
		var h Share
		var e, p int
		if err := rows.Scan(&h.ID, &h.UserID, &h.GroupID, &h.With, &e, &p); err != nil {
			return nil, err
		}
		h.Edit, h.Private = e == 1, p == 1
		out = append(out, h)
	}
	return out, rows.Err()
}

// SetShare shares the collection with one person or one group, replacing what they had.
func (s *Store) SetShare(ctx context.Context, v Viewer, h Share) error {
	if !v.Owner || (h.UserID == "") == (h.GroupID == "") || h.UserID == v.UserID {
		return ErrDenied
	}
	return s.tx(ctx, func(tx querier) error {
		if _, err := s.exec(ctx, tx, `DELETE FROM shares WHERE collection_id=? AND (user_id=? OR group_id=?)`, v.CollectionID, null(h.UserID), null(h.GroupID)); err != nil {
			return err
		}
		_, err := s.exec(ctx, tx, `INSERT INTO shares (id, collection_id, user_id, group_id, can_edit, show_private) VALUES (?,?,?,?,?,?)`,
			newID(), v.CollectionID, null(h.UserID), null(h.GroupID), bit(h.Edit), bit(h.Private))
		return err
	})
}

func (s *Store) DeleteShare(ctx context.Context, v Viewer, id string) error {
	if !v.Owner {
		return ErrDenied
	}
	_, err := s.exec(ctx, s.db, `DELETE FROM shares WHERE id=? AND collection_id=?`, id, v.CollectionID)
	return err
}
