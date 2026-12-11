// Package access decides whether a principal may perform a request, using the
// data-driven access rules (route_access_rules) of the legacy system.
package access

import (
	"slices"
	"strings"

	"mural-uni.local/college-api-go/internal/domain"
)

type compiledRule struct {
	segments      []string
	method        string
	public        bool
	authenticated bool
	roles         []string
}

// Authorizer evaluates rules by descending priority; the first match decides
// and anything unmatched is denied.
type Authorizer struct {
	rules []compiledRule
}

// NewAuthorizer compiles rules. Rules with equal priority keep their given
// order, so pass them sorted by (priority DESC, id ASC) for determinism.
func NewAuthorizer(rules []domain.AccessRule) *Authorizer {
	sorted := slices.Clone(rules)
	slices.SortStableFunc(sorted, func(a, b domain.AccessRule) int { return b.Priority - a.Priority })

	a := &Authorizer{rules: make([]compiledRule, 0, len(sorted))}
	for _, r := range sorted {
		c := compiledRule{segments: splitPath(r.Pattern), method: strings.ToUpper(r.Method)}
		var roles []string
		for _, role := range strings.Split(r.AllowedRoles, ",") {
			if role = strings.TrimSpace(role); role != "" {
				roles = append(roles, role)
			}
		}
		switch {
		case len(roles) > 0 && roles[0] == domain.AccessPublic:
			c.public = true
		case len(roles) > 0 && roles[0] == domain.AccessAuthenticated:
			c.authenticated = true
		default:
			c.roles = roles
		}
		a.rules = append(a.rules, c)
	}
	return a
}

// Allowed reports whether principal (nil for anonymous) may call method+path.
func (a *Authorizer) Allowed(method, path string, principal *domain.Principal) bool {
	segs := splitPath(path)
	trailingSlash := len(path) > 1 && strings.HasSuffix(path, "/")
	for _, r := range a.rules {
		if r.method != "" && r.method != method {
			continue
		}
		if !matchSegments(r.segments, segs, trailingSlash) {
			continue
		}
		switch {
		case r.public:
			return true
		case r.authenticated:
			return principal != nil
		default:
			return principal != nil && slices.Contains(r.roles, principal.Role)
		}
	}
	return false
}

func splitPath(p string) []string {
	parts := strings.Split(p, "/")
	out := parts[:0]
	for _, s := range parts {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// matchSegments implements the subset of Spring's AntPathMatcher used by the
// rules: "**" spans zero or more segments; "*" and "?" match within a segment.
// As in Ant, a path with a trailing slash only matches a pattern ending in "**".
func matchSegments(pattern, path []string, trailingSlash bool) bool {
	if len(pattern) == 0 {
		return len(path) == 0 && !trailingSlash
	}
	if pattern[0] == "**" {
		if len(pattern) == 1 {
			return true
		}
		for i := 0; i <= len(path); i++ {
			if matchSegments(pattern[1:], path[i:], trailingSlash) {
				return true
			}
		}
		return false
	}
	if len(path) == 0 || !matchWildcard(pattern[0], path[0]) {
		return false
	}
	return matchSegments(pattern[1:], path[1:], trailingSlash)
}

func matchWildcard(pattern, s string) bool {
	if pattern == "" {
		return s == ""
	}
	switch pattern[0] {
	case '*':
		for i := 0; i <= len(s); i++ {
			if matchWildcard(pattern[1:], s[i:]) {
				return true
			}
		}
		return false
	case '?':
		return s != "" && matchWildcard(pattern[1:], s[1:])
	default:
		return s != "" && s[0] == pattern[0] && matchWildcard(pattern[1:], s[1:])
	}
}
