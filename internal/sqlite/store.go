// Package sqlite stores users, skills and plans in a SQLite database.
package sqlite

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"

	_ "modernc.org/sqlite"

	"github.com/donbytyqi/skillpath/internal/learning"
)

//go:embed schema.sql
var schema string

// schemaVersion is stored in the database's user_version. Version 2 gave
// plans an interpretation and requirements their milestones.
const schemaVersion = 2

// firstCustomID keeps skills added at run time clear of taxonomy IDs.
const firstCustomID = 100000

// Store is a SQLite-backed store. It is safe for concurrent use.
type Store struct {
	db *sql.DB
}

// Open opens the database at path, creating it and its tables if needed.
func Open(ctx context.Context, path string) (*Store, error) {
	// Transactions take the write lock when they begin. One that read first
	// and then wrote would fail with SQLITE_BUSY, without waiting, whenever
	// another writer got in between.
	params := url.Values{
		"_pragma": {"foreign_keys(1)", "busy_timeout(5000)", "journal_mode(WAL)"},
		"_txlock": {"immediate"},
	}
	db, err := sql.Open("sqlite", "file:"+path+"?"+params.Encode())
	if err != nil {
		return nil, fmt.Errorf("opening database: %w", err)
	}
	if err := migrate(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// migrate creates the tables. A database from an older version loses its
// plans, which can be drawn up again; people and their skills are kept.
func migrate(ctx context.Context, db *sql.DB) error {
	var version int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("reading schema version: %w", err)
	}
	if version < schemaVersion {
		if _, err := db.ExecContext(ctx, `DROP TABLE IF EXISTS requirements; DROP TABLE IF EXISTS plans`); err != nil {
			return fmt.Errorf("dropping old plan tables: %w", err)
		}
	}
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("creating schema: %w", err)
	}
	if _, err := db.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
		return fmt.Errorf("recording schema version: %w", err)
	}
	return nil
}

// Close releases the database.
func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()

	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing transaction: %w", err)
	}
	return nil
}

// SeedTaxonomy inserts or refreshes the taxonomy skills. Parents are linked in
// a second pass because the taxonomy lists some children before their parents.
func (s *Store) SeedTaxonomy(ctx context.Context, skills []learning.Skill) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		for _, sk := range skills {
			_, err := tx.ExecContext(ctx, `
				INSERT INTO skills (id, name, norm_name, origin) VALUES (?, ?, ?, ?)
				ON CONFLICT (id) DO UPDATE SET name = excluded.name, norm_name = excluded.norm_name`,
				sk.ID, sk.Name, learning.Normalize(sk.Name), learning.OriginTaxonomy)
			if err != nil {
				return fmt.Errorf("seeding skill %q: %w", sk.Name, err)
			}
		}
		for _, sk := range skills {
			if sk.ParentID == 0 {
				continue
			}
			if _, err := tx.ExecContext(ctx, `UPDATE skills SET parent_id = ? WHERE id = ?`, sk.ParentID, sk.ID); err != nil {
				return fmt.Errorf("linking skill %q to its parent: %w", sk.Name, err)
			}
		}
		return nil
	})
}

// Catalog returns every known skill, ordered by name.
func (s *Store) Catalog(ctx context.Context) (*learning.Catalog, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, COALESCE(parent_id, 0), origin FROM skills ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, fmt.Errorf("querying skills: %w", err)
	}
	defer rows.Close()

	var skills []learning.Skill
	for rows.Next() {
		var sk learning.Skill
		if err := rows.Scan(&sk.ID, &sk.Name, &sk.ParentID, &sk.Origin); err != nil {
			return nil, fmt.Errorf("scanning skill: %w", err)
		}
		skills = append(skills, sk)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading skills: %w", err)
	}
	return learning.NewCatalog(skills)
}

// EnsureSkill returns the skill whose name matches after normalization,
// creating it with the given origin if there is none.
func (s *Store) EnsureSkill(ctx context.Context, name string, origin learning.Origin) (learning.Skill, error) {
	var sk learning.Skill
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		sk, err = ensureSkill(ctx, tx, name, origin)
		return err
	})
	return sk, err
}

func ensureSkill(ctx context.Context, tx *sql.Tx, name string, origin learning.Origin) (learning.Skill, error) {
	norm := learning.Normalize(name)
	if norm == "" {
		return learning.Skill{}, fmt.Errorf("skill name %q has no letters or digits", name)
	}

	var sk learning.Skill
	err := tx.QueryRowContext(ctx, `
		SELECT id, name, COALESCE(parent_id, 0), origin FROM skills WHERE norm_name = ?`, norm).
		Scan(&sk.ID, &sk.Name, &sk.ParentID, &sk.Origin)
	if err == nil {
		return sk, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return learning.Skill{}, fmt.Errorf("looking up skill %q: %w", name, err)
	}

	sk = learning.Skill{Name: name, Origin: origin}
	err = tx.QueryRowContext(ctx, `
		INSERT INTO skills (id, name, norm_name, origin)
		VALUES (max((SELECT COALESCE(max(id), 0) FROM skills) + 1, ?), ?, ?, ?)
		RETURNING id`, firstCustomID, name, norm, origin).Scan(&sk.ID)
	if err != nil {
		return learning.Skill{}, fmt.Errorf("adding skill %q: %w", name, err)
	}
	return sk, nil
}

