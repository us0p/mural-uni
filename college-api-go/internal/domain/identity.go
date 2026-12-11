package domain

// Role names as stored in the roles table.
const (
	RoleAdmin     = "admin"
	RoleProfessor = "professor"
	RoleAluno     = "aluno"
)

// Role is a row of the roles catalog.
type Role struct {
	ID   int
	Name string
}

// Principal is an authenticated caller.
type Principal struct {
	Username string
	UserID   int
	Role     string
}

// Credentials are what a token asserts; TokenVersion supports revocation
// (logout and password changes bump users.token_version).
type Credentials struct {
	Principal    Principal
	TokenVersion int
}
