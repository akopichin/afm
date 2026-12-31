package accounting

import "testing"

func TestTotals_NoDoubleCountingAcrossTree(t *testing.T) {
	r := NewResolver(PricingConfig{})
	l := &Ledger{}

	root := BuildTaskRecord(r, obsGLM(), TaskMeta{TaskID: "root", RootStageID: "impl"}, "check", "")
	child := BuildTaskRecord(r, obsMemory(), TaskMeta{TaskID: "child", RootStageID: "impl", ParentTaskID: "root"}, "check", "")
	grandchild := BuildTaskRecord(r, obsGLM(), TaskMeta{TaskID: "grandchild", RootStageID: "impl", ParentTaskID: "child"}, "check", "")
	sibling := BuildTaskRecord(r, obsMemory(), TaskMeta{TaskID: "sibling", RootStageID: "impl", ParentTaskID: "root"}, "check", "")
	for _, rec := range []UsageRecord{root, child, grandchild, sibling} {
		if rec.EstimatedCostUSD <= 0 {
			t.Fatalf("fixture must price > 0 to be meaningful: %+v", rec)
		}
		l.Add(rec)
	}

	want := root.EstimatedCostUSD + child.EstimatedCostUSD + grandchild.EstimatedCostUSD + sibling.EstimatedCostUSD
	got := l.RunSummary().CostUSD
	if got != want {
		t.Fatalf("RunSummary().CostUSD = %v, want %v (each of the 4 invocations counted exactly once regardless of tree depth)", got, want)
	}

	// depth > 2 must not lose or duplicate the grandchild
	parentOf := map[string]string{"child": "root", "grandchild": "child", "sibling": "root"}
	costs := ComputeTaskCosts(l.Records(), parentOf)
	rootCost, ok := costs["root"]
	if !ok {
		t.Fatal("root missing from ComputeTaskCosts result")
	}
	if diff := rootCost.SubtreeCostUSD - want; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("root.SubtreeCostUSD = %v, want %v (own + child + grandchild + sibling)", rootCost.SubtreeCostUSD, want)
	}

	// map order changes float addition order, hence the tolerance
	var sumOfOwn float64
	for _, tc := range costs {
		sumOfOwn += tc.OwnCostUSD
	}
	if diff := sumOfOwn - want; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("sum of every task's OwnCostUSD = %v, want %v (== run total, independent of depth)", sumOfOwn, want)
	}
}

func TestTotals_ReplayDoesNotRecountInvocation(t *testing.T) {
	dir := t.TempDir()
	r := NewResolver(PricingConfig{})

	store1, err := Open(dir, r)
	if err != nil {
		t.Fatalf("Open (first process): %v", err)
	}
	if err := store1.AppendTask(obsGLM(), TaskMeta{TaskID: "t1", RootStageID: "impl"}, "check", ""); err != nil {
		t.Fatalf("AppendTask: %v", err)
	}
	wantCost := store1.Snapshot().RunSummary().CostUSD
	if wantCost <= 0 {
		t.Fatal("fixture must price > 0 to be meaningful")
	}
	if err := store1.Close(); err != nil {
		t.Fatalf("Close (first process): %v", err)
	}

	store2, err := Open(dir, r)
	if err != nil {
		t.Fatalf("Open (replay/restart): %v", err)
	}
	defer store2.Close()

	snap := store2.Snapshot()
	if n := len(snap.Records()); n != 1 {
		t.Fatalf("replay produced %d records, want exactly 1 (no recount of the already-recorded invocation)", n)
	}
	if got := snap.RunSummary().CostUSD; got != wantCost {
		t.Fatalf("RunSummary().CostUSD after replay = %v, want %v (unchanged — replay must not recount)", got, wantCost)
	}

	// the replayed ledger must still accept appends
	if err := store2.AppendTask(obsMemory(), TaskMeta{TaskID: "t2", RootStageID: "impl"}, "check", ""); err != nil {
		t.Fatalf("AppendTask after replay: %v", err)
	}
	final := store2.Snapshot()
	if n := len(final.Records()); n != 2 {
		t.Fatalf("got %d records after one post-replay append, want 2", n)
	}
	if got, want := final.RunSummary().CostUSD, wantCost+obsRecordCost(r, obsMemory()); got != want {
		t.Fatalf("RunSummary().CostUSD after post-replay append = %v, want %v", got, want)
	}
}

