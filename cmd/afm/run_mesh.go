package main

import (
	implorchestrator "github.com/akopichin/afm-engine/engine/inspection/orchestrator"
	"github.com/akopichin/afm/contracts/state"

	"context"
	"slices"

	"github.com/akopichin/afm-engine/engine"
	"github.com/akopichin/afm-engine/host"
	"github.com/akopichin/afm/contracts/agentcomm"
	"github.com/akopichin/afm/contracts/assistants"
	orchestrator "github.com/akopichin/afm/contracts/control"
	"github.com/akopichin/afm/pkg/server"
)

// Every call is the human operator: the identity is fixed, never derived from the HTTP request.
type meshActions struct{ orch engine.Mesh }

// Wired unconditionally: the Service itself rejects requests when collaboration is disabled.
func meshServerActions(orch engine.Mesh) server.MeshActions {
	return meshActions{orch}
}

var meshUIActor = state.Actor{Kind: "user"}

const meshUIParticipant = agentcomm.UserParticipantID

func (a meshActions) ListParticipants(ctx context.Context) ([]agentcomm.Participant, error) {
	page, err := a.orch.ListParticipants(ctx, orchestrator.ListParticipantsRequest{Actor: meshUIActor})
	if err != nil {
		return nil, err
	}
	return page.Participants, nil
}

// "user" is the run owner, so ListThreads returns every thread, not only those naming it as a Member.
func (a meshActions) Threads(ctx context.Context) (orchestrator.ThreadPage, error) {
	return a.orch.ListThreads(ctx, orchestrator.ListThreadsRequest{Participant: meshUIParticipant, Actor: meshUIActor})
}

// The human must be a member of a thread opened here, or the UI composer could not send into it.
func (a meshActions) OpenThread(ctx context.Context, requestID string, req server.MeshOpenThreadRequest) (agentcomm.Thread, error) {
	members := host.ToParticipantIDs(req.Members)
	if !slices.Contains(members, meshUIParticipant) {
		members = append([]agentcomm.ParticipantID{meshUIParticipant}, members...)
	}
	return a.orch.OpenThread(ctx, orchestrator.OpenThreadRequest{
		OperationID: requestID, Title: req.Title, Scope: agentcomm.Scope(req.Scope),
		Members: members, MaxMessages: req.MaxMessages, OriginStage: req.OriginStage, Actor: meshUIActor,
	})
}

func (a meshActions) CloseThread(ctx context.Context, requestID, threadID string) error {
	return a.orch.CloseThread(ctx, orchestrator.CloseThreadRequest{
		OperationID: requestID, ThreadID: agentcomm.ThreadID(threadID), Actor: meshUIActor,
	})
}

func (a meshActions) UpdateThreadTitle(ctx context.Context, requestID, threadID string, req server.MeshTopicRequest) (orchestrator.UpdateThreadTitleReceipt, error) {
	return a.orch.UpdateThreadTitle(ctx, orchestrator.UpdateThreadTitleRequest{
		OperationID: requestID, ThreadID: agentcomm.ThreadID(threadID), Title: req.Title,
		ExpectedTitleSeq: req.ExpectedTitleSeq, Actor: meshUIActor,
	})
}

// Without a thread it uses or opens the conversation of exactly those recipients; a request id retry replays.
func (a meshActions) Send(ctx context.Context, requestID string, req server.MeshUserSendRequest) (server.MeshSendReceipt, error) {
	var inReplyTo *agentcomm.MessageID
	if req.InReplyTo != "" {
		id := agentcomm.MessageID(req.InReplyTo)
		inReplyTo = &id
	}
	kind := agentcomm.MessageKind(req.Kind)
	if kind == "" {
		kind = agentcomm.MessageKindMessage
	}
	receipt, err := a.orch.SendFromAgent(ctx, orchestrator.SendRequest{
		OperationID: requestID, ThreadID: agentcomm.ThreadID(req.ThreadID), Sender: meshUIParticipant,
		Recipients: host.ToParticipantIDs(req.Recipients), Kind: kind, InReplyTo: inReplyTo,
		Body: req.Body, ArtifactRefs: req.ArtifactRefs, OriginStage: req.OriginStage, Actor: meshUIActor,
	})
	if err != nil {
		return server.MeshSendReceipt{}, err
	}
	return server.MeshSendReceipt{MessageID: string(receipt.MessageID), Seq: receipt.Seq, ThreadID: string(receipt.ThreadID)}, nil
}

