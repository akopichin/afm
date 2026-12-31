package runreport

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/akopichin/afm/contracts/fsutil"
	"github.com/akopichin/afm/contracts/lifecyclehooks"
)

// Secret references of hooks, never values: a plain flow file is not stored with the run, so a report needs them.
const hookRefsFile = "hook-secret-refs.json"

type hookRefs struct {
	Refs []lifecyclehooks.SecretRef `json:"refs"`
}

func WriteHookRefs(runDir string, hooks []lifecyclehooks.RegisteredHook) error {
	var refs []lifecyclehooks.SecretRef
	for _, h := range hooks {
		for _, ref := range h.Hook.Env {
			refs = append(refs, ref)
		}
	}
	slices.SortFunc(refs, cmp.Compare[lifecyclehooks.SecretRef])
	data, err := json.Marshal(hookRefs{Refs: slices.Compact(refs)})
	if err != nil {
		return fmt.Errorf("encode hook references: %w", err)
	}
	return fsutil.AtomicWriteFile(filepath.Join(runDir, hookRefsFile), data, 0o600)
}

// None for an old or unreadable record.
func readHookRefs(runDir string) []lifecyclehooks.SecretRef {
	data, err := os.ReadFile(filepath.Join(runDir, hookRefsFile)) //nolint:gosec // a fixed name inside the run directory
	if err != nil {
		return nil
	}
	var recorded hookRefs
	if json.Unmarshal(data, &recorded) != nil {
		return nil
	}
	return recorded.Refs
}