// Users returns every user, ordered by name.
func (s *Store) Users(ctx context.Context) ([]learning.User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, background FROM users ORDER BY name COLLATE NOCASE, id`)
	if err != nil {
		return nil, fmt.Errorf("querying users: %w", err)
	}
	defer rows.Close()

	var users []learning.User
	for rows.Next() {
		var u learning.User
		if err := rows.Scan(&u.ID, &u.Name, &u.Background); err != nil {
			return nil, fmt.Errorf("scanning user: %w", err)
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading users: %w", err)
	}
	return users, nil
}

// CreateUser adds a user with an empty profile.
func (s *Store) CreateUser(ctx context.Context, name string) (learning.User, error) {
	u := learning.User{Name: name}
	err := s.db.QueryRowContext(ctx, `INSERT INTO users (name) VALUES (?) RETURNING id`, name).Scan(&u.ID)
	if err != nil {
		return learning.User{}, fmt.Errorf("creating user: %w", err)
	}
	return u, nil
}

// User returns the user with the given ID, or learning.ErrNotFound.
func (s *Store) User(ctx context.Context, id int64) (learning.User, error) {
	u := learning.User{ID: id}
	err := s.db.QueryRowContext(ctx, `SELECT name, background FROM users WHERE id = ?`, id).Scan(&u.Name, &u.Background)
	if errors.Is(err, sql.ErrNoRows) {
		return learning.User{}, fmt.Errorf("user %d: %w", id, learning.ErrNotFound)
	}
	if err != nil {
		return learning.User{}, fmt.Errorf("loading user %d: %w", id, err)
	}
	return u, nil
}

// SetBackground replaces a user's background text.
func (s *Store) SetBackground(ctx context.Context, userID int64, background string) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE users SET background = ? WHERE id = ?`, background, userID); err != nil {
		return fmt.Errorf("saving background: %w", err)
	}
	return nil
}

// Profile returns the skills a user holds, ordered by name.
func (s *Store) Profile(ctx context.Context, userID int64) ([]learning.ProfileSkill, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.id, s.name, COALESCE(s.parent_id, 0), s.origin, p.level, p.years
		FROM profile_skills p JOIN skills s ON s.id = p.skill_id
		WHERE p.user_id = ?
		ORDER BY s.name COLLATE NOCASE`, userID)
	if err != nil {
		return nil, fmt.Errorf("querying profile: %w", err)
	}
	defer rows.Close()

	var profile []learning.ProfileSkill
	for rows.Next() {
		var p learning.ProfileSkill
		if err := rows.Scan(&p.Skill.ID, &p.Skill.Name, &p.Skill.ParentID, &p.Skill.Origin, &p.Level, &p.Years); err != nil {
			return nil, fmt.Errorf("scanning profile skill: %w", err)
		}
		profile = append(profile, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading profile: %w", err)
	}
	return profile, nil
}

// SetProfileSkill records that a user holds a skill at a level, with years of
// experience.
func (s *Store) SetProfileSkill(ctx context.Context, userID, skillID int64, level learning.Level, years float64) error {
	if !level.Attainable() {
		return fmt.Errorf("level %d cannot be held", int(level))
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO profile_skills (user_id, skill_id, level, years) VALUES (?, ?, ?, ?)
		ON CONFLICT (user_id, skill_id) DO UPDATE SET level = excluded.level, years = excluded.years`,
		userID, skillID, level, years)
	if err != nil {
		return fmt.Errorf("saving profile skill: %w", err)
	}
	return nil
}

// SetLevel changes the level at which a user holds a skill, adding the skill
// to their profile if needed. Recorded years are kept.
func (s *Store) SetLevel(ctx context.Context, userID, skillID int64, level learning.Level) error {
	if !level.Attainable() {
		return fmt.Errorf("level %d cannot be held", int(level))
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO profile_skills (user_id, skill_id, level) VALUES (?, ?, ?)
		ON CONFLICT (user_id, skill_id) DO UPDATE SET level = excluded.level`,
		userID, skillID, level)
	if err != nil {
		return fmt.Errorf("saving level: %w", err)
	}
	return nil
}

// RemoveProfileSkill takes a skill out of a user's profile.
func (s *Store) RemoveProfileSkill(ctx context.Context, userID, skillID int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM profile_skills WHERE user_id = ? AND skill_id = ?`, userID, skillID)
	if err != nil {
		return fmt.Errorf("removing profile skill: %w", err)
	}
	return nil
}
