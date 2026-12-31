package assistants

import (
	"fmt"
	"slices"
	"strings"
)

// ReadonlyEnforcement is the read-only guarantee: "os" (OS sandbox) or "none" (container only, or unavailable).
// Frozen into the task's snapshot so config changes do not rewrite history.
type ReadonlyEnforcement string

const (
	ReadonlyEnforcementOS   ReadonlyEnforcement = "os"
	ReadonlyEnforcementNone ReadonlyEnforcement = "none"
)

// WeakerThan is true only for "none" against "os"; a helper must not give a child a weaker guarantee.
func (e ReadonlyEnforcement) WeakerThan(other ReadonlyEnforcement) bool {
	return e == ReadonlyEnforcementNone && other == ReadonlyEnforcementOS
}

// ProfileView is a profile resolved where a task would run; built per stage, never stored.
type ProfileView struct {
	ID                  ProfileID
	Title               string
	Command             string
	CommandSource       CommandSource
	RuntimeContext      RuntimeContext
	Available           bool
	UnavailableReason   string
	ReadonlyEnforcement ReadonlyEnforcement
}

// DefaultProfileID is the builtin profile: no command, so it runs where attached.
const DefaultProfileID ProfileID = "default"

// BuiltinProfiles returns the builtin layer; a same-id configured profile replaces it whole.
func BuiltinProfiles() []Profile {
	return []Profile{{
		ID:           DefaultProfileID,
		Title:        "Default",
		Instructions: "Help with the request you are given: study the project as far as it needs and answer with concrete, checked findings.",
	}}
}

// Registry is the immutable set of profiles. It holds roles only; executors are decided per task.
type Registry struct {
	entries map[ProfileID]Profile
	// lowercased ids for @mention lookup
	byLower map[string]ProfileID
}

// BuildRegistry folds builtin, global, project; a later same id replaces the earlier whole, not by field.
// Errors on a duplicate id within a layer or an id unsafe as a directory name.
func BuildRegistry(builtin, global, project []Profile) (*Registry, error) {
	reg := &Registry{entries: map[ProfileID]Profile{}}
	for _, layer := range [][]Profile{global, project} {
		if err := foldLayer(reg.entries, layer); err != nil {
			return nil, err
		}
	}
	builtins := map[ProfileID]Profile{}
	if err := foldLayer(builtins, builtin); err != nil {
		return nil, err
	}
	// A configured id differing from a builtin only in case replaces it: the user never wrote the builtin.
	for id, b := range builtins {
		if !containsIDIgnoringCase(reg.entries, id) {
			reg.entries[id] = b
		}
	}

	byLower := make(map[string]ProfileID, len(reg.entries))
	for id := range reg.entries {
		lower := strings.ToLower(string(id))
		if existing, collide := byLower[lower]; collide && existing != id {
			return nil, fmt.Errorf("assistants: profile ids %q and %q collide once case-normalized — @mention resolution would be ambiguous", existing, id)
		}
		byLower[lower] = id
	}
	reg.byLower = byLower
	return reg, nil
}

func foldLayer(entries map[ProfileID]Profile, layer []Profile) error {
	seen := make(map[ProfileID]bool, len(layer))
	for _, p := range layer {
		if seen[p.ID] {
			return fmt.Errorf("assistants: duplicate profile id %q within one layer", p.ID)
		}
		seen[p.ID] = true
		if !profileIDSafe(string(p.ID)) {
			return fmt.Errorf("assistants: profile id %q is not safe for use as a path component", p.ID)
		}
		entries[p.ID] = p
	}
	return nil
}

func containsIDIgnoringCase(entries map[ProfileID]Profile, id ProfileID) bool {
	for existing := range entries {
		if strings.EqualFold(string(existing), string(id)) {
			return true
		}
	}
	return false
}

// Resolve finds a profile by case-insensitive id (a mention names a role, not a task).
// Unknown is ok=false, not an error; a nil Registry resolves nothing.
func (r *Registry) Resolve(mention string) (ProfileID, bool) {
	if r == nil {
		return "", false
	}
	id, ok := r.byLower[strings.ToLower(mention)]
	return id, ok
}

// List returns profiles sorted by id.
func (r *Registry) List() []Profile {
	ids := make([]string, 0, len(r.entries))
	for id := range r.entries {
		ids = append(ids, string(id))
	}
	slices.Sort(ids)
	out := make([]Profile, 0, len(ids))
	for _, id := range ids {
		out = append(out, r.entries[ProfileID(id)])
	}
	return out
}

// Get returns a profile; a task's snapshot is a copy of it.
func (r *Registry) Get(id ProfileID) (Profile, bool) {
	p, ok := r.entries[id]
	return p, ok
}

// The id becomes a workspace directory name, so the charset is restricted.
func profileIDSafe(id string) bool {
	if id == "" || id == "." || id == ".." {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}
