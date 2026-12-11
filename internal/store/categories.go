package store

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Category is a product category of the catalog (one level, like a shop's).
type Category struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Position int    `json:"position"`
	Projects int    `json:"projects"` // products in it
}

// Category errors.
var (
	ErrCategoryNotFound = errors.New("category not found")
	ErrCategoryName     = errors.New("the category needs a name (up to 60 characters)")
	ErrCategoryTaken    = errors.New("a category with this name already exists")
)

func cleanCategoryName(name string) (string, error) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || len(name) > 60 {
		return "", ErrCategoryName
	}
	return name, nil
}

// ListCategories returns the categories in their order, with product counts.
func (s *Store) ListCategories(ctx context.Context) ([]Category, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, c.name, c.position,
		(SELECT COUNT(*) FROM projects p WHERE p.category_id = c.id AND p.kind <> 'one_off')
		FROM categories c ORDER BY c.position, c.name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Category{}
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.ID, &c.Name, &c.Position, &c.Projects); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CategoryExists reports whether id is a category (0 = no category, always valid).
func (s *Store) CategoryExists(ctx context.Context, id int64) (bool, error) {
	if id == 0 {
		return true, nil
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM categories WHERE id = ?`, id).Scan(&n)
	return n > 0, err
}

func (s *Store) categoryNameTaken(ctx context.Context, name string, id int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM categories WHERE name = ? AND id <> ?`, name, id).Scan(&n)
	return n > 0, err
}

// CreateCategory adds a category at the end of the list.
func (s *Store) CreateCategory(ctx context.Context, name string) (Category, error) {
	name, err := cleanCategoryName(name)
	if err != nil {
		return Category{}, err
	}
	if taken, err := s.categoryNameTaken(ctx, name, 0); err != nil {
		return Category{}, err
	} else if taken {
		return Category{}, ErrCategoryTaken
	}
	c := Category{Name: name}
	err = s.db.QueryRowContext(ctx, `INSERT INTO categories (name, position, created_at)
		VALUES (?, (SELECT COALESCE(MAX(position), 0) + 1 FROM categories), ?) RETURNING id, position`,
		name, ts(time.Now())).Scan(&c.ID, &c.Position)
	return c, err
}

// RenameCategory changes the name of a category.
func (s *Store) RenameCategory(ctx context.Context, id int64, name string) error {
	name, err := cleanCategoryName(name)
	if err != nil {
		return err
	}
	if taken, err := s.categoryNameTaken(ctx, name, id); err != nil {
		return err
	} else if taken {
		return ErrCategoryTaken
	}
	res, err := s.db.ExecContext(ctx, `UPDATE categories SET name = ? WHERE id = ?`, name, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrCategoryNotFound
	}
	return nil
}

// DeleteCategory removes a category; its products are left without a category.
func (s *Store) DeleteCategory(ctx context.Context, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM categories WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrCategoryNotFound
	}
	if _, err := tx.ExecContext(ctx, `UPDATE projects SET category_id = 0 WHERE category_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// OrderCategories sets the order of the categories: ids first to last.
// Categories not listed keep their place after the listed ones.
func (s *Store) OrderCategories(ctx context.Context, ids []int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE categories SET position = position + ?`, len(ids)+1); err != nil {
		return err
	}
	for i, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE categories SET position = ? WHERE id = ?`, i+1, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CategoryName returns the name of a category, "" for none or unknown.
func (s *Store) CategoryName(ctx context.Context, id int64) string {
	var name string
	if id > 0 {
		_ = s.db.QueryRowContext(ctx, `SELECT name FROM categories WHERE id = ?`, id).Scan(&name)
	}
	return name
}
