import { useId, useLayoutEffect, useRef, useState, type ReactElement, type ReactNode, type Ref } from 'react'
import type { AssistantTask } from '../../types/assistant-task'
import type { MeshParticipant, MeshThread, MeshThreadSummaries } from '../../api/mesh-client'
import { activityLabel, activityPresence, participantLabel, participantRole, stagePresence, threadLabel, type Presence } from '../../lib/mesh-roster'
import { MeshAvatar } from './MeshAvatar'
import { ExecutorBadge } from '../ExecutorBadge'
import { STAGE_STATUS_LABELS, type Stage, type StageStatus } from '../../types'
import { ThreadList } from './ThreadList'
import { TabList, tabPanelProps } from '../tab-list'
import { participantScope, statusLevel, statusText } from '../../lib/budget-format'
import { useBudgetUi } from '../budget-dialog/budget-context'

export type RunTeamListStage = { id: string; status: string }

export function teamStagesOf(stages: Stage[]): RunTeamListStage[] {
  return stages.map((s) => ({ id: s.id, status: s.status }))
}

export type RunTeamListProps = {
  participants: MeshParticipant[]
  // Conversations is Team-only; focusStageId shows only People.
  threads?: MeshThread[]
  // Flow order and live status: Participant.Reachable only tracks whether a stage/task is terminal.
  stages: RunTeamListStage[]
  selectedParticipantId?: string | null
  selectedThreadId?: string | null
  onSelectParticipant?: (participant: MeshParticipant) => void
  onSelectThread?: (thread: MeshThread) => void
  onAddRunAgent: () => void
  listView?: 'conversations' | 'people'
  onListViewChange?: (view: 'conversations' | 'people') => void
  search?: string
  onSearchChange?: (value: string) => void
  summaries?: MeshThreadSummaries
  unreadThreadIds?: ReadonlySet<string>
  newOnly?: boolean
  onNewOnlyChange?: (next: boolean) => void
  onCreateConversation?: (opener: HTMLButtonElement) => void
  actionButtonRef?: Ref<HTMLButtonElement>
  // Focus mode only; a helper works for one stage, a run agent for the whole run.
  onAttachHelper?: () => void
  // Also prefixes heading ids, so an embedded roster does not duplicate Team's.
  id?: string
  // false: the embedding view owns layout and open is ignored.
  drawer?: boolean
  open?: boolean
  // One stage's people panel; finished participants are disabled, no conversations.
  focusStageId?: string
  onPick?: (participant: MeshParticipant) => void
  pickHint?: string
  helperTasks?: readonly AssistantTask[]
  onClose?: () => void
}

function stageStatusLabel(status: string): string {
  return STAGE_STATUS_LABELS[status as StageStatus] ?? status
}

// Reachable never distinguishes paused from running, so a paused stage reads "Paused". null: nothing to say.
function participantStatus(p: MeshParticipant, stage: RunTeamListStage | undefined): string | null {
  // Shorter than the rail's "Awaiting colleague".
  if (p.kind === 'stage_agent' && stage !== undefined) return stage.status === 'awaiting_peer' ? 'Waiting' : stageStatusLabel(stage.status)
  if (stage?.status === 'paused') return 'Paused'
  if (p.activity === 'done' && p.unreachable_reason !== undefined && p.unreachable_reason !== '') return p.unreachable_reason
  const activity = activityLabel(p.activity)
  if (activity !== null) return activity
  if (!p.reachable) return p.unreachable_reason && p.unreachable_reason !== '' ? p.unreachable_reason : 'Unreachable'
  return null
}

function participantPresence(p: MeshParticipant, stage: RunTeamListStage | undefined): Presence {
  if (stage !== undefined && (p.kind === 'stage_agent' || stage.status === 'paused')) return stagePresence(stage.status)
  return activityPresence(p.activity, p.reachable)
}

