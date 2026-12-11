package domain

// Keywords accepted in AccessRule.AllowedRoles.
const (
	AccessPublic        = "PUBLIC"
	AccessAuthenticated = "AUTHENTICATED"
)

// AccessRule grants access to requests whose method and path match. Rules are
// evaluated by descending priority and the first match decides.
type AccessRule struct {
	Pattern      string // Ant-style: "*" within a segment, "**" across segments
	Method       string // empty means any method
	AllowedRoles string // "PUBLIC", "AUTHENTICATED" or a comma-separated role list
	Priority     int
}

// FallbackAccessRules apply when the rule table cannot be read: admin only.
func FallbackAccessRules() []AccessRule {
	return []AccessRule{{Pattern: "/**", AllowedRoles: RoleAdmin, Priority: 100}}
}
