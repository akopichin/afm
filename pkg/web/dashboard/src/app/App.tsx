import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactElement } from 'react'
import { cancelNotes, continueStage, pauseStage, reviseStage } from '../api/run-client'
import { GlobalHeader } from '../components/global-header'
import { StagesList, canAttachHelper } from '../components/stages-list'
import { AssistantTaskView, AttachHelperDialog, AddStageDialog } from '../components/assistants'
import { StagePeoplePanel, STAGE_PEOPLE_ID, STAGE_PEOPLE_DRAWER_QUERY, TeamView } from '../components/team'
import { BoardLoadState } from '../components/team/BoardLoadState'
import { BoardView } from '../components/team/BoardView'
import { teamStagesOf } from '../components/team/RunTeamList'
import { StageNote, type StageNotePreference } from '../components/stage-note'
import { ReviewNotesModal } from '../components/review-notes-modal'
import { PlanPanel } from '../components/plan-panel'
import { DialogChannel } from '../components/dialog-channel'
import { FeedWorkspace, createComposerDraftStore, meshDeliveries, type MeshPick } from '../components/feed-workspace'
import { sideAgentFailures } from '../components/feed-workspace/mesh-receipt'
import { CostPanel } from '../components/cost-panel'
import { UsageDetails } from '../components/usage-analytics'
import { MaximizeProvider } from '../components/layout/Maximizable'
import { DashboardShell } from '../components/layout/DashboardShell'
import { WorkspaceTabs, WorkspaceHeader, AttentionBanner, type WorkspaceTabDescriptor } from '../components/workspace'
import { createStageActions, StageActionsContext } from '../hooks/use-stage-retry'
import { CommentProvider } from '../components/comments/CommentProvider'
import { CommentRecipientsContext } from '../components/comments/comment-recipients'
import { FileBrowserProvider } from '../components/file-browser'
import { SideAgentProvider } from '../components/side-agent'
import { MessageTimeZoneProvider } from '../lib/message-time-zone'
import { UnknownCommandNameContext } from '../lib/executor-label'
import { DialogOpenContext } from '../lib/focus-trap'
import { ReviewBanner } from '../components/review-banner'
import { useStatus } from '../hooks/use-status'
import { useUsageAnalytics } from '../hooks/use-usage-analytics'
import { useMediaQuery } from '../hooks/use-media-query'
import { useSelectedStage } from '../hooks/use-selected-stage'
import { useAssistantMaxDepth, useAssistantProfiles } from '../hooks/use-assistant-profiles'
import { useStageAssistants } from '../hooks/use-stage-assistants'
import { useMeshBoard, useMeshRoster } from '../hooks/use-mesh'
import { mergeById } from '../lib/mesh-roster'
import { baselineTeamUnread } from '../lib/team-unread'
import type { MeshParticipant, MeshThread, MeshThreadSummaries } from '../api/mesh-client'
import { RUN_CONVERSATIONS_ID, RunConversationsPanel, runConversationThreads } from '../components/run-conversations/RunConversationsPanel'
import { useRunConversationsSeen } from '../components/run-conversations/run-conversations-seen'
import { useReviewNoteCount } from '../hooks/use-review-note-count'
import { useEventFeed } from '../hooks/use-event-feed'
import { useStageEvents } from '../hooks/use-stage-events'
import { lastBudgetEventKey, useBudgets } from '../hooks/use-budgets'
import { BudgetUiContext, type BudgetUi } from '../components/budget-dialog/budget-context'
import { BudgetDialog } from '../components/budget-dialog/BudgetDialog'
import { holdText, holdTitle, participantScope } from '../lib/budget-format'
import { useRunEpoch } from '../hooks/use-run-epoch'
import { useElapsed } from '../hooks/use-elapsed'
import { useStageClock } from '../hooks/use-stage-clock'
import { hasOpenTiming, stageTimes } from '../lib/stage-timing'
import { useIdleMs } from '../hooks/use-idle-ms'
import { useBackoffMs } from '../hooks/use-backoff-ms'
import { anyAwaiting } from '../hooks/use-attention'
import { attentionKindForStatus, countByKind, sig, useWorkspaceView, type AttentionKind } from '../hooks/use-workspace-view'
import { useTitleFlash } from '../hooks/use-title-flash'
import { useFaviconPulse } from '../hooks/use-favicon-pulse'
import { useDesktopNotifications } from '../hooks/use-desktop-notifications'
import { usePauseOnFocus } from '../hooks/use-pause-on-focus'
import { useIsEditing } from '../hooks/use-is-editing'
import { useFeedFocus } from '../hooks/use-feed-focus'
import { runsNoAgent } from '../types'

const ATTENTION_TAB_LABEL: Record<AttentionKind, string> = {
  approval: 'Approval',
  question: 'Question',
  failed: 'Failed',
  hook_failed: 'Hook failed',
  paused: 'Paused',
  assistants: 'Helpers',
}

const ATTENTION_SHORTCUT_LABEL: Record<AttentionKind, string> = {
  approval: 'Approval waiting',
  question: 'Question waiting',
  failed: 'Stage failed',
  hook_failed: 'Hook failed',
  paused: 'Stage paused',
  assistants: 'Helper decision needed',
}

// Statuses POST /api/stages/{id}/revise accepts.
const REVISE_STATUSES: ReadonlySet<string> = new Set(['running', 'awaiting_approval', 'awaiting_assistants', 'awaiting_pre_completion'])
const NO_DELIVERIES: ReadonlySet<string> = new Set()
const NO_PARTICIPANTS: MeshParticipant[] = []
const NO_SUMMARIES: MeshThreadSummaries = {}
const NO_THREADS: MeshThread[] = []

