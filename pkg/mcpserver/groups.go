package mcpserver

import (
	"fmt"
	"slices"
	"strings"
)

// Group is a set of MCP tools. Reading is always on; the others are opted into one by one.
type Group string

const (
	GroupReply  Group = "reply"
	GroupStages Group = "stages"
	// Approves only the revision a client read; never falls back to legacy approve.
	GroupApprove Group = "approve"
	GroupBudget  Group = "budget"
)

var knownGroups = []Group{GroupReply, GroupStages, GroupApprove, GroupBudget}

// The zero value is read-only.
type Groups struct {
	enabled map[Group]bool
}

// Cannot be combined with write groups.
const readOnlyKeyword Group = "read"

func AllGroups() Groups {
	g := Groups{enabled: map[Group]bool{}}
	for _, name := range knownGroups {
		g.enabled[name] = true
	}
	return g
}

// Every permission has to be named; defaulting to all is the CLI's choice. Empty or "read" means read-only.
func ParseGroups(csv string) (Groups, error) {
	var names []Group
	for _, raw := range strings.Split(csv, ",") {
		if name := Group(strings.TrimSpace(raw)); name != "" {
			names = append(names, name)
		}
	}
	g := Groups{enabled: map[Group]bool{}}
	if slices.Contains(names, readOnlyKeyword) {
		if len(names) != 1 {
			return Groups{}, fmt.Errorf("%q cannot be combined with other MCP permission groups", readOnlyKeyword)
		}
		return g, nil
	}
	for _, name := range names {
		if !slices.Contains(knownGroups, name) {
			return Groups{}, fmt.Errorf("unknown MCP permission group %q (allowed: %s, or read)", name, joinGroups(knownGroups))
		}
		g.enabled[name] = true
	}
	return g, nil
}

func (g Groups) Has(name Group) bool { return g.enabled[name] }

func (g Groups) Names() []Group {
	var names []Group
	for _, name := range knownGroups {
		if g.enabled[name] {
			names = append(names, name)
		}
	}
	return names
}

func joinGroups(groups []Group) string {
	names := make([]string, len(groups))
	for i, g := range groups {
		names[i] = string(g)
	}
	return strings.Join(names, ", ")
}