func (a meshActions) Thread(ctx context.Context, threadID string, cursor uint64, limit int) (server.MeshMessagePage, error) {
	page, err := a.orch.ReadThread(ctx, orchestrator.ReadThreadRequest{
		ThreadID: agentcomm.ThreadID(threadID), Reader: meshUIParticipant, Cursor: cursor, Limit: limit, Actor: meshUIActor,
	})
	if err != nil {
		return server.MeshMessagePage{}, err
	}
	view := host.ToMeshMessagePage(page)
	view.SideAgentFailedIDs = a.sideAgentFailures(page.Messages)
	return view, nil
}

func (a meshActions) Inbox(ctx context.Context, cursor uint64, limit int) (server.MeshMessagePage, error) {
	page, err := a.orch.ReadInbox(ctx, orchestrator.ReadInboxRequest{
		Participant: meshUIParticipant, Cursor: cursor, Limit: limit, Actor: meshUIActor,
	})
	if err != nil {
		return server.MeshMessagePage{}, err
	}
	return host.ToMeshMessagePage(page), nil
}

// Empty lists, never null, for the dashboard.
func (a meshActions) StageMessages(ctx context.Context, stageID string, cursor uint64, limit int) (server.MeshStageMessagePage, error) {
	view := toMeshStagePage(a.orch.StageMessages(stageID, cursor, limit))
	view.SideAgentFailedIDs = a.sideAgentFailures(view.Messages)
	return view, nil
}

func (a meshActions) sideAgentFailures(messages []agentcomm.Message) map[agentcomm.MessageID]bool {
	var failed map[agentcomm.MessageID]bool
	for _, msg := range messages {
		if !msg.AutoResult && a.orch.SideAgentMeshResponseFailedAlready(msg.ID) {
			if failed == nil {
				failed = make(map[agentcomm.MessageID]bool)
			}
			failed[msg.ID] = true
		}
	}
	return failed
}

func toMeshStagePage(p orchestrator.StageMessagePage) server.MeshStageMessagePage {
	page := server.MeshStageMessagePage{Messages: p.Messages, Threads: p.Threads, NextCursor: p.NextCursor, HasMore: p.HasMore}
	if page.Messages == nil {
		page.Messages = []agentcomm.Message{}
	}
	if page.Threads == nil {
		page.Threads = []agentcomm.Thread{}
	}
	return page
}

func (a meshActions) Board(ctx context.Context, key string) ([]agentcomm.BoardEntry, error) {
	page, err := a.orch.ReadBoard(ctx, orchestrator.ReadBoardRequest{Key: key})
	if err != nil {
		return nil, err
	}
	return page.Entries, nil
}

func (a meshActions) PublishBoard(ctx context.Context, requestID string, req server.MeshBoardPublishRequest) (agentcomm.BoardEntry, error) {
	return a.orch.Publish(ctx, orchestrator.PublishRequest{
		OperationID: requestID, Author: meshUIParticipant, Key: req.Key, Status: req.Status,
		ArtifactRefs: req.ArtifactRefs, ExpectedVersion: req.ExpectedVersion, Notify: host.ToParticipantIDs(req.Notify),
		Actor: meshUIActor,
	})
}

func (a meshActions) BoardTasksEnabled() bool { return a.orch.BoardTasksEnabled() }