export function App(): ReactElement {
  const {
    flowName, stages: allStages, startedAt, endedAt, elapsedAccumulatedMs, elapsedSince,
    description, version, idleAccumulatedMs, idleSince, backoffAccumulatedMs,
    backoffOpenSince, capabilities, graphRevision, runId, flowPauseState, flowPausedStages, collaborationMode, runCost,
    runOverheadCost, coverageIssues, accounting, usageAnalytics, statusAvailable, refresh, runStatus,
    timeZone, utcOffsetMinutes, unknownCommandName, hideAttachHelpers, statusTick,
  } = useStatus()
  // О конце флоу уведомления судят по всем стадиям, включая скрытые.
  const stages = useMemo(() => allStages.filter((stage) => !stage.hidden), [allStages])
  const runEpoch = useRunEpoch(runId)
  const stageActions = useMemo(createStageActions, [runEpoch])

  const [reviewModalOpen, setReviewModalOpen] = useState(false)

  const [attachHelperStageId, setAttachHelperStageId] = useState<string | null>(null)
  // Иначе открытый диалог вернулся бы после обратного переключения.
  useEffect(() => {
    if (hideAttachHelpers) setAttachHelperStageId(null)
  }, [hideAttachHelpers])
  const [addStageOpen, setAddStageOpen] = useState(false)

  // Отправка сперва снимает паузу, потом доставляет заметку.
  const pauseOnFocus = usePauseOnFocus({ pauseStage, continueStage, reviseStage, runEpoch })

  const reviewNoteCount = useReviewNoteCount(flowPauseState === 'paused')

  function handleReviewCancel(): void {
    cancelNotes().catch((err: unknown) => {
      console.error('Failed to cancel review notes:', err)
    })
  }

  function handleReviewSend(): void {
    setReviewModalOpen(true)
  }

  const wsUrl = buildWebSocketUrl()
  const { events, arrivals, connected, activity: liveActivity, significantVersion } = useEventFeed(wsUrl, runId)

  // Список обновляется с опросом статуса и сразу по budget_*-событию.
  const budgets = useBudgets({ enabled: capabilities.budgets, runId, tick: statusTick, eventKey: lastBudgetEventKey(events) })
  const [budgetDialog, setBudgetDialog] = useState<{ scope: string; opener: HTMLElement | null } | null>(null)
  const openBudgetDialog = useCallback((scope: string, opener: HTMLElement | null) => setBudgetDialog({ scope, opener }), [])
  const closeBudgetDialog = useCallback(() => setBudgetDialog(null), [])
  // Новый ран или выключенные бюджеты закрывают окно.
  useEffect(() => {
    setBudgetDialog(null)
  }, [runId, capabilities.budgets])

  const [filesOpen, setFilesOpen] = useState(false)
  // Входит в anyModalOpen: attention за открытой беседой только сигналит, не открывается.
  const [sideAgentOpen, setSideAgentOpen] = useState(false)
  // Входит в anyModalOpen. Ref читается синком attention того же commit, без ожидания render.
  const [openDialogs, setOpenDialogs] = useState(0)
  const openDialogsRef = useRef(0)
  const reportDialogOpen = useCallback((open: boolean) => {
    openDialogsRef.current += open ? 1 : -1
    setOpenDialogs(openDialogsRef.current)
  }, [])
  const dialogOpenNow = useCallback(() => openDialogsRef.current > 0, [])
  const otherModalsOpen = filesOpen || reviewModalOpen || attachHelperStageId !== null || addStageOpen || openDialogs > 0
  const anyModalOpen = otherModalsOpen || sideAgentOpen
  const selfOwnedActive = stages.some((s) => pauseOnFocus.shouldSuppressAttention(s.id))
  const editing = useIsEditing() || anyModalOpen || selfOwnedActive
  // Наши paused-эпизоды подавляются навсегда, а не откладываются.
  const ownedHandledSigs = stages
    .filter((s) => s.status === 'paused' && pauseOnFocus.shouldSuppressAttention(s.id))
    .map((s) => sig({ stageId: s.id, kind: 'paused', episode: s.updatedAt }))
  const { state: wsState, activeItem: attnItem, openFeed, openCost, openCostDetails, closeCostDetails, openAttention, openHistory, openAssistant, openTeam, openBoard } = useWorkspaceView(stages, editing, ownedHandledSigs, dialogOpenNow)

  // The one roster poll. There is no capabilities.mesh: its first fetch is the capability signal.
  const meshRoster = useMeshRoster(runId)
  // Once opened in a run, Team stays mounted (hidden on other views).
  const [teamOpenedRun, setTeamOpenedRun] = useState<string | null>(null)
  useEffect(() => {
    if (wsState.view === 'team') setTeamOpenedRun(runId)
  }, [wsState.view, runId])
  useEffect(() => {
    if (runId !== '' && meshRoster.runId === runId && meshRoster.enabled) {
      baselineTeamUnread(runId, meshRoster.summaries ?? {})
    }
  }, [runId, meshRoster])
  // collaborationMode survives a status outage, so a failed /api/status does not stop the board poll.
  const teamViewsAvailable = meshRoster.enabled && runId !== '' && collaborationMode === 'team'
  // One board poll, so switching between the two Board tabs never refetches.
  const meshBoard = useMeshBoard(teamViewsAvailable, runId)
  // The opener sits in the tab strip, so the state lives here.
  const [runConversationsOpen, setRunConversationsOpen] = useState(false)
  const closeRunConversations = useCallback(() => setRunConversationsOpen(false), [])
  // Wide panel and drawer keep separate flags, so resizing never opens the drawer or forgets the wide choice.
  const peopleDrawer = useMediaQuery(STAGE_PEOPLE_DRAWER_QUERY)
  const [peopleShown, setPeopleShown] = useState({ wide: true, drawer: false })
  const peopleOpen = peopleDrawer ? peopleShown.drawer : peopleShown.wide
  const setPeopleOpen = useCallback(
    (open: boolean) => setPeopleShown((shown) => (peopleDrawer ? { ...shown, drawer: open } : { ...shown, wide: open })),
    [peopleDrawer],
  )
  const [feedReplies, setFeedReplies] = useState<{ stageId: string | null; count: number }>({ stageId: null, count: 0 })
  const reportFeedReplies = useCallback((stageId: string | null, count: number) => setFeedReplies({ stageId, count }), [])
  const replyJumpRef = useRef<(() => void) | null>(null)
  const [peoplePick, setPeoplePick] = useState<MeshPick | null>(null)
  const closePeople = useCallback(() => setPeopleOpen(false), [setPeopleOpen])
  // Run agents the roster poll has not reported yet, scoped to their run. Panel and composer use the merged list.
  const [added, setAdded] = useState<{ runId: string; participants: MeshParticipant[] }>({ runId, participants: [] })
  const addedParticipants = added.runId === runId ? added.participants : NO_PARTICIPANTS
  const meshParticipants = useMemo(() => mergeById(meshRoster.participants, addedParticipants), [meshRoster.participants, addedParticipants])
  const mergedRoster = useMemo(() => ({ ...meshRoster, participants: meshParticipants }), [meshRoster, meshParticipants])
  // The panel exists only while there is a conversation; the roster polls without it. runSeen is shared with opener.
  const runConversationsMode = meshRoster.enabled && runId !== '' && collaborationMode === 'assistants'
  const runConversations = useMemo(
    () => (runConversationsMode ? runConversationThreads(meshRoster.threads, meshParticipants) : NO_THREADS),
    [runConversationsMode, meshRoster.threads, meshParticipants],
  )
  const runConversationsAvailable = runConversations.length > 0
  const runSeen = useRunConversationsSeen(runId, runConversations, meshRoster.summaries ?? NO_SUMMARIES)
  const runUnreadCount = runSeen.unreadThreadIds.size
  const addParticipant = useCallback(
    (p: MeshParticipant) => setAdded((prev) => ({ runId, participants: prev.runId === runId ? [...prev.participants, p] : [p] })),
    [runId],
  )

  // После внешнего Continue или завершения стадии Send не должен вызвать лишний Continue.
  useEffect(() => {
    pauseOnFocus.reconcile(stages.map((s) => ({ id: s.id, status: s.status })))
  }, [stages, pauseOnFocus.reconcile])
  const [selection, setSelection] = useSelectedStage(
    stages,
    wsState.view === 'attention' ? attnItem?.stageId ?? null : null,
  )
  // Selection.stageId несёт родителя и для стадии, и для помощника.
  const selectedStageId = selection?.stageId ?? null
  const selectedTaskId = selection?.kind === 'assistant' ? selection.taskId : null

  // Отдельный поллинг: /api/status не раздувается. Без capability запросов нет.
  const assistantsByStage = useStageAssistants(stages.map((s) => s.id), capabilities.collaboration)
  // Карта пересобирается только при смене подписей: от неё зависит разбор всей ленты.
  const budgetNameEntries: [string, string, string][] = []
  for (const [stageId, entry] of Object.entries(assistantsByStage)) {
    for (const task of entry.tasks) budgetNameEntries.push([`task:${task.id}`, `Helper ${task.title !== '' ? task.title : task.profileId} · ${stageId}`, stageId])
  }
  for (const p of meshParticipants) {
    const scope = participantScope(p)
    if (p.kind === 'run_agent' && scope !== null) budgetNameEntries.push([scope, `Run agent ${p.display_name ?? p.alias ?? p.id}`, ''])
  }
  const budgetNamesKey = JSON.stringify(budgetNameEntries)
  const budgetScopes = useMemo(() => {
    const entries = JSON.parse(budgetNamesKey) as [string, string, string][]
    return {
      names: new Map(entries.map(([scope, label]) => [scope, label])),
      stageOf: new Map(entries.filter(([, , stageId]) => stageId !== '').map(([scope, , stageId]) => [scope, stageId])),
    }
  }, [budgetNamesKey])
  const budgetUi = useMemo<BudgetUi>(
    () => ({ enabled: capabilities.budgets, views: budgets.byScope, names: budgetScopes.names, stageOf: budgetScopes.stageOf, openDialog: openBudgetDialog }),
    [capabilities.budgets, budgets.byScope, budgetScopes, openBudgetDialog],
  )

  const selectedTaskStageTasks = selection?.kind === 'assistant' ? assistantsByStage[selection.stageId]?.tasks ?? [] : []
  const selectedTask =
    selection?.kind === 'assistant'
      ? selectedTaskStageTasks.find((t) => t.id === selection.taskId) ?? null
      : null
  const assistantMaxDepth = useAssistantMaxDepth(capabilities.collaboration)
  // Run-level profiles (Team, Add run agent).
  const assistantProfiles = useAssistantProfiles(capabilities.collaboration)

  // Выше условного рендера, поэтому переживает смену вкладок. Пока детали закрыты, запросов нет.
  const usage = useUsageAnalytics({ open: wsState.view === 'cost' && wsState.costView === 'details', status: usageAnalytics, runEpoch, statusAvailable })
  useEffect(() => {
    if (usageAnalytics === null && wsState.costView === 'details') closeCostDetails()
  }, [usageAnalytics === null, wsState.costView])

  useEffect(() => {
    if (!capabilities.collaboration && wsState.view === 'assistant') openFeed()
  }, [capabilities.collaboration, wsState.view])

  // Капабилити могли отключить на бэкенде между опросами: уводим с 'team' в Feed.
  useEffect(() => {
    if (meshRoster.probed && !meshRoster.enabled && (wsState.view === 'team' || wsState.view === 'board')) openFeed()
  }, [meshRoster.probed, meshRoster.enabled, wsState.view])

  // Условие на mode, а не на teamViewsAvailable: перепроба мэша не должна выкидывать из Team.
  useEffect(() => {
    if (collaborationMode === 'assistants' && (wsState.view === 'team' || wsState.view === 'board')) openFeed()
  }, [collaborationMode, wsState.view])

  // Пропавший при смене режима контрол роняет фокус на body: возвращаем на Feed. teamUiShown бережёт первый статус.
  const teamUiShown = useRef(false)
  useEffect(() => {
    if (collaborationMode === 'assistants' && teamUiShown.current && document.activeElement === document.body) {
      document.querySelector<HTMLElement>('.workspace-tabs [data-tab-id="feed"]')?.focus()
    }
    teamUiShown.current = teamViewsAvailable
  }, [collaborationMode, teamViewsAvailable])

  // Следующий диалог или новый ран начинается с закрытой панели.
  useEffect(() => {
    if (!runConversationsAvailable) setRunConversationsOpen(false)
  }, [runConversationsAvailable])

  // Пропавшая кнопка или панель Conversations роняет фокус на body.
  const runConversationsShown = useRef(false)
  useEffect(() => {
    if (!runConversationsAvailable && runConversationsShown.current && document.activeElement === document.body) {
      document.querySelector<HTMLElement>('.workspace-tabs [aria-selected="true"]')?.focus()
    }
    runConversationsShown.current = runConversationsAvailable
  }, [runConversationsAvailable])

  function handleSelectAssistantTask(stageId: string, taskId: string): void {
    setSelection({ kind: 'assistant', stageId, taskId })
    setScrollToDialogTarget(null)
    openAssistant()
  }

  // После активации Cost из поповера фокус идёт на вкладку Cost; inline-клик сохраняет свой.
  const [costFocusPending, setCostFocusPending] = useState(false)
  function handleOpenCost(fromPopover: boolean): void {
    openCost()
    if (fromPopover) setCostFocusPending(true)
  }
  useEffect(() => {
    if (!costFocusPending || wsState.view !== 'cost') return
    document.querySelector<HTMLElement>('.workspace-tabs [data-tab-id="cost"]')?.focus()
    setCostFocusPending(false)
  }, [costFocusPending, wsState.view])

  const workspaceStageId = wsState.view === 'attention' && attnItem !== null ? attnItem.stageId : selectedStageId
  const workspaceStage = stages.find((stage) => stage.id === workspaceStageId) ?? null
  // Attach actions act on the open stage, so use its profiles. A stage without an agent gets 400, so it is not asked.
  const stageProfiles = useAssistantProfiles(
    capabilities.collaboration && workspaceStage !== null && !runsNoAgent(workspaceStage),
    workspaceStage?.id,
  )

  // Only the user ends Feed focus. Overlays, the Stages drawer included, keep F and Escape.
  const contextKind = workspaceStage === null ? null : attentionKindForStatus(workspaceStage)
  const isStageDetailView = wsState.view === 'plan-history' || wsState.view === 'dialog-history'
  const stageFeedShown = wsState.view === 'feed' && selection?.kind === 'stage' && workspaceStage !== null
  const focusAvailable =
    stageFeedShown ||
    (isStageDetailView && selection?.kind === 'stage' && workspaceStage !== null) ||
    (wsState.view === 'attention' && workspaceStage !== null)
  const [railDrawerOpen, setRailDrawerOpen] = useState(false)
  const feedFocus = useFeedFocus({ available: focusAvailable, blocked: anyModalOpen || railDrawerOpen })
  // Global views have no stage toolbar to leave focus mode from.
  useLayoutEffect(() => {
    if (feedFocus.active && (wsState.view === 'cost' || wsState.view === 'team' || wsState.view === 'board')) openFeed()
  }, [feedFocus.active, wsState.view])
  // A People drawer hidden by focus mode would stay an invisible modal, so close it. The wide panel keeps its choice.
  useEffect(() => {
    if (feedFocus.active) setPeopleShown((shown) => (shown.drawer ? { ...shown, drawer: false } : shown))
  }, [feedFocus.active])

  // Keep Hold's resume route until polling leaves the paused episode, even after its request settles.
  const heldPauseEpisodes = useMemo(() => new Map<string, string>(), [runId])
  for (const stage of stages) {
    if (stage.status !== 'paused') heldPauseEpisodes.delete(stage.id)
    else if (pauseOnFocus.hasActiveOp(stage.id)) heldPauseEpisodes.set(stage.id, stage.updatedAt)
  }
  const heldWorkspacePause = workspaceStage !== null && (pauseOnFocus.hasActiveOp(workspaceStage.id) ||
    (workspaceStage.status === 'paused' && heldPauseEpisodes.get(workspaceStage.id) === workspaceStage.updatedAt))

  const heldContinue = heldWorkspacePause && workspaceStage !== null ? () => pauseOnFocus.resumeNow(workspaceStage.id) : undefined

  // Паузу может держать бюджет: engine отклонит stage-continue, поэтому Continue открывает окно лимита.
  const stageBudgetView = workspaceStage !== null && workspaceStage.status === 'paused' ? budgets.byScope.get(`stage:${workspaceStage.id}`) : undefined
  const stageBudgetHold = stageBudgetView?.hold ?? null
  const budgetHoldScope = stageBudgetView !== undefined && stageBudgetHold !== null ? (stageBudgetHold.scope !== '' ? stageBudgetHold.scope : stageBudgetView.scope) : null
  const budgetContinue = budgetHoldScope !== null
    ? () => openBudgetDialog(budgetHoldScope, document.activeElement instanceof HTMLElement ? document.activeElement : null)
    : undefined
  const continueHandler = budgetContinue ?? heldContinue

  // Replayed events as well as live ones.
  const stageEvents = useStageEvents(workspaceStage?.id ?? null, events, runId)

  function handleSelectStage(stageId: string): void {
    setSelection({ kind: 'stage', stageId })
    // Иначе при совпадении phase/id у новой стадии DialogChannel проскроллит не туда.
    setScrollToDialogTarget(null)
    const stage = stages.find((s) => s.id === stageId) ?? null
    const kind = stage === null ? null : attentionKindForStatus(stage)
    if (kind !== null) {
      openAttention(stageId)
      return
    }
    if (wsState.view === 'feed' || wsState.view === 'cost' || wsState.view === 'team' || wsState.view === 'board') return
    if (stage?.status === 'done' || stage?.status === 'pending') openFeed()
    else if (stage?.showDialog === true) openHistory('dialog-history')
    else if (stage?.showPlan === true) openHistory('plan-history')
    else openFeed()
  }

  const [scrollToDialogTarget, setScrollToDialogTarget] = useState<{ stageId: string; phase: string; id: string } | null>(null)
  function handleOpenDialogFromFeed(stageId: string, phase: string, id: string): void {
    setSelection({ kind: 'stage', stageId })
    const stage = stages.find((s) => s.id === stageId) ?? null
    if (stage?.status === 'awaiting_user_input') openAttention(stageId)
    else openHistory('dialog-history')
    setScrollToDialogTarget({ stageId, phase, id })
  }

  // Цель надо сбросить, иначе она переживёт своё назначение.
  const handleDialogTargetConsumed = useCallback((): void => {
    setScrollToDialogTarget(null)
  }, [])

  // Пульс favicon — единственный глобальный сигнал ожидания.
  const anyAttention = anyAwaiting(stages)
  // Глобальное ожидание, а не только текущей стадии, пока воркспейс не в attention.
  useTitleFlash(wsState.items.length > 0 && wsState.view !== 'attention')
  useFaviconPulse(anyAttention)
  const {
    enabled: notificationsEnabled,
    permission: notificationsPermission,
    requestEnable: onRequestEnableNotifications,
    disable: onDisableNotifications,
  } = useDesktopNotifications(allStages, handleSelectStage, flowName)

  useEffect(() => {
    document.title = (description ?? '').trim() || flowName || 'afm Dashboard'
  }, [description, flowName])

  // showPlan/showDialog come from the server; the client only adds "nothing selected: show both".
  const showPlan = workspaceStage === null || workspaceStage.showPlan
  const showDialog = workspaceStage === null || workspaceStage.showDialog

  // hasActiveOp держит композер на всём цикле pause→send→resume, иначе черновик пропал бы.
  const legacyNoteTarget =
    workspaceStage !== null &&
    flowPauseState === 'none' &&
    !runsNoAgent(workspaceStage) &&
    (workspaceStage.status === 'running' || pauseOnFocus.hasActiveOp(workspaceStage.id))
      ? workspaceStage.id
      : null

  // Needs mesh and collaboration; the Team tab gates on the mesh probe alone.
  const stageMesh = meshRoster.enabled && capabilities.collaboration
  // Without the mesh only the Assistant can receive comments.
  const commentRoster = useMemo(
    () => ({ runId, participants: stageMesh ? meshParticipants : NO_PARTICIPANTS, stages }),
    [runId, stageMesh, meshParticipants, stages],
  )
  // New store per run: the same stage ID is another conversation, and a late send of the old run lands in the old one.
  const composerDrafts = useRef({ runEpoch, store: createComposerDraftStore() })
  if (composerDrafts.current.runEpoch !== runEpoch) composerDrafts.current = { runEpoch, store: createComposerDraftStore() }
  const draftStore = composerDrafts.current.store
  // Release previews only on a real run change (StrictMode re-runs effects).
  const previousDraftStore = useRef(draftStore)
  useEffect(() => {
    if (previousDraftStore.current === draftStore) return
    previousDraftStore.current.revokeAll()
    previousDraftStore.current = draftStore
  }, [draftStore])
  // Separate from composer drafts: another input, another destination. Typing only writes the ref.
  const stageNoteDrafts = useRef({ runEpoch, drafts: new Map<string, string>() })
  if (stageNoteDrafts.current.runEpoch !== runEpoch) stageNoteDrafts.current = { runEpoch, drafts: new Map() }
  const updateStageNoteDraft = useCallback((stageId: string, text: string | null) => {
    if (stageNoteDrafts.current.runEpoch !== runEpoch) return
    const drafts = new Map(stageNoteDrafts.current.drafts)
    if (text === null) drafts.delete(stageId)
    else drafts.set(stageId, text)
    stageNoteDrafts.current = { runEpoch, drafts }
  }, [runEpoch])
  // Restores card or row after the note remounts; the live state belongs to StageNote.
  const stageNotePreferences = useRef({ runEpoch, preferences: new Map<string, StageNotePreference>() })
  if (stageNotePreferences.current.runEpoch !== runEpoch) stageNotePreferences.current = { runEpoch, preferences: new Map() }
  const updateStageNotePreference = useCallback((stageId: string, preference: StageNotePreference) => {
    if (stageNotePreferences.current.runEpoch !== runEpoch) return
    const preferences = new Map(stageNotePreferences.current.preferences)
    preferences.set(stageId, preference)
    stageNotePreferences.current = { runEpoch, preferences }
  }, [runEpoch])
  const meshDeliveryReceipts = useMemo(() => (stageMesh ? meshDeliveries(events) : NO_DELIVERIES), [stageMesh, events])
  const meshSideFailures = useMemo(() => (stageMesh ? sideAgentFailures(events) : NO_DELIVERIES), [stageMesh, events])
  // Message: any stage with an agent while the run is alive. Revise: statuses the API accepts or a pause in flight.
  const runAlive = runStatus !== 'finished' && runStatus !== 'failed' && runStatus !== 'interrupted'
  const reviseAvailable =
    workspaceStage !== null &&
    flowPauseState === 'none' &&
    (REVISE_STATUSES.has(workspaceStage.status) || pauseOnFocus.hasActiveOp(workspaceStage.id))
  const noteTarget = stageMesh
    ? workspaceStage !== null && !runsNoAgent(workspaceStage) && runAlive
      ? workspaceStage.id
      : null
    : legacyNoteTarget
  const showPeople = stageMesh && collaborationMode === 'team' && workspaceStage !== null && wsState.view === 'feed'
  const canAttachToWorkspaceStage =
    workspaceStage !== null && !hideAttachHelpers && canAttachHelper(workspaceStage, capabilities.collaboration)

  const stageNowMs = useStageClock(statusAvailable && runAlive && hasOpenTiming(stages))
  // A stale status freezes the clock.
  const times = stageTimes(stages, stageNowMs, runAlive)
  const statusLive = statusAvailable
  const elapsedMs = useElapsed(startedAt, endedAt, statusLive, elapsedAccumulatedMs, elapsedSince)
  const idleMs = useIdleMs(idleAccumulatedMs, idleSince, statusLive)
  const backoffMs = useBackoffMs(backoffAccumulatedMs, backoffOpenSince, statusLive)

  const lastRefreshedVersion = useRef(0)

  useEffect(() => {
    if (significantVersion === lastRefreshedVersion.current) return

    lastRefreshedVersion.current = significantVersion
    refresh()
  }, [significantVersion, refresh])

  const attnItems = wsState.items
  const attnIndex = attnItem === null ? -1 : attnItems.findIndex((it) => it.stageId === attnItem.stageId)
  function goAttention(delta: number): void {
    if (attnItems.length === 0) return
    const base = attnIndex >= 0 ? attnIndex : 0
    const next = attnItems[(base + delta + attnItems.length) % attnItems.length]
    if (next) {
      setSelection({ kind: 'stage', stageId: next.stageId })
      openAttention(next.stageId)
    }
  }

  const inAttention = wsState.view === 'attention'

  const attentionTabItem = attnItem ?? attnItems[0] ?? null

  const attentionShortcut = attentionTabItem !== null
    ? {
        label: ATTENTION_SHORTCUT_LABEL[attentionTabItem.kind],
        onActivate: (): void => {
          setSelection({ kind: 'stage', stageId: attentionTabItem.stageId })
          openAttention(attentionTabItem.stageId)
        },
      }
    : null

  const isGlobalView = wsState.view === 'feed' || wsState.view === 'cost' || wsState.view === 'team' || wsState.view === 'board'
  // В глобальном виде detail-таб дублировал бы маяк, если оба ведут в одно ожидание.
  const duplicatesBeacon =
    isGlobalView &&
    contextKind !== null &&
    workspaceStage !== null &&
    attentionTabItem?.stageId === workspaceStage.id
  // Никогда не auto-open.
  const tabs: WorkspaceTabDescriptor[] = [{ id: 'feed', label: 'Feed' }]
  if (workspaceStage !== null) {
    if (inAttention && contextKind !== null) {
      tabs.push({
        id: 'detail',
        label: ATTENTION_TAB_LABEL[contextKind],
        kind: contextKind,
        count: countByKind(attnItems, contextKind),
        glow: true,
      })
    } else if (!isGlobalView || (wsState.view === 'feed' && workspaceStage.status !== 'pending' && !duplicatesBeacon && (workspaceStage.showPlan || workspaceStage.showDialog))) {
      // В history-виде это активная вкладка истории.
      tabs.push({
        id: 'detail',
        label: workspaceStage.id,
      })
    }
  }
  // Маяк не бывает active. В фокусе Feed полоса вкладок скрыта, то же действие показывает кнопка в шапке стадии.
  const beacon = !inAttention && attentionTabItem !== null
    ? {
        label: ATTENTION_TAB_LABEL[attentionTabItem.kind],
        kind: attentionTabItem.kind,
        count: countByKind(attnItems, attentionTabItem.kind),
        onOpen: () => onSelectTab('beacon'),
      }
    : null
  if (beacon !== null) {
    tabs.push({ id: 'beacon', label: beacon.label, kind: beacon.kind, count: beacon.count, glow: true })
  }
  // Team and Board wait for the run id: it keys their state, so a late first status must not recreate an opened Team.
  if (teamViewsAvailable) {
    tabs.push({ id: 'team', label: 'Team' }, { id: 'board', label: 'Board' })
  }
  // Cost всегда последняя.
  tabs.push({ id: 'cost', label: 'Cost' })
  const activeTabId = wsState.view === 'feed' ? 'feed' : wsState.view === 'cost' ? 'cost' : wsState.view === 'team' ? 'team' : wsState.view === 'board' ? 'board' : 'detail'
  function onSelectTab(id: string): void {
    if (id === 'feed') { openFeed(); return }
    if (id === 'cost') { openCost(); return }
    if (id === 'team') { openTeam(); return }
    if (id === 'board') { openBoard(); return }
    if (id === 'beacon') {
      if (attentionTabItem !== null) {
        setSelection({ kind: 'stage', stageId: attentionTabItem.stageId })
        openAttention(attentionTabItem.stageId)
      }
      return
    }
    // Повторный клик по вкладке помощника не должен терять выбор.
    if (selection?.kind === 'assistant') { openAssistant(); return }
    if (workspaceStage === null) return
    if (contextKind !== null) openAttention(workspaceStage.id)
    else if (workspaceStage.showDialog) openHistory('dialog-history')
    else if (workspaceStage.showPlan) openHistory('plan-history')
    else openFeed()
  }

  const budgetBanner = stageBudgetView !== undefined && stageBudgetHold !== null ? { title: holdTitle(stageBudgetView), subtitle: holdText(stageBudgetView, budgetScopes.names) } : undefined
  // Feed берёт стадию из рейла, а очередь могла показать другую.
  function handleViewFailedFeed(): void {
    if (workspaceStage === null) return
    setSelection({ kind: 'stage', stageId: workspaceStage.id })
    openFeed()
  }
  const attentionBanner = inAttention && contextKind !== null ? (
    <AttentionBanner
      kind={contextKind}
      budget={contextKind === 'paused' ? budgetBanner : undefined}
      onViewFeed={contextKind === 'failed' ? handleViewFailedFeed : undefined}
    />
  ) : undefined
  let detailPanel: ReactElement | null = null
  if (workspaceStage !== null) {
    if (wsState.view === 'attention') {
      detailPanel = contextKind === 'question'
        ? <DialogChannel key="dialog" stage={workspaceStage} attention banner={attentionBanner} scrollTarget={scrollToDialogTarget} onTargetConsumed={handleDialogTargetConsumed} />
        : <PlanPanel key="plan" stage={workspaceStage} attention={contextKind === 'approval'} banner={attentionBanner} statusAvailable={statusAvailable} onContinue={continueHandler} budgetHeld={budgetContinue !== undefined} conditionalApproval={capabilities.conditionalApproval} />
    } else if (wsState.view === 'plan-history') {
      detailPanel = showPlan
        ? <PlanPanel key="plan" stage={workspaceStage} attention={false} statusAvailable={statusAvailable} onContinue={continueHandler} budgetHeld={budgetContinue !== undefined} conditionalApproval={capabilities.conditionalApproval} />
        : showDialog ? <DialogChannel key="dialog" stage={workspaceStage} attention={false} scrollTarget={scrollToDialogTarget} onTargetConsumed={handleDialogTargetConsumed} /> : null
    } else if (wsState.view === 'dialog-history') {
      detailPanel = showDialog
        ? <DialogChannel key="dialog" stage={workspaceStage} attention={false} scrollTarget={scrollToDialogTarget} onTargetConsumed={handleDialogTargetConsumed} />
        : showPlan ? <PlanPanel key="plan" stage={workspaceStage} attention={false} statusAvailable={statusAvailable} onContinue={continueHandler} budgetHeld={budgetContinue !== undefined} conditionalApproval={capabilities.conditionalApproval} /> : null
    }
  }

  return (
    // Снаружи SideAgentProvider: Feed, Team и боковой агент должны видеть одну хост-зону.
    <UnknownCommandNameContext.Provider value={unknownCommandName}>
    <MessageTimeZoneProvider timeZone={timeZone} utcOffsetMinutes={utcOffsetMinutes}>
    <DialogOpenContext.Provider value={reportDialogOpen}>
    <BudgetUiContext.Provider value={budgetUi}>
    {/* SideAgentProvider MUST wrap FileBrowserProvider: it calls useSideAgentContext(), and reversing the order silently gives it a no-op context. */}
    <SideAgentProvider
      runId={runId}
      enabled={capabilities.sideAgent}
      blocked={otherModalsOpen}
      onOpenChange={setSideAgentOpen}
      attentionShortcut={attentionShortcut}
      currentStageId={selectedStageId ?? ''}
      stages={stages.map((s) => ({ id: s.id, title: s.id }))}
      mentionsEnabled={capabilities.collaboration}
    >
      {/* Выше FileBrowserProvider: черновики и отправка живут весь ран и переживают размонтирование Files. */}
      <StageActionsContext.Provider value={stageActions}>
      <CommentProvider runId={runId}>
      <CommentRecipientsContext.Provider value={commentRoster}>
      <FileBrowserProvider flowName={flowName} startedAt={startedAt} enabled={capabilities.fileBrowser} onOpenChange={setFilesOpen} attentionShortcut={attentionShortcut}>
      <GlobalHeader
        flowName={flowName}
        description={description}
        connected={connected}
        startedAt={startedAt}
        elapsedMs={elapsedMs}
        idleMs={idleMs}
        backoffMs={backoffMs}
        runCost={runCost}
        coverageIssues={coverageIssues}
        accounting={accounting}
        onOpenCost={handleOpenCost}
        notificationsPermission={notificationsPermission}
        notificationsEnabled={notificationsEnabled}
        onRequestEnableNotifications={onRequestEnableNotifications}
        onDisableNotifications={onDisableNotifications}
        capabilities={capabilities}
        hidden={feedFocus.active}
      />

      <ReviewBanner
        flowPauseState={flowPauseState}
        noteCount={reviewNoteCount}
        onSend={handleReviewSend}
        onCancel={handleReviewCancel}
      />

      <main id="main">
        <MaximizeProvider>
          <DashboardShell
            feedFocus={feedFocus.active}
            onRailDrawerChange={setRailDrawerOpen}
            rail={
              <StagesList
                stages={stages}
                times={times}
                selectedStageId={workspaceStageId}
                onSelect={handleSelectStage}
                progressDone={stages.filter((s) => s.status === 'done').length}
                progressTotal={stages.length}
                accounting={accounting}
                version={version}
                assistants={assistantsByStage}
                selectedTaskId={selectedTaskId}
                onSelectTask={handleSelectAssistantTask}
                canAddStage={capabilities.addStage}
                onAddStage={() => setAddStageOpen(true)}
                statusAvailable={statusAvailable}
                collaborationEnabled={capabilities.collaboration}
                runEpoch={runEpoch}
              />
            }
            tabs={
              <>
                <WorkspaceTabs tabs={tabs} activeId={activeTabId} onSelect={onSelectTab} />
                {runConversationsAvailable && (
                  <>
                  <button
                    type="button"
                    className={`run-conversations-toggle${runUnreadCount > 0 ? ' has-unread' : ''}${runUnreadCount > 0 && !runConversationsOpen ? ' is-pulsing' : ''}`}
                    aria-label={runUnreadCount > 0 ? `Run conversations, ${runUnreadCount} with new messages` : 'Run conversations'}
                    aria-controls={RUN_CONVERSATIONS_ID}
                    aria-expanded={runConversationsOpen}
                    onClick={() => setRunConversationsOpen((open) => !open)}
                  >
                    <span aria-hidden="true">💬</span>
                    <span className="run-conversations-toggle-label" aria-hidden="true">Conversations</span>
                    {runUnreadCount > 0 && <span className="run-conversations-toggle-count" aria-hidden="true">{runUnreadCount}</span>}
                  </button>
                  {/* The button's name change is not announced. */}
                  <span className="run-conversations-announce" role="status">
                    {runUnreadCount > 0 ? `${runUnreadCount} ${runUnreadCount === 1 ? 'conversation' : 'conversations'} with new messages` : ''}
                  </span>
                  </>
                )}
              </>
            }
            workspace={
              // Always rendered, so toggling the mode never remounts the views.
              <div className={`workspace-split${runConversationsAvailable ? ' with-run-conversations' : ''}`}>
              <div className="workspace-primary">
                {/* Над глобальными видами имя стадии подразумевало бы несуществующий фильтр. */}
                {workspaceStage !== null && wsState.view !== 'cost' && wsState.view !== 'team' && wsState.view !== 'board' && (
                  <WorkspaceHeader
                    stage={workspaceStage}
                    connected={connected}
                    statusAvailable={statusAvailable}
                    showControls={wsState.view === 'feed' && selection?.kind === 'stage'}
                    showStageButtons={selection?.kind === 'stage'}
                    controlsEnabled={flowPauseState === 'none' && (!pauseOnFocus.hasActiveOp(workspaceStage.id) || (workspaceStage.status === 'paused' && pauseOnFocus.isOwned(workspaceStage.id)))}
                    onContinue={continueHandler}
                    budgetHeld={budgetContinue !== undefined}
                    feedFocus={focusAvailable ? { active: feedFocus.active, onToggle: feedFocus.toggle, target: stageFeedShown ? 'feed' : 'view', onShowFeed: stageFeedShown ? undefined : openFeed } : undefined}
                    pendingAttention={beacon ?? undefined}
                    replyNeeded={wsState.view === 'feed' && feedReplies.stageId === workspaceStage.id ? feedReplies.count : 0}
                    onReplyJump={() => replyJumpRef.current?.()}
                    attentionNav={
                      inAttention && attnIndex >= 0 && attnItems.length > 1
                        ? { pos: attnIndex + 1, total: attnItems.length, onPrev: () => goAttention(-1), onNext: () => goAttention(1) }
                        : undefined
                    }
                    actions={
                      showPeople ? (
                        <button
                          type="button"
                          className="team-icon-btn stage-people-toggle"
                          aria-label="Show people"
                          title="People"
                          aria-controls={STAGE_PEOPLE_ID}
                          aria-expanded={peopleOpen}
                          onClick={() => setPeopleOpen(!peopleOpen)}
                        >
                          <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                            <circle cx="9" cy="8" r="3" /><path d="M3 21v-3a6 6 0 0 1 12 0v3M16 5a3 3 0 0 1 0 6m2 4a5 5 0 0 1 3 5" />
                          </svg>
                          <span>People</span>
                        </button>
                      ) : canAttachToWorkspaceStage ? (
                        // Без People-панели это единственное место прикрепить helper.
                        <button type="button" className="workspace-action" onClick={() => setAttachHelperStageId(workspaceStage.id)}>
                          Attach helper…
                        </button>
                      ) : undefined
                    }
                  />
                )}
                {wsState.view === 'cost' && wsState.costView === 'details' && usageAnalytics !== null ? (
                  <UsageDetails analytics={usage} onBack={closeCostDetails} live={statusAvailable} />
                ) : wsState.view === 'cost' ? (
                  <CostPanel
                    stages={stages}
                    times={times}
                    elapsedMs={elapsedMs}
                    runCost={runCost}
                    runOverheadCost={runOverheadCost}
                    coverageIssues={coverageIssues}
                    accounting={accounting}
                    onOpenDetails={usageAnalytics !== null ? openCostDetails : undefined}
                    usageCounts={usageAnalytics?.counts ?? undefined}
                  />
                ) : wsState.view === 'team' ? (
                  // Rendered below: Team stays mounted once opened.
                  null
                ) : wsState.view === 'board' && teamViewsAvailable ? (
                  // BoardLoadState separates loading, unavailable and stale data from "no tasks".
                  <BoardLoadState board={meshBoard}>
                    <BoardView key={runId} board={meshBoard} participants={meshParticipants} stages={teamStagesOf(stages)} />
                  </BoardLoadState>
                ) : wsState.view === 'feed' || wsState.view === 'board' || workspaceStage === null ? (
                  <div className="stage-feed-layout">
                    <FeedWorkspace
                      key={runId}
                      events={stageEvents}
                      arrivals={workspaceStage === null ? 0 : (arrivals.stages.get(workspaceStage.id) ?? 0)}
                      stageId={workspaceStage?.id ?? null}
                      emptyHint={workspaceStage === null ? 'Select a stage to see its feed' : 'No events for this stage yet'}
                      onOpenDialog={handleOpenDialogFromFeed}
                      noteTarget={noteTarget}
                      draftStore={draftStore}
                      holdActive={workspaceStage !== null && pauseOnFocus.hasActiveOp(workspaceStage.id)}
                      onSendNote={pauseOnFocus.handleSend}
                      pauseOnFocusEnabled={pauseOnFocus.enabled}
                      onTogglePauseOnFocus={pauseOnFocus.setEnabled}
                      composerPaused={
                        workspaceStage !== null &&
                        workspaceStage.status === 'paused' &&
                        pauseOnFocus.isOwned(workspaceStage.id)
                      }
                      onComposerFocus={() =>
                        workspaceStage !== null && pauseOnFocus.onFocus(workspaceStage.id, workspaceStage.status)
                      }
                      onComposerBlur={(hasDraft) =>
                        workspaceStage !== null && pauseOnFocus.onBlur(workspaceStage.id, hasDraft)
                      }
                      onComposerResumeNow={() =>
                        workspaceStage !== null && pauseOnFocus.resumeNow(workspaceStage.id)
                      }
                      // Without stageMesh: plain Feed (no conversation poll) and the plain Restart-with-note composer.
                      mesh={stageMesh ? { roster: mergedRoster, profiles: stageProfiles, stages, pick: peoplePick, deliveries: meshDeliveryReceipts, sideFailures: meshSideFailures } : undefined}
                      reviseAvailable={reviseAvailable}
                      paused={workspaceStage?.status === 'paused' || flowPauseState !== 'none'}
                      onReplyNeededChange={reportFeedReplies}
                      replyJumpRef={replyJumpRef}
                      aboveFeed={
                        wsState.view === 'feed' && selection?.kind === 'stage' && workspaceStage !== null ? (
                          <StageNote
                            key={`${runEpoch}:${workspaceStage.id}`}
                            stage={workspaceStage}
                            initialDraft={stageNoteDrafts.current.drafts.get(workspaceStage.id)}
                            initialPresentation={stageNotePreferences.current.preferences.get(workspaceStage.id)}
                            onDraftChange={updateStageNoteDraft}
                            onPresentationChange={updateStageNotePreference}
                            onChanged={refresh}
                          />
                        ) : undefined
                      }
                    />
                    {showPeople && workspaceStage !== null && (
                      <StagePeoplePanel
                        stageId={workspaceStage.id}
                        helperTasks={Object.values(assistantsByStage).flatMap((entry) => entry.tasks)}
                        participants={meshParticipants}
                        stages={stages}
                        profiles={assistantProfiles}
                        onAgentAdded={addParticipant}
                        onAttachHelper={canAttachToWorkspaceStage ? setAttachHelperStageId : undefined}
                        open={peopleOpen}
                        drawer={peopleDrawer}
                        onClose={closePeople}
                        // The composer exists only while noteTarget is set.
                        onPick={
                          noteTarget !== null
                            ? (p) => setPeoplePick((prev) => ({ participantId: p.id, seq: (prev?.seq ?? 0) + 1 }))
                            : undefined
                        }
                      />
                    )}
                  </div>
                ) : wsState.view === 'assistant' ? (
                  <AssistantTaskView
                    task={selectedTask}
                    allTasks={selectedTaskStageTasks}
                    maxDepth={assistantMaxDepth}
                    runId={runId}
                    liveActivity={liveActivity}
                    connected={connected}
                  />
                ) : detailPanel === null ? (
                  <div className="detail-empty empty-hint">Nothing to show for this stage</div>
                ) : (
                  <div className="detail-panels">
                    {/* Без переключателя план стал бы недоступен: клик всегда открывает dialog-history. */}
                    {!inAttention && showPlan && showDialog && (
                      <div className="history-switch" role="group" aria-label="History view">
                        <button
                          type="button"
                          className={`history-switch-btn${wsState.view === 'plan-history' ? ' active' : ''}`}
                          aria-pressed={wsState.view === 'plan-history'}
                          onClick={() => openHistory('plan-history')}
                        >
                          Plan
                        </button>
                        <button
                          type="button"
                          className={`history-switch-btn${wsState.view === 'dialog-history' ? ' active' : ''}`}
                          aria-pressed={wsState.view === 'dialog-history'}
                          onClick={() => openHistory('dialog-history')}
                        >
                          Dialog
                        </button>
                      </div>
                    )}
                    {detailPanel}
                  </div>
                )}
                {/* Kept mounted: drafts, in-flight sends with their idempotency keys and reading position live in it. */}
                {teamOpenedRun === runId && teamViewsAvailable && (
                  <div style={{ display: wsState.view === 'team' ? 'contents' : 'none' }}>
                    <TeamView key={runId} runId={runId} active={wsState.view === 'team'} roster={mergedRoster} onParticipantAdded={addParticipant} board={meshBoard} stages={stages} events={events} meshArrivals={arrivals.mesh} profiles={assistantProfiles} />
                  </div>
                )}
              </div>
              {/* Stays mounted while closed: conversation and draft survive, and usePanelResize keeps a stable parent. */}
              {runConversationsAvailable && (
                <RunConversationsPanel
                  key={runId}
                  open={runConversationsOpen}
                  hidden={feedFocus.active}
                  onClose={closeRunConversations}
                  participants={meshParticipants}
                  threads={meshRoster.threads}
                  summaries={meshRoster.summaries ?? NO_SUMMARIES}
                  unreadThreadIds={runSeen.unreadThreadIds}
                  seenSeqs={runSeen.seenSeqs}
                  onSeen={runSeen.markSeen}
                />
              )}
              </div>
            }
          />
        </MaximizeProvider>
      </main>

      {reviewModalOpen && (
        <ReviewNotesModal pausedStages={flowPausedStages} onClose={() => setReviewModalOpen(false)} attentionShortcut={attentionShortcut} />
      )}

      {attachHelperStageId !== null && !hideAttachHelpers && (
        <AttachHelperDialog
          stageId={attachHelperStageId}
          stageTitle={attachHelperStageId}
          profiles={attachHelperStageId === workspaceStage?.id ? stageProfiles : []}
          onAttached={() => setAttachHelperStageId(null)}
          onCancel={() => setAttachHelperStageId(null)}
        />
      )}

      {budgetDialog !== null && (
        <BudgetDialog key={budgetDialog.scope} scope={budgetDialog.scope} opener={budgetDialog.opener} onClose={closeBudgetDialog} onView={budgets.apply} onChanged={refresh} />
      )}

      {addStageOpen && (
        <AddStageDialog
          capabilityEnabled={capabilities.addStage}
          graphRevision={graphRevision}
          stages={stages.map((s) => ({ id: s.id, title: s.id }))}
          onCommitted={() => { setAddStageOpen(false); refresh() }}
          onCancel={() => setAddStageOpen(false)}
        />
      )}
      </FileBrowserProvider>
      </CommentRecipientsContext.Provider>
      </CommentProvider>
      </StageActionsContext.Provider>
    </SideAgentProvider>
    </BudgetUiContext.Provider>
    </DialogOpenContext.Provider>
    </MessageTimeZoneProvider>
    </UnknownCommandNameContext.Provider>
  )
}

function buildWebSocketUrl(): string {
  const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'

  return `${protocol}//${window.location.host}/ws`
}
