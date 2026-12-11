package identitydb

import (
	"context"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"mural-uni.local/college-api-go/internal/adapter/postgres"
	"mural-uni.local/college-api-go/internal/domain"
	"mural-uni.local/college-api-go/internal/usecase/auth"
	"mural-uni.local/college-api-go/internal/usecase/bootstrap"
	"mural-uni.local/college-api-go/internal/usecase/user"
)

var (
	_ auth.Users      = (*UserRepository)(nil)
	_ user.Users      = (*UserRepository)(nil)
	_ bootstrap.Users = (*UserRepository)(nil)
	_ user.Roles      = (*RoleRepository)(nil)
	_ bootstrap.Roles = (*RoleRepository)(nil)
)

const selectUser = `
	SELECT u.id, u.username, u.email, u.phone_number, u.ra, u.password_hash,
	       u.token_version, u.first_login_at, r.id, r.name
	FROM users u JOIN roles r ON r.id = u.role_id`

func scanUser(row pgx.CollectableRow) (domain.User, error) {
	var u domain.User
	err := row.Scan(&u.ID, &u.Username, &u.Email, &u.PhoneNumber, &u.RA, &u.PasswordHash,
		&u.TokenVersion, &u.FirstLoginAt, &u.Role.ID, &u.Role.Name)
	return u, err
}

func (r *UserRepository) one(ctx context.Context, where string, arg any) (domain.User, error) {
	rows, err := postgres.Conn(ctx, r.db).Query(ctx, selectUser+" WHERE "+where, arg)
	if err != nil {
		return domain.User{}, err
	}
	u, err := pgx.CollectExactlyOneRow(rows, scanUser)
	return u, postgres.Classify(err)
}

// UserByID returns a user with its role, or domain.ErrNotFound.
func (r *UserRepository) UserByID(ctx context.Context, id int) (domain.User, error) {
	return r.one(ctx, "u.id = $1", id)
}

// UserByUsername matches the username exactly (case-sensitive, as JPA did).
func (r *UserRepository) UserByUsername(ctx context.Context, username string) (domain.User, error) {
	return r.one(ctx, "u.username = $1", username)
}

// UserByEmail matches the email exactly (case-sensitive, as JPA did).
func (r *UserRepository) UserByEmail(ctx context.Context, email string) (domain.User, error) {
	return r.one(ctx, "u.email = $1", email)
}

// ListUsers implements the /api/users search: ILIKE over email, phone number
// and role name. Java had no ORDER BY; id order is the deterministic
// equivalent of the insertion order Postgres usually returned.
func (r *UserRepository) ListUsers(ctx context.Context, q domain.UserQuery) ([]domain.User, int64, error) {
	where, args := "TRUE", []any{}
	if q.HasSearch() {
		where = "(u.email ILIKE $1 OR u.phone_number ILIKE $1 OR r.name ILIKE $1)"
		args = append(args, "%"+q.Search+"%")
	}
	return r.page(ctx, where, args, q)
}

// ListStudents implements /api/users/students: role exactly "aluno", ILIKE
// over username, email and RA.
func (r *UserRepository) ListStudents(ctx context.Context, q domain.UserQuery) ([]domain.User, int64, error) {
	where, args := "r.name = $1", []any{domain.RoleAluno}
	if q.HasSearch() {
		where += " AND (u.username ILIKE $2 OR u.email ILIKE $2 OR u.ra ILIKE $2)"
		args = append(args, "%"+q.Search+"%")
	}
	return r.page(ctx, where, args, q)
}

func (r *UserRepository) page(ctx context.Context, where string, args []any, q domain.UserQuery) ([]domain.User, int64, error) {
	db := postgres.Conn(ctx, r.db)
	var total int64
	err := db.QueryRow(ctx, `SELECT COUNT(*) FROM users u JOIN roles r ON r.id = u.role_id WHERE `+where, args...).
		Scan(&total)
	if err != nil {
		return nil, 0, err
	}
	n := len(args)
	rows, err := db.Query(ctx, selectUser+" WHERE "+where+
		" ORDER BY u.id LIMIT $"+strconv.Itoa(n+1)+" OFFSET $"+strconv.Itoa(n+2), append(args, q.Size, q.Offset())...)
	if err != nil {
		return nil, 0, err
	}
	users, err := pgx.CollectRows(rows, scanUser)
	return users, total, err
}

// InsertUser stores a user and returns its id; token_version takes its
// column default (1). Duplicates yield domain.ErrConflict.
func (r *UserRepository) InsertUser(ctx context.Context, u domain.User) (int, error) {
	var id int
	err := postgres.Conn(ctx, r.db).QueryRow(ctx, `
		INSERT INTO users (username, email, phone_number, ra, role_id, password_hash)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		u.Username, u.Email, u.PhoneNumber, u.RA, u.Role.ID, u.PasswordHash).Scan(&id)
	return id, postgres.Classify(err)
}

// UpdateUser overwrites the profile columns and role.
func (r *UserRepository) UpdateUser(ctx context.Context, u domain.User) error {
	tag, err := postgres.Conn(ctx, r.db).Exec(ctx, `
		UPDATE users SET username = $2, email = $3, phone_number = $4, ra = $5, role_id = $6
		WHERE id = $1`,
		u.ID, u.Username, u.Email, u.PhoneNumber, u.RA, u.Role.ID)
	if err != nil {
		return postgres.Classify(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// DeleteUser deletes a user. Dependent rows cascade, except
// document_recipients, whose foreign key yields domain.ErrConflict.
func (r *UserRepository) DeleteUser(ctx context.Context, id int) error {
	tag, err := postgres.Conn(ctx, r.db).Exec(ctx, `DELETE FROM users WHERE id = $1`, id)
	if err != nil {
		return postgres.Classify(err)
	}
	if tag.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// SetFirstLoginAt records the first login; later calls keep the first value.
func (r *UserRepository) SetFirstLoginAt(ctx context.Context, userID int, at time.Time) error {
	_, err := postgres.Conn(ctx, r.db).Exec(ctx,
		`UPDATE users SET first_login_at = $2 WHERE id = $1 AND first_login_at IS NULL`, userID, at)
	return err
}

// IncrementTokenVersion revokes every token issued so far for the user.
func (r *UserRepository) IncrementTokenVersion(ctx context.Context, userID int) error {
	_, err := postgres.Conn(ctx, r.db).Exec(ctx,
		`UPDATE users SET token_version = token_version + 1 WHERE id = $1`, userID)
	return err
}

// UpdatePasswordHash stores a new bcrypt hash.
func (r *UserRepository) UpdatePasswordHash(ctx context.Context, userID int, hash string) error {
	_, err := postgres.Conn(ctx, r.db).Exec(ctx,
		`UPDATE users SET password_hash = $2 WHERE id = $1`, userID, hash)
	return err
}

// RoleByID returns a role or domain.ErrNotFound.
func (r *RoleRepository) RoleByID(ctx context.Context, id int) (domain.Role, error) {
	var x domain.Role
	err := postgres.Conn(ctx, r.db).QueryRow(ctx, `SELECT id, name FROM roles WHERE id = $1`, id).
		Scan(&x.ID, &x.Name)
	return x, postgres.Classify(err)
}

// RoleByName returns a role (exact name) or domain.ErrNotFound.
func (r *RoleRepository) RoleByName(ctx context.Context, name string) (domain.Role, error) {
	var x domain.Role
	err := postgres.Conn(ctx, r.db).QueryRow(ctx, `SELECT id, name FROM roles WHERE name = $1`, name).
		Scan(&x.ID, &x.Name)
	return x, postgres.Classify(err)
}
