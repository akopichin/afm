package assistants

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// DepthSource называет слой, давший max_depth.
type DepthSource string

const (
	DepthSourceDefault DepthSource = "default"
	DepthSourceGlobal  DepthSource = "global"
	DepthSourceProject DepthSource = "project"
	DepthSourceFlow    DepthSource = "flow"
)

// defaultMaxDepth действует, если слои не задали глубину.
const defaultMaxDepth = 3

// DepthPolicy: max_depth, его источник и хеш входов; хеш в журнале отличает задачи старой политики.
type DepthPolicy struct {
	MaxDepth int
	Source   DepthSource
	Revision string
}

// ResolveDepth: flow > project > global > дефолт, это не min(). nil: слой не настроен; 0: помощников не создавать.
func ResolveDepth(global, project, flow *int) (DepthPolicy, error) {
	for _, v := range []*int{global, project, flow} {
		if v != nil && *v < 0 {
			return DepthPolicy{}, fmt.Errorf("assistants: max_depth must be >= 0, got %d", *v)
		}
	}

	maxDepth := defaultMaxDepth
	source := DepthSourceDefault
	switch {
	case flow != nil:
		maxDepth, source = *flow, DepthSourceFlow
	case project != nil:
		maxDepth, source = *project, DepthSourceProject
	case global != nil:
		maxDepth, source = *global, DepthSourceGlobal
	default:
	}

	return DepthPolicy{
		MaxDepth: maxDepth,
		Source:   source,
		Revision: depthRevision(global, project, flow),
	}, nil
}

// Детерминирован: одни и те же входы дают одну ревизию в любом процессе.
func depthRevision(global, project, flow *int) string {
	format := func(v *int) string {
		if v == nil {
			return "nil"
		}
		return fmt.Sprintf("%d", *v)
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("v1|global=%s|project=%s|flow=%s",
		format(global), format(project), format(flow))))
	return hex.EncodeToString(sum[:])
}
