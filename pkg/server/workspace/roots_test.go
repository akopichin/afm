package workspace

import "testing"

func TestValidateRelPath(t *testing.T) {
	ok := []string{"", ".", "pkg/server/handlers.go", "a/b/c"}
	for _, p := range ok {
		if _, err := validateRelPath(p); err != nil {
			t.Errorf("%q should be valid: %v", p, err)
		}
	}
	bad := []string{"/abs", "../up", "a/../b", "a/../../b", "a\x00b", ".git", "a/.git/x", ".afm/config.yaml", "a/.afm",
		// A case-insensitive bind mount serves .git under any case.
		".GIT/config", "a/.Git/x", ".AFM/config.yaml", "a/.Afm"}
	for _, p := range bad {
		if _, err := validateRelPath(p); err == nil {
			t.Errorf("%q should be rejected", p)
		}
	}
}
