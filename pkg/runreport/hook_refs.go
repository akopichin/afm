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

// hookRefsFile is where a run keeps the secret references of its hooks, never their values. A plain flow file is
// the only declaration of its hooks and is not stored with the run, so the references are what lets a report mask
// a title the way the live run did.
const hookRefsFile = "hook-secret-refs.json"

type hookRefs struct {
	Refs []lifecyclehooks.SecretRef `json:"refs"`
}

// WriteHookRefs records the secret references of hooks in runDir.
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

// readHookRefs returns the references a run recorded; none for a run from before the record or an unreadable one.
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
