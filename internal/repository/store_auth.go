package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
)

var ErrNotFound = errors.New("记录不存在")

// Store wraps SQLite queries across all domain entities.
type Store struct {
	db *sql.DB
}

// NewStore creates a Store backed by db.
func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

func (s *Store) DB() *sql.DB {
	return s.db
}

// --- System Settings ---

func (s *Store) GetSetting(ctx context.Context, key string) (string, error) {
	var val string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM system_settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return val, err
}

func (s *Store) GetAllSettings(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM system_settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (s *Store) SetSettings(ctx context.Context, kv map[string]string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO system_settings(key, value, updated_at)
		VALUES(?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for k, v := range kv {
		if _, err := stmt.ExecContext(ctx, k, v); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// --- Users, Roles & RBAC Permissions ---

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

func (s *Store) CreateUser(ctx context.Context, username, passwordHash string, role model.UserRole) (*model.User, error) {
	roleName := "member"
	if role == model.RoleAdmin {
		roleName = "admin"
	}
	r, err := s.GetRoleByName(ctx, roleName)
	var roleIDs []int64
	if err == nil && r != nil {
		roleIDs = []int64{r.ID}
	}
	return s.CreateUserWithRoles(ctx, username, passwordHash, roleIDs)
}

func (s *Store) CreateUserWithRoles(ctx context.Context, username, passwordHash string, roleIDs []int64) (*model.User, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx, `
		INSERT INTO users(username, password_hash, role, is_active) VALUES(?, ?, 'user', 1)
	`, username, passwordHash)
	if err != nil {
		return nil, err
	}
	userID, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}

	if err := s.setUserRolesTx(ctx, tx, userID, roleIDs); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetUserByID(ctx, userID)
}

func (s *Store) GetUserByID(ctx context.Context, id int64) (*model.User, error) {
	u, err := s.scanUser(s.db.QueryRowContext(ctx, `
		SELECT id, username, password_hash, role, is_active, created_at, updated_at
		FROM users WHERE id = ?
	`, id))
	if err != nil {
		return nil, err
	}
	u.Roles, _ = s.GetUserRoles(ctx, u.ID)
	return u, nil
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (*model.User, error) {
	u, err := s.scanUser(s.db.QueryRowContext(ctx, `
		SELECT id, username, password_hash, role, is_active, created_at, updated_at
		FROM users WHERE username = ?
	`, username))
	if err != nil {
		return nil, err
	}
	u.Roles, _ = s.GetUserRoles(ctx, u.ID)
	return u, nil
}

func (s *Store) ListUsers(ctx context.Context) ([]model.User, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, username, password_hash, role, is_active, created_at, updated_at
		FROM users ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.User
	for rows.Next() {
		var u model.User
		var role string
		var active int
		if err := rows.Scan(&u.ID, &u.Username, &u.PasswordHash, &role, &active, &u.CreatedAt, &u.UpdatedAt); err != nil {
			return nil, err
		}
		u.Role = model.UserRole(role)
		u.IsActive = active == 1
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		roles, _ := s.GetUserRoles(ctx, out[i].ID)
		if roles == nil {
			roles = []model.Role{}
		}
		out[i].Roles = roles
	}
	return out, nil
}

func (s *Store) UpdateUser(ctx context.Context, id int64, role model.UserRole, isActive bool, passwordHash string) error {
	activeInt := 0
	if isActive {
		activeInt = 1
	}
	if passwordHash != "" {
		_, err := s.db.ExecContext(ctx, `
			UPDATE users SET role = ?, is_active = ?, password_hash = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?
		`, string(role), activeInt, passwordHash, id)
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE users SET role = ?, is_active = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?
	`, string(role), activeInt, id)
	return err
}

func (s *Store) UpdateUserAccount(ctx context.Context, id int64, isActive bool, passwordHash string, roleIDs []int64, updateRoles bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	activeInt := 0
	if isActive {
		activeInt = 1
	}
	if passwordHash != "" {
		if _, err := tx.ExecContext(ctx, `
			UPDATE users SET is_active = ?, password_hash = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?
		`, activeInt, passwordHash, id); err != nil {
			return err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `
			UPDATE users SET is_active = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?
		`, activeInt, id); err != nil {
			return err
		}
	}

	if updateRoles {
		if err := s.setUserRolesTx(ctx, tx, id, roleIDs); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) SetUserRoles(ctx context.Context, userID int64, roleIDs []int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.setUserRolesTx(ctx, tx, userID, roleIDs); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) setUserRolesTx(ctx context.Context, tx *sql.Tx, userID int64, roleIDs []int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM user_roles WHERE user_id = ?`, userID); err != nil {
		return err
	}
	for _, rid := range roleIDs {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO user_roles(user_id, role_id) VALUES(?, ?)`, userID, rid); err != nil {
			return err
		}
	}

	var adminCount int
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM user_roles ur
		JOIN roles r ON r.id = ur.role_id
		WHERE ur.user_id = ? AND r.is_admin = 1
	`, userID).Scan(&adminCount); err != nil {
		return err
	}
	legacyRole := string(model.RoleUser)
	if adminCount > 0 {
		legacyRole = string(model.RoleAdmin)
	}
	_, err := tx.ExecContext(ctx, `UPDATE users SET role = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, legacyRole, userID)
	return err
}

func (s *Store) GetUserRoles(ctx context.Context, userID int64) ([]model.Role, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.id, r.name, r.description, r.is_system, r.is_admin, r.all_libraries, r.created_at, r.updated_at
		FROM roles r
		JOIN user_roles ur ON ur.role_id = r.id
		WHERE ur.user_id = ?
		ORDER BY r.id ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	roles, err := scanRoles(rows)
	if err != nil {
		return nil, err
	}
	for i := range roles {
		roles[i].LibraryIDs, _ = s.getRoleLibraryIDs(ctx, roles[i].ID)
	}
	return roles, nil
}

func (s *Store) IsUserAdmin(ctx context.Context, userID int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM user_roles ur
		JOIN roles r ON r.id = ur.role_id
		WHERE ur.user_id = ? AND r.is_admin = 1
	`, userID).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// SetUserLibraryPermissions is preserved as a compatibility helper by assigning a single library list to a user-specific role if needed.
func (s *Store) SetUserLibraryPermissions(ctx context.Context, userID int64, libraryIDs []int64) error {
	roleName := "user_custom_" + string(rune('0'+userID%10))
	if u, err := s.GetUserByID(ctx, userID); err == nil {
		roleName = "user_" + u.Username + "_custom"
	}
	r, err := s.GetRoleByName(ctx, roleName)
	if errors.Is(err, ErrNotFound) {
		r, err = s.CreateRole(ctx, &model.Role{
			Name:        roleName,
			Description: "兼容迁移自定义角色",
			LibraryIDs:  libraryIDs,
		})
	} else if err == nil {
		r.LibraryIDs = libraryIDs
		err = s.UpdateRole(ctx, r)
	}
	if err != nil {
		return err
	}
	return s.SetUserRoles(ctx, userID, []int64{r.ID})
}

func (s *Store) GetUserLibraryIDs(ctx context.Context, user *model.User) ([]int64, error) {
	var hasAll int
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM user_roles ur
		JOIN roles r ON r.id = ur.role_id
		WHERE ur.user_id = ? AND (r.is_admin = 1 OR r.all_libraries = 1)
	`, user.ID).Scan(&hasAll); err != nil {
		return nil, err
	}

	if hasAll > 0 {
		rows, err := s.db.QueryContext(ctx, `SELECT id FROM libraries ORDER BY id ASC`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
		return ids, rows.Err()
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT DISTINCT rlp.library_id
		FROM user_roles ur
		JOIN role_library_permissions rlp ON rlp.role_id = ur.role_id
		WHERE ur.user_id = ?
		ORDER BY rlp.library_id ASC
	`, user.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// --- Roles CRUD & Role-Library Permissions ---

func (s *Store) ListRoles(ctx context.Context) ([]model.Role, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, description, is_system, is_admin, all_libraries, created_at, updated_at
		FROM roles ORDER BY is_system DESC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	roles, err := scanRoles(rows)
	if err != nil {
		return nil, err
	}
	for i := range roles {
		roles[i].LibraryIDs, _ = s.getRoleLibraryIDs(ctx, roles[i].ID)
		_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_roles WHERE role_id = ?`, roles[i].ID).Scan(&roles[i].UserCount)
	}
	return roles, nil
}

func (s *Store) GetRole(ctx context.Context, id int64) (*model.Role, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, description, is_system, is_admin, all_libraries, created_at, updated_at
		FROM roles WHERE id = ?
	`, id)
	r, err := scanRoleRow(row)
	if err != nil {
		return nil, err
	}
	r.LibraryIDs, _ = s.getRoleLibraryIDs(ctx, r.ID)
	return r, nil
}

func (s *Store) GetRoleByName(ctx context.Context, name string) (*model.Role, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, description, is_system, is_admin, all_libraries, created_at, updated_at
		FROM roles WHERE name = ?
	`, name)
	r, err := scanRoleRow(row)
	if err != nil {
		return nil, err
	}
	r.LibraryIDs, _ = s.getRoleLibraryIDs(ctx, r.ID)
	return r, nil
}

func (s *Store) CreateRole(ctx context.Context, r *model.Role) (*model.Role, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	isAdminInt, allLibsInt := boolInt(r.IsAdmin), boolInt(r.AllLibraries)
	res, err := tx.ExecContext(ctx, `
		INSERT INTO roles(name, description, is_system, is_admin, all_libraries)
		VALUES(?, ?, 0, ?, ?)
	`, r.Name, r.Description, isAdminInt, allLibsInt)
	if err != nil {
		return nil, err
	}
	roleID, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	if err := setRoleLibraryPermissionsTx(ctx, tx, roleID, r.LibraryIDs); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetRole(ctx, roleID)
}

func (s *Store) UpdateRole(ctx context.Context, r *model.Role) error {
	existing, err := s.GetRole(ctx, r.ID)
	if err != nil {
		return err
	}
	// Protect built-in admin role from losing administrative capabilities.
	if existing.IsSystem && existing.Name == "admin" {
		r.Name = existing.Name
		r.IsAdmin = true
		r.AllLibraries = true
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `
		UPDATE roles
		SET name = ?, description = ?, is_admin = ?, all_libraries = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, r.Name, r.Description, boolInt(r.IsAdmin), boolInt(r.AllLibraries), r.ID); err != nil {
		return err
	}
	if err := setRoleLibraryPermissionsTx(ctx, tx, r.ID, r.LibraryIDs); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeleteRole(ctx context.Context, id int64) error {
	r, err := s.GetRole(ctx, id)
	if err != nil {
		return err
	}
	if r.IsSystem {
		return errors.New("系统内置角色不可删除")
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM roles WHERE id = ?`, id)
	return err
}

func (s *Store) getRoleLibraryIDs(ctx context.Context, roleID int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT library_id FROM role_library_permissions WHERE role_id = ? ORDER BY library_id ASC
	`, roleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func setRoleLibraryPermissionsTx(ctx context.Context, tx *sql.Tx, roleID int64, libIDs []int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM role_library_permissions WHERE role_id = ?`, roleID); err != nil {
		return err
	}
	for _, lid := range libIDs {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO role_library_permissions(role_id, library_id) VALUES(?, ?)`, roleID, lid); err != nil {
			return err
		}
	}
	return nil
}

func scanRoles(rows *sql.Rows) ([]model.Role, error) {
	var out []model.Role
	for rows.Next() {
		var r model.Role
		var sys, adm, all int
		if err := rows.Scan(&r.ID, &r.Name, &r.Description, &sys, &adm, &all, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.IsSystem = sys == 1
		r.IsAdmin = adm == 1
		r.AllLibraries = all == 1
		r.LibraryIDs = []int64{}
		out = append(out, r)
	}
	return out, rows.Err()
}

func scanRoleRow(row *sql.Row) (*model.Role, error) {
	var r model.Role
	var sys, adm, all int
	err := row.Scan(&r.ID, &r.Name, &r.Description, &sys, &adm, &all, &r.CreatedAt, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r.IsSystem = sys == 1
	r.IsAdmin = adm == 1
	r.AllLibraries = all == 1
	r.LibraryIDs = []int64{}
	return &r, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Store) CreatePlaybackToken(ctx context.Context, userID, sourceID int64, tokenHash string, expiresAt time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		DELETE FROM playback_tokens WHERE expires_at < CURRENT_TIMESTAMP
	`)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO playback_tokens(user_id, source_id, token_hash, expires_at) VALUES(?, ?, ?, ?)
	`, userID, sourceID, tokenHash, expiresAt.UTC())
	return err
}

func (s *Store) ValidatePlaybackToken(ctx context.Context, tokenHash string, sourceID int64) (int64, error) {
	var userID int64
	var expires time.Time
	err := s.db.QueryRowContext(ctx, `
		SELECT user_id, expires_at FROM playback_tokens
		WHERE token_hash = ? AND source_id = ?
	`, tokenHash, sourceID).Scan(&userID, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	if time.Now().UTC().After(expires.UTC()) {
		return 0, ErrNotFound
	}
	return userID, nil
}

func (s *Store) scanUser(row *sql.Row) (*model.User, error) {
	var u model.User
	var role string
	var active int
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &role, &active, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.Role = model.UserRole(role)
	u.IsActive = active == 1
	return &u, nil
}

// BackupDB creates a consistent snapshot of the SQLite database using VACUUM INTO.
func (s *Store) BackupDB(ctx context.Context, backupPath string) error {
	_, err := s.db.ExecContext(ctx, fmt.Sprintf(`VACUUM INTO '%s'`, backupPath))
	return err
}
