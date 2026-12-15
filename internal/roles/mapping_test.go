package roles

import "testing"

func TestFromGroups(t *testing.T) {
	mapping := map[string]string{"admins": RoleAdmin, "eds": RoleEditor, "typo": "root"}
	tests := []struct {
		name   string
		groups []string
		def    string
		want   string
		wantOK bool
	}{
		{"highest wins", []string{"eds", "admins"}, RoleViewer, RoleAdmin, true},
		{"single match", []string{"eds"}, "", RoleEditor, true},
		{"default role", []string{"other"}, RoleViewer, RoleViewer, true},
		{"no groups uses default", nil, RoleEditor, RoleEditor, true},
		{"empty default denies", []string{"other"}, "", "", false},
		{"invalid default denies", nil, "superuser", "", false},
		{"unknown mapped role ignored", []string{"typo"}, "", "", false},
		{"unknown mapped role falls back", []string{"typo"}, RoleViewer, RoleViewer, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := FromGroups(tc.groups, mapping, tc.def)
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("FromGroups = %q, %v; want %q, %v", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}