// Unreachable is not only terminal: a script stage has no agent.
function isFinished(p: MeshParticipant, stage: RunTeamListStage | undefined): boolean {
  if (p.kind === 'stage_agent') return stage?.status === 'done' || stage?.status === 'failed'
  return true
}

function focusStatus(p: MeshParticipant, stage: RunTeamListStage | undefined): string | null {
  if (!p.reachable) {
    if (isFinished(p, stage)) return "Finished — can't write"
    const reason = p.unreachable_reason ?? ''
    return reason === '' ? "Can't write" : reason.charAt(0).toUpperCase() + reason.slice(1)
  }
  if (p.kind === 'stage_agent' && stage?.status === 'pending') return 'Not started — reads it when it starts'
  return participantStatus(p, stage)
}

// The read-only guarantee frozen into the task; stage agents carry none. The tooltip tells when admission differed.
const SANDBOX_TEXT: Record<string, { text: string; title: string }> = {
  os: { text: 'read-only', title: 'Read-only, enforced by an OS sandbox' },
  none: { text: 'no sandbox', title: 'No OS read-only sandbox: only the container or the prompt limits it' },
}

function sandboxLabel(p: MeshParticipant): { text: string; title: string } | null {
  const current = SANDBOX_TEXT[p.readonly_enforcement ?? '']
  if (current === undefined) return null
  const admitted = SANDBOX_TEXT[p.admitted_readonly_enforcement ?? '']
  if (admitted === undefined || p.admitted_readonly_enforcement === p.readonly_enforcement) return current
  return { text: current.text, title: `${current.title}. When it was added: ${admitted.title.charAt(0).toLowerCase()}${admitted.title.slice(1)}` }
}

// Stages unknown to /api/status go last, in roster order.
function stageOrder(stageParticipants: MeshParticipant[], stages: RunTeamListStage[]): string[] {
  const order = stages.map((s) => s.id).filter((id) => stageParticipants.some((p) => p.stage_id === id))
  for (const p of stageParticipants) {
    const id = p.stage_id as string
    if (!order.includes(id)) order.push(id)
  }
  return order
}