func (a meshActions) BoardTasks(ctx context.Context, key string) ([]agentcomm.BoardTaskView, error) {
	return a.orch.BoardTasks(ctx, key)
}

func (a meshActions) BoardTask(ctx context.Context, requestID string, req server.MeshBoardTaskRequest) (orchestrator.BoardTaskReceipt, error) {
	return a.orch.BoardTask(ctx, host.BoardTaskRequest(requestID, meshUIParticipant, req))
}

func (a meshActions) AttachAndSend(ctx context.Context, requestID string, req server.MeshAttachAndSendRequest) (server.MeshAttachAndSendResult, error) {
	result, err := a.orch.AttachAndSend(ctx, orchestrator.AttachAndSendRequest{
		OperationID: requestID, ProfileID: assistants.ProfileID(req.ProfileID), Scope: assistants.Scope(req.Scope),
		StageID: req.StageID, Mode: assistants.Mode(req.Mode), Title: req.Title, Instruction: req.Instruction,
		FirstMessage: req.FirstMessage, Recipients: host.ToParticipantIDs(req.Recipients), OriginStage: req.OriginStage, Actor: meshUIActor,
	})
	if err != nil {
		return server.MeshAttachAndSendResult{}, err
	}
	var msgID *string
	if result.MessageID != nil {
		id := string(*result.MessageID)
		msgID = &id
	}
	return server.MeshAttachAndSendResult{
		TaskID: string(result.TaskID), ParticipantID: string(result.ParticipantID),
		ThreadID: string(result.ThreadID), MessageID: msgID, Participant: a.participant(ctx, result.ParticipantID),
	}, nil
}

// nil when the roster does not list it.
func (a meshActions) participant(ctx context.Context, id agentcomm.ParticipantID) *agentcomm.Participant {
	roster, err := a.ListParticipants(ctx)
	if err != nil {
		return nil
	}
	i := slices.IndexFunc(roster, func(p agentcomm.Participant) bool { return p.ID == id })
	if i < 0 {
		return nil
	}
	return &roster[i]
}

// The human sees the agents' loops too.
func (a meshActions) Loops(ctx context.Context) (orchestrator.LoopPage, error) {
	return a.orch.ListLoops(ctx, orchestrator.ListLoopsRequest{Actor: meshUIActor})
}

// origin_stage is the Feed it is created from.
func (a meshActions) Loop(ctx context.Context, requestID string, cmd server.MeshLoopCommand) (orchestrator.LoopView, error) {
	return host.ApplyLoopCommand(ctx, a.orch, requestID, meshUIActor, cmd)
}

// The server has already authenticated the owner by token, so every call is the human.
type ownerWaitActions struct{ orch engine.Mesh }

func (a ownerWaitActions) StageWaits(_ context.Context, stageID string) ([]orchestrator.StageWaitView, error) {
	return a.orch.StageWaits(stageID)
}

// A wait answered first shows that outcome, and a repeated request answers the same.
func (a ownerWaitActions) CancelStageWaits(ctx context.Context, requestID, stageID string, req server.OwnerCancelWaitsRequest) ([]orchestrator.StageWaitView, error) {
	waitIDs := make([]agentcomm.WaitID, len(req.WaitIDs))
	for i, id := range req.WaitIDs {
		waitIDs[i] = agentcomm.WaitID(id)
	}
	err := a.orch.CancelWait(ctx, orchestrator.CancelWaitRequest{
		OperationID: implorchestrator.OwnerCancelOperationID(stageID, requestID), WaitIDs: waitIDs, StageID: stageID, Reason: req.Reason, Actor: meshUIActor,
	})
	if err != nil {
		return nil, err
	}
	all, err := a.orch.StageWaits(stageID)
	if err != nil {
		return nil, err
	}
	var cancelled []orchestrator.StageWaitView
	for _, w := range all {
		if slices.Contains(waitIDs, w.WaitID) {
			cancelled = append(cancelled, w)
		}
	}
	return cancelled, nil
}