func obsRecordCost(r *Resolver, obs Observation) float64 {
	return BuildRecord(r, obs, "impl", "check", "").EstimatedCostUSD
}

func TestTotals_SideAgentNamespaceSeparate(t *testing.T) {
	const sideAgentAcctLabel = "side" // same value as sideAgentAcctLabel in cmd/afm/run_side_agent.go

	r := NewResolver(PricingConfig{})
	l := &Ledger{}
	sideRec := BuildRecord(r, obsGLM(), sideAgentAcctLabel, sideAgentAcctLabel, "")
	stageTaskRec := BuildTaskRecord(r, obsMemory(), TaskMeta{TaskID: "t1", RootStageID: "impl"}, "check", "")
	l.Add(sideRec)
	l.Add(stageTaskRec)

	costs := ComputeTaskCosts(l.Records(), nil)
	if _, ok := costs[sideAgentAcctLabel]; ok {
		t.Fatal("side agent's stage_id must never be picked up as a task id in ComputeTaskCosts")
	}
	if len(costs) != 1 {
		t.Fatalf("got %d task costs, want exactly 1 (only the real stage task)", len(costs))
	}

	byStage := l.SummaryByStage()
	sideSummary, ok := byStage[sideAgentAcctLabel]
	if !ok {
		t.Fatal("side agent namespace missing from SummaryByStage")
	}
	implSummary, ok := byStage["impl"]
	if !ok {
		t.Fatal("impl stage missing from SummaryByStage")
	}
	if sideSummary.CostUSD != sideRec.EstimatedCostUSD {
		t.Fatalf("side bucket cost = %v, want %v (only the side-agent record)", sideSummary.CostUSD, sideRec.EstimatedCostUSD)
	}
	if implSummary.CostUSD != stageTaskRec.EstimatedCostUSD {
		t.Fatalf("impl bucket cost = %v, want %v (only the stage task record, not polluted by side agent cost)", implSummary.CostUSD, stageTaskRec.EstimatedCostUSD)
	}

	want := sideRec.EstimatedCostUSD + stageTaskRec.EstimatedCostUSD
	if got := l.RunSummary().CostUSD; got != want {
		t.Fatalf("RunSummary().CostUSD = %v, want %v (side + stage task, each counted once)", got, want)
	}
}

func TestTotals_UnpricedShownAsUnknownNotZero(t *testing.T) {
	r := NewResolver(PricingConfig{})
	unknownModel := Observation{Metered: true, Channel: "claude-cli", Model: "totally-unknown-model"}

	rec := BuildTaskRecord(r, unknownModel, TaskMeta{TaskID: "t1", RootStageID: "impl"}, "check", "")
	if rec.Priced {
		t.Fatal("fixture must be unpriced to be meaningful")
	}
	if rec.EstimatedCostUSD != 0 {
		t.Fatalf("sanity: unpriced record's raw float is the zero value, got %v", rec.EstimatedCostUSD)
	}

	if got := FormatUSD(rec.EstimatedCostUSD, rec.Priced); got == "$0.0000" || got == "$0.00" {
		t.Fatalf("FormatUSD rendered an unpriced record as zero money: %q", got)
	} else if got != "—" {
		t.Fatalf("FormatUSD(unpriced) = %q, want the unknown marker %q", got, "—")
	}

	costs := ComputeTaskCosts([]UsageRecord{rec}, nil)
	tc, ok := costs["t1"]
	if !ok {
		t.Fatal("t1 missing from task costs")
	}
	if tc.OwnCostUSD != 0 {
		t.Fatalf("OwnCostUSD = %v, want 0 (no known price)", tc.OwnCostUSD)
	}

	l := &Ledger{}
	l.Add(rec)
	display := DisplayCost(l.RunSummary())
	if display == "$0.0000" || display == "$0.00" {
		t.Fatalf("DisplayCost rendered an all-unpriced group as zero money: %q", display)
	}
	if display != "—" {
		t.Fatalf("DisplayCost(all-unpriced) = %q, want the unknown marker %q", display, "—")
	}
}