// With focusStageId it is the stage Feed's People panel.
export function RunTeamList({
  participants, threads = [], stages, selectedParticipantId = null, selectedThreadId = null,
  onSelectParticipant, onSelectThread, onAddRunAgent, id = 'team-roster', drawer = true, open = false,
  focusStageId, onPick, pickHint, onAttachHelper, listView = 'conversations', onListViewChange,
  search = '', onSearchChange, summaries = {}, unreadThreadIds, newOnly = false, onNewOnlyChange,
  onCreateConversation, actionButtonRef, helperTasks = [], onClose,
}: RunTeamListProps): ReactElement {
  const listTabsId = useId()
  const { views: budgetViews } = useBudgetUi()
  const newFilterRef = useRef<HTMLButtonElement>(null)
  const focusedThreadRowRef = useRef<HTMLButtonElement | null>(null)
  const [stagesExpanded, setStagesExpanded] = useState(true)
  const focused = focusStageId !== undefined
  const runParticipants = participants.filter((p) => p.scope === 'run' && p.kind !== 'user')
  const stageParticipants = participants.filter((p) => p.scope === 'stage' && p.stage_id !== undefined && p.stage_id !== '')
  const query = search.trim().toLocaleLowerCase()
  const matchesPerson = (p: MeshParticipant): boolean =>
    `${participantLabel(p)} ${p.alias ?? ''} ${p.alias ? `@${p.alias}` : ''}`.toLocaleLowerCase().includes(query)
  const matchingRunParticipants = runParticipants.filter(matchesPerson)
  const visibleRunParticipants = [
    ...matchingRunParticipants.filter((p) => participantPresence(p, undefined) === 'working'),
    ...matchingRunParticipants.filter((p) => participantPresence(p, undefined) !== 'working'),
  ]
  const visibleStageParticipants = stageParticipants.filter(matchesPerson)
  const unreadCount = threads.filter((t) => unreadThreadIds?.has(t.id)).length
  const visibleThreads = threads.filter((t) => {
    if (newOnly && !unreadThreadIds?.has(t.id)) return false
    const members = t.members.map((id) => participants.find((p) => p.id === id)).filter((p): p is MeshParticipant => p !== undefined)
    const terms = [threadLabel(t, participants), t.title ?? '', summaries[t.id]?.last_message?.preview ?? '',
      ...members.flatMap((p) => [participantLabel(p), p.alias ?? '', p.alias ? `@${p.alias}` : ''])]
    return terms.some((term) => term.toLocaleLowerCase().includes(query))
  })
  useLayoutEffect(() => {
    if (!newOnly || focusedThreadRowRef.current?.isConnected !== false || document.activeElement !== document.body) return
    newFilterRef.current?.focus()
    focusedThreadRowRef.current = null
  }, [newOnly, visibleThreads])

  function renderRow(p: MeshParticipant, nested = false): ReactElement {
    const stage = stages.find((s) => s.id === p.stage_id)
    const budgetScope = participantScope(p)
    const budgetView = budgetScope === null ? undefined : budgetViews.get(budgetScope)
    const budgetStatus = statusText(budgetView)
    const name = participantLabel(p)
    const status = focused ? focusStatus(p, stage) : participantStatus(p, stage)
    const detail = status ?? (p.scope === 'run' ? participantRole(p.kind) : null)
    const sandbox = focused ? sandboxLabel(p) : null
    const helperTask = p.kind === 'helper' ? helperTasks.find((task) => p.id === `helper:${task.id}`) : undefined
    const disabled = focused && (onPick === undefined || !p.reachable)
    // Team shows only the Assistant's executor.
    const showExecutor = focused || p.kind === 'side_agent'
    return (
      <li key={p.id}>
        <button
          type="button"
          className={`team-person-row${nested ? ' nested' : ''}${p.id === selectedParticipantId ? ' active' : ''}`}
          data-kind={p.kind}
          data-status={p.kind === 'stage_agent' ? stage?.status : undefined}
          disabled={disabled}
          onClick={() => (focused ? onPick?.(p) : onSelectParticipant?.(p))}
        >
          <MeshAvatar name={name} kind={p.kind} />
          <span className="team-person-text">
            {showExecutor ? (
              <span className="team-person-title">
                <span className="team-person-name" title={name}>{name}</span>
                <ExecutorBadge command={p.command ?? ''} commandName={p.command_name} className="team-person-chip" />
              </span>
            ) : (
              <span className="team-person-name" title={name}>{name}</span>
            )}
            <span className="team-person-detail" title={detail ?? undefined}>
              {p.alias !== undefined && p.alias !== '' && <span className="team-person-handle">@{p.alias}</span>}
              {detail !== null && <span className="team-person-status">{detail}</span>}
              {budgetStatus !== null && budgetView !== undefined && <span className="budget-status" data-level={statusLevel(budgetView)}>{budgetStatus}</span>}
              {helperTask !== undefined && <span className="team-person-mode">{helperTask.mode === 'required' ? 'Required' : 'Advisory'}</span>}
              {sandbox !== null && (
                <span className="team-person-sandbox" data-enforcement={p.readonly_enforcement} title={sandbox.title}>
                  {sandbox.text}
                </span>
              )}
            </span>
          </span>
          <span className="team-presence" data-presence={participantPresence(p, stage)} aria-hidden="true" />
        </button>
      </li>
    )
  }

  // A helper whose stage agent is not in the roster still shows.
  function renderStage(stageId: string, source = stageParticipants): ReactElement[] {
    const members = source.filter((p) => p.stage_id === stageId)
    const agents = members.filter((p) => p.kind === 'stage_agent')
    const helpers = members.filter((p) => p.kind !== 'stage_agent')
    return [...agents.map((p) => renderRow(p)), ...helpers.map((p) => renderRow(p, agents.length > 0))]
  }

  const rootClass = `team-roster${drawer ? '' : ' team-roster-embedded'}${drawer && open ? ' open' : ''}`

  if (focused) {
    const visibleParticipants = stageParticipants.filter(matchesPerson)
    const thisStageRows = renderStage(focusStageId, visibleParticipants)
    const otherStages = stageOrder(visibleParticipants, stages).filter((s) => s !== focusStageId)
    const otherCount = visibleParticipants.filter((p) => p.stage_id !== focusStageId).length
    const agents = matchingRunParticipants.filter((p) => p.kind !== 'side_agent')
    const sideAgents = matchingRunParticipants.filter((p) => p.kind === 'side_agent')
    return (
      <nav id={id} className={rootClass} aria-label="People">
        <div className="team-roster-top">
          <div className="stage-people-heading"><h2 className="team-roster-title">People</h2>{onClose !== undefined && <button type="button" className="team-icon-btn" aria-label="Close people panel" onClick={onClose}>×</button>}</div>
          <p className="team-roster-hint">Click someone to mention them in this feed.</p>
          <input type="search" aria-label="Search people" placeholder="Find a name or @alias…" value={search} onChange={(event) => onSearchChange?.(event.target.value)} />
          {pickHint !== undefined && <p className="team-roster-hint">{pickHint}</p>}
        </div>
        <RosterGroup id={`${id}-stage`} label="This stage" count={thisStageRows.length}>
          <ul className="team-roster-list">{thisStageRows}</ul>
        </RosterGroup>
        <RosterGroup id={`${id}-run`} label="Run agents" count={agents.length}>
          <ul className="team-roster-list">{agents.map((p) => renderRow(p))}</ul>
        </RosterGroup>
        {otherStages.length > 0 && (
          <RosterGroup id={`${id}-other`} label="Other stages" count={otherCount}>
            <ul className="team-roster-list">{otherStages.flatMap((stageId) => renderStage(stageId, visibleParticipants))}</ul>
          </RosterGroup>
        )}
        {sideAgents.length > 0 && <RosterGroup id={`${id}-assistant`} label="Assistant" count={sideAgents.length}>
          <ul className="team-roster-list">{sideAgents.map((p) => renderRow(p))}</ul>
        </RosterGroup>}
        <div className="team-add-agent-bottom">
          <button type="button" className="btn team-add-run-agent" onClick={onAddRunAgent} title="An agent of the whole run: it talks to every stage">
            <span aria-hidden="true">+ </span>Add run agent…
          </button>
          {onAttachHelper !== undefined && (
            <button type="button" className="btn team-attach-helper" onClick={onAttachHelper} title="A helper of this stage: it works for the stage's agent">
              <span aria-hidden="true">+ </span>Attach helper to stage…
            </button>
          )}
        </div>
      </nav>
    )
  }

  return (
    <nav id={id} className={rootClass} aria-label="Team roster">
      <TabList
        idPrefix={listTabsId}
        ariaLabel="Team navigation"
        className="team-list-tabs"
        tabClassName="team-list-tab"
        selected={listView}
        onSelect={(view) => onListViewChange?.(view)}
        tabs={[{ id: 'conversations', label: 'Conversations' }, { id: 'people', label: 'People' }]}
      />
      <label className="team-roster-search">
        <span aria-hidden="true">⌕</span>
        <input
          type="search"
          aria-label={listView === 'conversations' ? 'Search conversations' : 'Search people'}
          placeholder={listView === 'conversations' ? 'Search conversations…' : 'Search people…'}
          value={search}
          onChange={(event) => onSearchChange?.(event.target.value)}
        />
      </label>
      <div className="team-roster-actions">
        <button
          ref={actionButtonRef}
          type="button"
          className="team-roster-action"
          onClick={listView === 'conversations' ? (event) => onCreateConversation?.(event.currentTarget) : onAddRunAgent}
        >
          <span aria-hidden="true">+ </span>{listView === 'conversations' ? 'New conversation' : 'Add run agent'}
        </button>
        {listView === 'conversations' && onNewOnlyChange !== undefined && (
          <button ref={newFilterRef} type="button" className={`team-new-filter${newOnly ? ' active' : ''}`}
            aria-pressed={newOnly} onClick={() => onNewOnlyChange(!newOnly)}>
            New to you <span className="team-new-filter-count">{unreadCount}</span>
          </button>
        )}
      </div>
      {listView === 'conversations' ? (
        <div className="team-roster-results" {...tabPanelProps(listTabsId, 'conversations')}
          onFocusCapture={(event) => {
            focusedThreadRowRef.current = (event.target as HTMLElement).closest<HTMLButtonElement>('.team-thread-item')
          }}>
          <section className="team-roster-group" aria-labelledby={`${id}-conversations`}>
            <h3 id={`${id}-conversations`} className="team-sr-only">Conversations<span className="team-roster-count" aria-hidden="true">{threads.length}</span></h3>
            {visibleThreads.length === 0 ? (
              <div className="team-roster-empty-state">
                <p className="team-thread-list-empty empty-hint">{newOnly ? "You're all caught up" : query === '' ? 'No conversations yet' : 'No matching conversations'}</p>
                {!newOnly && query === '' && <button type="button" className="btn" onClick={(event) => onCreateConversation?.(event.currentTarget)}>Start a conversation</button>}
                {!newOnly && <button type="button" className="btn" onClick={() => {
                  onListViewChange?.('people')
                  document.getElementById(`${listTabsId}-tab-people`)?.focus()
                }}>Browse people</button>}
              </div>
            ) : (
              <ThreadList threads={visibleThreads} participants={participants} summaries={summaries} unreadThreadIds={unreadThreadIds} selectedThreadId={selectedThreadId} onSelect={(t) => onSelectThread?.(t)} />
            )}
          </section>
        </div>
      ) : (
        <div className="team-roster-results" {...tabPanelProps(listTabsId, 'people')}>
          <section className="team-roster-group" aria-labelledby={`${id}-run`}>
            <h3 id={`${id}-run`}>This run</h3>
            {visibleRunParticipants.length === 0 ? (
              <p className="team-roster-empty empty-hint">{query === '' ? 'No run-scoped agents yet' : 'No matching run agents'}</p>
            ) : (
              <ul className="team-roster-list">{visibleRunParticipants.map((p) => renderRow(p))}</ul>
            )}
          </section>
          {stageParticipants.length > 0 && (
            <section className="team-roster-group" aria-labelledby={`${id}-stages`}>
              <h3 id={`${id}-stages`}>
                <button type="button" className="team-stages-toggle" aria-expanded={stagesExpanded}
                  aria-controls={`${id}-stage-rows`} onClick={() => setStagesExpanded((value) => !value)}>
                  <span aria-hidden="true">{stagesExpanded ? '▾' : '▸'}</span> Stages
                </button>
              </h3>
              <div id={`${id}-stage-rows`} hidden={!stagesExpanded}>
                {visibleStageParticipants.length === 0 ? (
                  <p className="team-roster-empty empty-hint">{query === '' ? 'No stages yet' : 'No matching stage agents'}</p>
                ) : (
                  <ul className="team-roster-list">{stageOrder(visibleStageParticipants, stages).flatMap((stageId) => renderStage(stageId, visibleStageParticipants))}</ul>
                )}
              </div>
            </section>
          )}
        </div>
      )}
    </nav>
  )
}

function RosterGroup({ id, label, count, children }: { id: string; label: string; count: number; children: ReactNode }): ReactElement {
  return (
    <section className="team-roster-group" aria-labelledby={id}>
      <h3 id={id}>
        {label}
        <span className="team-roster-count" aria-hidden="true">{count}</span>
      </h3>
      {count === 0 ? <p className="team-roster-empty empty-hint">No one yet</p> : children}
    </section>
  )
}
