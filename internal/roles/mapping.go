package roles

// rank orders the roles from least to most privileged.
var rank = map[string]int{RoleViewer: 1, RoleEditor: 2, RoleAdmin: 3}

// Valid reports whether role is one of admin, editor or viewer.
func Valid(role string) bool {
	_, ok := rank[role]
	return ok
}

// FromGroups maps externally supplied groups (from an identity provider or a
// trusted proxy) to the highest matching role in groupRoles. When no group
// matches, defaultRole applies; an empty or invalid defaultRole means access
// is denied (ok is false). Mappings to unknown roles are ignored, so a typo in
// the configuration can never grant anything unexpected.
func FromGroups(groups []string, groupRoles map[string]string, defaultRole string) (role string, ok bool) {
	best := ""
	for _, g := range groups {
		if candidate, found := groupRoles[g]; found && rank[candidate] > rank[best] {
			best = candidate
		}
	}
	if best != "" {
		return best, true
	}
	if Valid(defaultRole) {
		return defaultRole, true
	}
	return "", false
}
