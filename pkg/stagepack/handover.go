package stagepack

import (
	"encoding/json"
	"fmt"
)

const handoverVersion = 1

type handover struct {
	Version int           `json:"version"`
	Flow    []byte        `json:"flow"`
	Packs   []PackRecord  `json:"packs"`
	Stages  []StageRecord `json:"stages,omitempty"`
	// A continued run may be expanded without any stage that uses a pack.
	Expanded  bool            `json:"expanded,omitempty"`
	Libraries []LibraryRecord `json:"libraries,omitempty"`
	// nil for a new run.
	Continued *handedRun `json:"continued,omitempty"`
}

type handedRun struct {
	RunDir   string        `json:"run_dir"`
	Recorded []PackRecord  `json:"recorded"`
	Stages   []StageRecord `json:"stages"`
	Bound    bool          `json:"bound,omitempty"`
	Changes  []Change      `json:"changes,omitempty"`
}

// The container runs the flow the host read (Options.Handed) and reaches no pack source.
func HandOver(r Resolved, changes []Change) ([]byte, error) {
	h := handover{Version: handoverVersion, Flow: r.data, Packs: r.Packs, Stages: r.Stages, Expanded: r.expanded, Libraries: r.Libraries}
	if c := r.continued; c != nil {
		h.Continued = &handedRun{RunDir: c.runDir, Recorded: c.recorded, Stages: c.stages, Bound: c.unrecorded, Changes: changes}
	}
	return json.Marshal(h)
}

// Reads packs from the snapshot directories the container mounts at the same path; resolves and fetches nothing.
func takeOver(flowPath string, data []byte) (Resolved, error) {
	var h handover
	if err := json.Unmarshal(data, &h); err != nil {
		return Resolved{}, fmt.Errorf("read the expanded flow handed to the container: %w", err)
	}
	if h.Version != handoverVersion {
		return Resolved{}, fmt.Errorf("the expanded flow handed to the container has version %d, this afm reads version %d: the image's afm differs from the host's", h.Version, handoverVersion)
	}
	packs := make([]Pack, len(h.Packs))
	for i, rec := range h.Packs {
		p, err := loadSnapshot(rec.Snapshot.Dir)
		if err == nil && p.Snapshot.SHA256 != rec.Snapshot.SHA256 {
			err = fmt.Errorf("it holds content sha256:%.12s", p.Snapshot.SHA256)
		}
		if err != nil {
			return Resolved{}, fmt.Errorf("stage pack %s: the snapshot the flow was expanded on cannot be read at %s: %w", describePack(rec), rec.Snapshot.Dir, err)
		}
		p.Commit = rec.Commit
		packs[i] = p
	}
	layer, err := joinLayers(packs)
	if err != nil {
		return Resolved{}, err
	}
	r := Resolved{FlowPath: flowPath, Packs: h.Packs, Stages: h.Stages, Libraries: h.Libraries, data: h.Flow, expanded: h.Expanded || len(h.Stages) > 0, layer: layer}
	if run := h.Continued; run != nil {
		r.continued = &continuation{runDir: run.RunDir, recorded: run.Recorded, records: h.Packs, packs: packs, stages: run.Stages, libraries: h.Libraries, unrecorded: run.Bound, handed: run.Changes, takenOver: true}
	}
	return r, nil
}
