package main

import (
	implexecutor "github.com/akopichin/afm-engine/testkit/executor"
	orchestrator "github.com/akopichin/afm/contracts/control"

	"github.com/akopichin/afm/contracts/state"

	sideagent "github.com/akopichin/afm/contracts/assistant"

	"context"
	"testing"
	"time"

	"github.com/akopichin/afm-engine/testkit/engine"
	implorchestrator "github.com/akopichin/afm-engine/testkit/orchestrator"
	implsideagent "github.com/akopichin/afm-engine/testkit/sideagent"
	"github.com/akopichin/afm/contracts/agentcomm"
)

func TestSideAgentMesh_ClosedThreadReleasesWait(t *testing.T) {
	runner := &meshSideRunner{started: make(chan struct{}, 1), release: make(chan struct{}), answer: "answer"}
	orch, store := meshSideHarness(t, runner)
	mesh := implorchestrator.DomainsOf(orch).Mesh
	msg, err := mesh.SendFromAgent(context.Background(), orchestrator.SendRequest{OperationID: "side-closed-source", Sender: "user", Recipients: []agentcomm.ParticipantID{mesh.SideAgentParticipantID()}, Kind: agentcomm.MessageKindMessage, Body: "question", OriginStage: "impl", Actor: state.Actor{Kind: "user"}})
	if err != nil {
		t.Fatal(err)
	}
	<-runner.started
	wait, err := implorchestrator.DomainsOf(orch).MeshWaits.Wait(context.Background(), orchestrator.WaitRequest{
		OperationID: "side-closed-wait", Waiter: "user",
		Condition: agentcomm.WaitCondition{Kind: agentcomm.WaitOnReplyTo, MessageID: msg.MessageID},
		Actor:     state.Actor{Kind: "user"},
	})
	if err != nil || wait.Status != agentcomm.WaitPending {
		t.Fatalf("pending reply wait = %+v, %v", wait, err)
	}
	if err := mesh.CloseThread(context.Background(), orchestrator.CloseThreadRequest{OperationID: "side-close-thread", ThreadID: msg.ThreadID, Actor: state.Actor{Kind: "user"}}); err != nil {
		t.Fatal(err)
	}
	close(runner.release)
	waitSideMesh(t, func() bool {
		return store.Snapshot().Assistants.Mesh.Receipts[msg.MessageID][mesh.SideAgentParticipantID()] == agentcomm.DeliveryUndeliverable
	})
	if n := sideReplyCount(store.Snapshot(), msg.MessageID); n != 0 {
		t.Fatalf("linked results = %d in closed thread", n)
	}
	if got := store.Snapshot().Assistants.Mesh.Waits[wait.WaitID].Status; got != agentcomm.WaitCancelled {
		t.Fatalf("reply wait after closed thread = %s, want cancelled", got)
	}
	ui := meshActions{engine.MeshOf(orch)}
	threadPage, err := ui.Thread(context.Background(), string(msg.ThreadID), 0, 100)
	if err != nil || !threadPage.SideAgentFailedIDs[msg.MessageID] {
		t.Fatalf("human thread read lost durable side failure: %+v, %v", threadPage, err)
	}
	stagePage, err := ui.StageMessages(context.Background(), "impl", 0, 100)
	if err != nil || !stagePage.SideAgentFailedIDs[msg.MessageID] {
		t.Fatalf("human stage read lost durable side failure: %+v, %v", stagePage, err)
	}
}

// A passive result whose side turn was cut off by a restart is closed as undeliverable, and the dashboard
// adapter must not show it as a failed side answer.
func TestSideAgentMesh_PassiveOrphanIsNotProjectedAsFailedAnswer(t *testing.T) {
	orch, store := newSideMeshOrch(t)
	mesh := implorchestrator.DomainsOf(orch).Mesh
	mesh.SetSideAgentAvailable(true)
	source, err := mesh.SendFromAgent(context.Background(), orchestrator.SendRequest{
		OperationID: "side-passive-orphan", Sender: "stage:impl", Recipients: []agentcomm.ParticipantID{mesh.SideAgentParticipantID()},
		Kind: agentcomm.MessageKindResult, Body: "passive result", AutoResult: true, Actor: state.Actor{Kind: "system"},
	})
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	sideStore, err := implsideagent.Open(root, "side-test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sideStore.Append(sideagent.EventTurnAccepted, "passive-orphan", sideagent.TurnAcceptedData{
		Message: "passive result", ClientMessageID: "mesh:" + string(source.MessageID), SourceMessageID: string(source.MessageID),
		SourceThreadID: string(source.ThreadID), SourceSenderID: "stage:impl",
	}); err != nil {
		t.Fatal(err)
	}
	if err := sideStore.Close(); err != nil {
		t.Fatal(err)
	}
	sideStore, err = implsideagent.Open(root, "side-test") // recovers the accepted turn as interrupted
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sideStore.Close() })
	mgr := newStartedSideManager(implsideagent.Config{Store: sideStore, Command: "codex", NewExecutor: func(implexecutor.Config) implsideagent.AgentRunner {
		t.Error("passive orphan was rerun")
		return nil
	}})
	bridge := engine.StartAssistantMesh(orch, mgr)
	bridge.CloseInput()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !bridge.Drain(ctx) || !mgr.Drain(ctx) {
		t.Fatal("orphan reconciliation did not settle")
	}
	if got := store.Snapshot().Assistants.Mesh.Receipts[source.MessageID][mesh.SideAgentParticipantID()]; got != agentcomm.DeliveryUndeliverable {
		t.Fatalf("passive orphan receipt = %s, want undeliverable", got)
	}
	page, err := (meshActions{orch: engine.MeshOf(orch)}).StageMessages(context.Background(), "impl", 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 1 || page.Messages[0].ID != source.MessageID {
		t.Fatalf("stage Mesh messages = %+v, want passive source", page.Messages)
	}
	if page.SideAgentFailedIDs[source.MessageID] {
		t.Fatal("passive orphan was projected as a failed side answer")
	}
}
