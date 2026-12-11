package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Group is a printer group made by the user.
type Group struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	PrinterIDs []string `json:"printer_ids"`
}

// ErrGroupName is returned for an empty or already used group name.
var ErrGroupName = errors.New("a group with this name already exists")

// ErrGroupNotFound is returned for an unknown group id.
var ErrGroupNotFound = errors.New("group not found")

// ListGroups returns the user's groups with their members, by name.
func (s *Store) ListGroups(ctx context.Context) ([]Group, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT g.id, g.name, COALESCE(m.printer_id, '')
		FROM printer_groups g LEFT JOIN printer_group_members m ON m.group_id = g.id
		ORDER BY g.name COLLATE NOCASE, g.id, m.printer_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		var id, name, pid string
		if err := rows.Scan(&id, &name, &pid); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].ID != id {
			out = append(out, Group{ID: id, Name: name, PrinterIDs: []string{}})
		}
		if pid != "" {
			g := &out[len(out)-1]
			g.PrinterIDs = append(g.PrinterIDs, pid)
		}
	}
	return out, rows.Err()
}

// SaveGroup creates (empty ID) or updates a group: name and the full member list.
func (s *Store) SaveGroup(ctx context.Context, g *Group) error {
	g.Name = strings.TrimSpace(g.Name)
	if g.Name == "" {
		return errors.New("the group needs a name")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var taken string
	err = tx.QueryRowContext(ctx, `SELECT id FROM printer_groups WHERE name = ? COLLATE NOCASE AND id <> ?`, g.Name, g.ID).Scan(&taken)
	if err == nil {
		return ErrGroupName
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if g.ID == "" {
		g.ID = "grp-" + randomHex(4)
		if _, err := tx.ExecContext(ctx, `INSERT INTO printer_groups (id, name, created_at) VALUES (?, ?, ?)`,
			g.ID, g.Name, ts(time.Now())); err != nil {
			return err
		}
	} else {
		res, err := tx.ExecContext(ctx, `UPDATE printer_groups SET name = ? WHERE id = ?`, g.Name, g.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrGroupNotFound
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM printer_group_members WHERE group_id = ?`, g.ID); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	members := []string{}
	for _, pid := range g.PrinterIDs {
		if pid == "" || seen[pid] {
			continue
		}
		seen[pid] = true
		members = append(members, pid)
		if _, err := tx.ExecContext(ctx, `INSERT INTO printer_group_members (group_id, printer_id) VALUES (?, ?)`, g.ID, pid); err != nil {
			return err
		}
	}
	g.PrinterIDs = members
	return tx.Commit()
}

// DeleteGroup removes a group (the printers stay).
func (s *Store) DeleteGroup(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM printer_groups WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrGroupNotFound
	}
	return nil
}
