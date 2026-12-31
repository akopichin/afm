package server

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	implbus "github.com/akopichin/afm-engine/testkit/orchestrator/bus"
	implstate "github.com/akopichin/afm-engine/testkit/state"
	"github.com/akopichin/afm/internal/testenv"
)

// The answer can change between two calls, like a registry-backed provider.
type versionedStageProvider struct {
	mu      sync.Mutex
	configs map[string]StageConfig
}

func (p *versionedStageProvider) StageConfigs() map[string]StageConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[string]StageConfig, len(p.configs))
	for k, v := range p.configs {
		out[k] = v
	}
	return out
}

func (p *versionedStageProvider) set(configs map[string]StageConfig) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.configs = configs
}

func TestStageView_BuiltFromRegistryProvider(t *testing.T) {
	provider := &versionedStageProvider{configs: map[string]StageConfig{testStageID: {Buttons: []string{"v1"}}}}
	srv := newTestServer(t, Config{Stages: provider})

	first := decodeStatus(t, srv)
	if len(first.Stages) != 1 || len(first.Stages[0].Buttons) != 1 || first.Stages[0].Buttons[0] != "v1" {
		t.Fatalf("first read: Stages = %+v, want buttons [v1]", first.Stages)
	}

	provider.set(map[string]StageConfig{testStageID: {Buttons: []string{"v2"}}})

	second := decodeStatus(t, srv)
	if len(second.Stages) != 1 || len(second.Stages[0].Buttons) != 1 || second.Stages[0].Buttons[0] != "v2" {
		t.Fatalf("second read: Stages = %+v, want buttons [v2] (provider must be re-read, not cached from construction)", second.Stages)
	}
}

// DisplayOrder must not reorder the ids slice it was given.
func TestTopoOrder_StableAcrossRevisions(t *testing.T) {
	ids := []string{"a", "b", "c"}
	idsCopy := append([]string(nil), ids...)

	revision1 := map[string]StageConfig{
		"a": {},
		"b": {DependsOn: []string{"a"}},
		"c": {DependsOn: []string{"b"}},
	}
	// DisplayOrder does not consult Buttons.
	revision2 := map[string]StageConfig{
		"a": {Buttons: []string{"extra"}},
		"b": {DependsOn: []string{"a"}, AutoApprove: true},
		"c": {DependsOn: []string{"b"}, Interactive: true},
	}

	order1 := DisplayOrder(ids, revision1)
	order2 := DisplayOrder(ids, revision2)
	if len(order1) != len(order2) {
		t.Fatalf("order1 = %v, order2 = %v: different lengths", order1, order2)
	}
	for i := range order1 {
		if order1[i] != order2[i] {
			t.Fatalf("DisplayOrder not stable across revisions: order1 = %v, order2 = %v", order1, order2)
		}
	}
	for i := range ids {
		if ids[i] != idsCopy[i] {
			t.Fatalf("DisplayOrder mutated its ids input: got %v, want %v", ids, idsCopy)
		}
	}
}

// One response must come from one StageConfigs() call, even while the version keeps changing.
func TestStatusRead_NeverMixesTwoGraphVersions(t *testing.T) {
	const stageCount = 12
	ids := make([]string, stageCount)
	for i := range ids {
		ids[i] = fmt.Sprintf("s%02d", i)
	}

	var version atomic.Int64
	version.Store(1)
	provider := versionTaggedProvider{ids: ids, version: &version}

	runDir := t.TempDir()
	store, err := implstate.Open(runDir, ids)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	srv := New(Config{
		RedactSecrets: testenv.RedactSecrets,
		RunDir:        runDir,
		Store:         store,
		UIBus:         implbus.NewUIBus(),
		Stages:        provider,
	})
	srv.useFakes(fakeStageActions{}, nil)

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			version.Add(1)
		}
	})
	defer func() {
		close(stop)
		wg.Wait()
	}()

	for i := 0; i < 200; i++ {
		resp := decodeStatus(t, srv)
		if len(resp.Stages) != stageCount {
			t.Fatalf("round %d: got %d stages, want %d", i, len(resp.Stages), stageCount)
		}
		want := resp.Stages[0].Buttons
		for _, sv := range resp.Stages {
			if len(sv.Buttons) != 1 || len(want) != 1 || sv.Buttons[0] != want[0] {
				t.Fatalf("round %d: mixed versions in one response: %+v", i, resp.Stages)
			}
		}
	}
}

// Reading once per stage would leak two version tags into one response.
type versionTaggedProvider struct {
	ids     []string
	version *atomic.Int64
}

func (p versionTaggedProvider) StageConfigs() map[string]StageConfig {
	tag := fmt.Sprintf("v%d", p.version.Load())
	out := make(map[string]StageConfig, len(p.ids))
	for _, id := range p.ids {
		out[id] = StageConfig{Buttons: []string{tag}}
	}
	return out
}
