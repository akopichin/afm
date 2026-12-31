package budget

import "fmt"

// OverrideKind is a scope's runtime override state.
type OverrideKind string

const (
	OverrideNone      OverrideKind = "none"
	OverrideLimit     OverrideKind = "limit"
	OverrideUnlimited OverrideKind = "unlimited"
)

// Override replaces a scope's budget as a whole; "unlimited" removes even a profile or YAML limit.
type Override struct {
	Kind OverrideKind `json:"kind"`
	Spec Spec         `json:"spec,omitzero"`
}

// Validate: Spec is present exactly when Kind is limit.
func (o Override) Validate() error {
	switch o.Kind {
	case "", OverrideNone, OverrideUnlimited: // zero value means no override
		if o.Spec != (Spec{}) {
			return fmt.Errorf("override %q must not carry a spec", o.Kind)
		}
		return nil
	case OverrideLimit:
		return o.Spec.Validate()
	}
	return fmt.Errorf("unknown override kind %q (want none, limit or unlimited)", o.Kind)
}

// UnmarshalJSON is strict and validates the kind/spec pair.
func (o *Override) UnmarshalJSON(data []byte) error {
	if _, err := decodeObject(data, "kind", "spec"); err != nil {
		return fmt.Errorf("override: %w", err)
	}
	type plain Override
	var in plain
	if err := strictUnmarshal(data, &in); err != nil {
		return fmt.Errorf("override: %w", err)
	}
	out := Override(in)
	if out.Kind == OverrideLimit {
		out.Spec = out.Spec.Normalize()
	}
	if err := out.Validate(); err != nil {
		return err
	}
	*o = out
	return nil
}

// Source says where a base budget comes from.
type Source string

const (
	SourceDeclaration Source = "declaration"
	SourceProfile     Source = "profile"
	SourceRequest     Source = "request"
	SourceNone        Source = "none"
)

// ResolveBase: explicit replaces the profile default; the engine relabels request budgets SourceRequest.
func ResolveBase(explicit, profileDefault *Spec) (*Spec, Source) {
	switch {
	case explicit != nil:
		c := explicit.Normalize()
		return &c, SourceDeclaration
	case profileDefault != nil:
		c := profileDefault.Normalize()
		return &c, SourceProfile
	}
	return nil, SourceNone
}

// Effective applies an override; nil means no own limit.
func Effective(base *Spec, o Override) *Spec {
	switch o.Kind {
	case OverrideLimit:
		c := o.Spec.Normalize()
		return &c
	case OverrideUnlimited:
		return nil
	}
	if base == nil {
		return nil
	}
	c := base.Normalize()
	return &c
}
