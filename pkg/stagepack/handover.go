package stagepack

import (
	"encoding/json"
	"fmt"
)

const handoverVersion = 1

// handover is a resolution as HandOver writes it for another afm process.
type handover struct {
	Version int           `json:"version"`
	Flow    []byte        `json:"flow"`
	Packs   []PackRecord  `json:"packs"`
	Stages  []StageRecord `json:"stages,omitempty"`
	// Expanded is Resolved.expanded: a continued run may have it without any stage that uses a pack.
	Expanded  bool            `json:"expanded,omitempty"`
	Libraries []LibraryRecord `json:"libraries,omitempty"`
	// Continued is the run the flow was expanded to continue, nil for a new run.
	Continued *handedRun `json:"continued,omitempty"`
}

// handedRun is a continuation as HandOver writes it, with the changes the process that expanded the flow found.
type handedRun struct {
	RunDir   string        `json:"run_dir"`
	Recorded []PackRecord  `json:"recorded"`
	Stages   []StageRecord `json:"stages"`
	Bound    bool          `json:"bound,omitempty"`
	Changes  []Change      `json:"changes,omitempty"`
}

// HandOver writes r and the changes Changes found for the container of a Docker run, which takes it (Options.Handed)
// instead of resolving the packs: no source is reached there. nil for a flow without packs, read there as written.
func HandOver(r Resolved, changes []Change) ([]byte, error) {
	if len(r.Packs) == 0 && !r.expanded {
		return nil, nil
	}
	h := handover{Version: handoverVersion, Flow: r.data, Packs: r.Packs, Stages: r.Stages, Expanded: r.expanded, Libraries: r.Libraries}
	if c := r.continued; c != nil {
		h.Continued = &handedRun{RunDir: c.runDir, Recorded: c.recorded, Stages: c.stages, Bound: c.unrecorded, Changes: changes}
	}
	return json.Marshal(h)
}

// takeOver is the resolution of the flow at flowPath that HandOver wrote as data. The packs are read from the snapshot
// directories the flow was expanded with, which the container mounts at the same path; nothing is resolved or fetched.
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
