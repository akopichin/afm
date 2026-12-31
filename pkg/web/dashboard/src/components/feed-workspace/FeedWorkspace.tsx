import { useCallback, useEffect, useMemo, useReducer, useRef, useState, type ReactElement, type ReactNode } from 'react'
import type { AfmEvent } from '../../types'
import { useEnteringLast } from '../../hooks/use-entering-last'
import { toFeedItems, buildFeedTimeline, feedFilterCounts, isForYou, type FeedFilter, type FeedItem } from './feed-view-model'
import { buildVirtualFeedRows, openSeriesTails, type VirtualFeedRow } from './feed-virtual-model'
import { followReducer } from './follow-policy'
import { splitImageMarkers } from './split-image-markers'
import { imageUrl, reportKey, isRowStateEmpty, useFeedRowState } from './feed-row-state'
import { createReportCache } from './report-cache'
import { RowFrame, FeedRowView, type RowEnv } from './FeedRowView'
import { VirtualFeedList, type FeedListHandle, type ListStart } from './VirtualFeedList'
import { JumpToLatestButton } from '../jump-to-latest'
import { FeedComposer, type FeedComposerMeshProps } from './FeedComposer'
import { selectConversation, selectThought } from './composer-draft'
import { createComposerDraftStore, useComposerContext, type ComposerDraftStore } from './composer-draft-store'
import type { MeshParticipant } from '../../api/mesh-client'
import { useStageConversation, type StageConversation } from '../../hooks/use-mesh'
import { useStageDiscussion } from '../../hooks/use-stage-discussion'
import { withStageDiscussion } from './stage-discussion-feed'
import { ConversationMessage } from '../team/ConversationMessage'
import { mentionHandles } from '../../lib/mesh-roster'
import { executorLabel, executorTooltip, useUnknownCommandName } from '../../lib/executor-label'
import { messageText } from '../../lib/agent-result'
import { canReplyInConversation, isAgentMessageToUser } from '../../lib/mesh-reply'
import { messageDelivered, sideAgentOutcome } from './mesh-receipt'
import { useBudgetUi } from '../budget-dialog/budget-context'

export { FeedGroupView } from './feed-rows'

type FeedWorkspaceProps = {
  events: AfmEvent[]
  // Cumulative accepted live events: unlike the capped list length it keeps growing. Feeds the unseen count.
  arrivals?: number
  stageId: string | null
  // Текст пустого состояния.
  emptyHint?: string
  onOpenDialog?: (stageId: string, phase: string, id: string) => void
  // null — messenger-поле не показываем.
  noteTarget?: string | null
  onSendNote?: (stageId: string, text: string) => Promise<void>
  // undefined — без режимов Message/Revise.
  mesh?: FeedComposerMeshProps
  pauseOnFocusEnabled?: boolean
  onTogglePauseOnFocus?: (v: boolean) => void
  // На паузе, и поставили её мы.
  composerPaused?: boolean
  onComposerFocus?: () => void
  onComposerBlur?: (hasDraft: boolean) => void
  onComposerResumeNow?: () => void
  // 'stage' (дефолт) разбирает маркеры [AFM image: …] в <FeedImage> с per-stage URL.
  imagePolicy?: 'stage' | 'none'
  // Without mesh the composer is the Restart note itself, shown only when available.
  reviseAvailable?: boolean
  // Owned by the caller so drafts outlive this view.
  draftStore?: ComposerDraftStore
  // Hold has an operation on the composer's stage.
  holdActive?: boolean
  paused?: boolean
  onReplyNeededChange?: (stageId: string | null, count: number) => void
  // Set to a function that jumps to the next question awaiting a reply.
  replyJumpRef?: { current: (() => void) | null }
  // Stays outside the scroll area.
  aboveFeed?: ReactNode
}

export function feedItemSignature(item: { stageId: string; kind: string; actor: string; text: string }): string {
  return JSON.stringify([item.stageId, item.kind, item.actor, item.text])
}

const JUMP_HIGHLIGHT_MS = 1600
const ENTRANCE_MS = 2400

type FilterChoice = { stageId: string | null; filter: FeedFilter }
type PendingStart = ListStart & { listKey: string }

export function FeedWorkspace({
  events,
  arrivals = 0,
  stageId,
  emptyHint,
  onOpenDialog,
  noteTarget = null,
  onSendNote,
  pauseOnFocusEnabled = false,
  onTogglePauseOnFocus,
  composerPaused = false,
  onComposerFocus,
  onComposerBlur,
  onComposerResumeNow,
  imagePolicy = 'stage',
  mesh,
  reviseAvailable = true,
  draftStore,
  holdActive = false,
  paused = false,
  onReplyNeededChange,
  replyJumpRef,
  aboveFeed,
}: FeedWorkspaceProps): ReactElement {
  // Drafts are per stage and survive switching stages.
  const [ownDraftStore] = useState(createComposerDraftStore)
  const drafts = draftStore ?? ownDraftStore
  // Only the reply context is read, so typing does not re-render the feed.
  const context = useComposerContext(drafts, noteTarget)
  // A restored draft never takes focus.
  const [focusRequest, setFocusRequest] = useState({ stageId: '', seq: 0 })
  const requestFocus = useCallback((id: string): void => setFocusRequest((prev) => ({ stageId: id, seq: prev.seq + 1 })), [])
  const list = useRef<FeedListHandle>(null)

  const unknownPrefix = useUnknownCommandName()
  const { names: budgetNames } = useBudgetUi()
  const items = useMemo(() => toFeedItems(events, unknownPrefix, budgetNames), [events, unknownPrefix, budgetNames])
  // Only in a stage feed with the mesh on.
  const conversation = useStageConversation(mesh !== undefined ? stageId : null)
  const stageStatus = mesh?.stages.find((s) => s.id === stageId)?.status
  const discussionLog = useStageDiscussion(mesh !== undefined ? stageId : null, stageStatus === 'done' || stageStatus === 'failed')
  const { messages: conversationMessages, unanswered, legacy } = useMemo(
    () => withStageDiscussion(conversation.messages, discussionLog, stageId ?? ''),
    [conversation.messages, discussionLog, stageId],
  )
  const participants = mesh?.roster.participants ?? EMPTY_PARTICIPANTS

  // The filter choice belongs to its stage, so it resets during render.
  const [choice, setChoice] = useState<FilterChoice>({ stageId, filter: 'all' })
  if (choice.stageId !== stageId) setChoice({ stageId, filter: 'all' })
  const filter = choice.stageId === stageId ? choice.filter : 'all'
  const listKey = `${stageId ?? ''}|${filter}`
  const fullTimeline = useMemo(() => buildFeedTimeline(items, conversationMessages, 'all'), [items, conversationMessages])
  const timeline = useMemo(() => (filter === 'all' ? fullTimeline : buildFeedTimeline(items, conversationMessages, filter)), [fullTimeline, items, conversationMessages, filter])
  const filterCounts = useMemo(() => feedFilterCounts(items, conversationMessages), [items, conversationMessages])
  const messageById = useMemo(() => new Map(conversationMessages.map((m) => [m.id, m])), [conversationMessages])

  // What outlives an unmounted row, per stage.
  const { state: rowState, actions: rowActions } = useFeedRowState(stageId ?? '')
  const [reports] = useState(createReportCache)
  useEffect(() => () => reports.clear(), [reports, stageId])
  const model = useMemo(() => buildVirtualFeedRows(timeline, rowState.openTools), [timeline, rowState.openTools])
  useEffect(() => {
    if (isRowStateEmpty(rowState)) return
    rowActions.sync({
      itemKeys: new Set(items.map((item) => item.key)),
      reportKeys: new Set(items.flatMap((item) => (item.reportVerificationId === undefined ? [] : [reportKey(item.stageId, item.reportVerificationId)]))),
      messageIds: new Set(conversationMessages.map((m) => m.id)),
      imageUrls: liveImageUrls(items),
      seriesTails: openSeriesTails(fullTimeline, rowState.openTools),
    })
  }, [rowState, rowActions, items, conversationMessages, fullTimeline])

  // The feed follows the bottom until the reader scrolls up.
  const [following, dispatchFollow] = useReducer(followReducer, true)
  const [followStage, setFollowStage] = useState(stageId)
  if (followStage !== stageId) {
    setFollowStage(stageId)
    dispatchFollow({ type: 'reset' })
  }
  // Where the list reopens after a filter change.
  const [pendingStart, setPendingStart] = useState<PendingStart | null>(null)
  const start = pendingStart?.listKey === listKey ? pendingStart : null
  function changeFilter(next: FeedFilter): void {
    const anchor = following ? null : (list.current?.anchor() ?? null)
    const nextKey = `${stageId ?? ''}|${next}`
    setPendingStart(anchor === null ? null : { listKey: nextKey, key: anchor.key, align: 'start', offset: -anchor.offset })
    // Без якоря список откроется на хвосте, и follow должен вести его.
    if (anchor === null) dispatchFollow({ type: 'reset' })
    setChoice({ stageId, filter: next })
  }

  // A message not in the loaded data is reported and the position stays.
  const [highlight, setHighlight] = useState<{ id: string } | null>(null)
  const [outsideHistory, setOutsideHistory] = useState(false)
  function jumpTo(id: string): void {
    const target = messageById.get(id)
    setOutsideHistory(target === undefined)
    if (target === undefined) return
    dispatchFollow({ type: 'navigate' })
    setHighlight({ id })
    if (filter === 'author' && !isForYou(target)) {
      setPendingStart({ listKey: `${stageId ?? ''}|all`, key: id, align: 'center' })
      setChoice({ stageId, filter: 'all' })
    } else {
      list.current?.scrollToRow(id, 'center')
    }
  }
  useEffect(() => {
    if (highlight === null) return
    const timer = setTimeout(() => setHighlight(null), JUMP_HIGHLIGHT_MS)
    return () => clearTimeout(timer)
  }, [highlight])
  function jumpToLatest(): void {
    setHighlight(null)
    setOutsideHistory(false)
    setPendingStart(null)
    dispatchFollow({ type: 'jump-to-latest' })
    list.current?.scrollToLatest()
  }
  const onToggleRow = useCallback((rowKey: string, open: boolean): void => {
    list.current?.hold(rowKey)
    // Свёртывание follow не трогает: геометрия в момент клика старая, решает watchBottom после раскладки.
    if (open) dispatchFollow({ type: 'expanded' })
    else list.current?.watchBottom()
  }, [])

  // Анимация только когда контент свежей строки изменился.
  const lastItem = items[items.length - 1]
  const lastKey = lastItem?.key ?? null
  const lastSig = lastItem ? feedItemSignature(lastItem) : null
  const resetToken = stageId
  const { animate, onEntered } = useEnteringLast(lastSig, resetToken)
  const enteringKey = animate && lastItem?.kind !== 'tool' ? lastKey : null
  useEffect(() => {
    if (!animate) return
    const timer = window.setTimeout(onEntered, ENTRANCE_MS)
    return () => window.clearTimeout(timer)
  }, [animate, onEntered, lastKey])
  const newestMessage = conversationMessages.at(-1)
  const messageEntrance = useEnteringLast(newestMessage?.id ?? null, resetToken)
  useEffect(() => {
    if (!messageEntrance.animate) return
    const timer = window.setTimeout(messageEntrance.onEntered, ENTRANCE_MS)
    return () => window.clearTimeout(timer)
  }, [messageEntrance.animate, messageEntrance.onEntered, newestMessage?.id])

  const activeReplyKey = context?.kind === 'thought' ? context.key : null
  const activeMeshReplyId = context?.kind === 'conversation' ? context.target.messageId : null
  const conversationClosed = context?.kind === 'conversation' && conversation.threads[context.target.threadId]?.status === 'closed'
  const waitingForYou = new Set(conversationMessages.filter((m) => m.kind === 'request' && isAgentMessageToUser(m) && canReplyInConversation(m, conversation.threads[m.thread_id], participants) && !conversationMessages.some((answer) => m.recipient_ids.includes(answer.sender_id) && answer.in_reply_to === m.id)).map((m) => m.id))
  const replyNeeded = waitingForYou.size
  useEffect(() => { onReplyNeededChange?.(stageId, replyNeeded) }, [stageId, replyNeeded, onReplyNeededChange])
  const lastReplyJump = useRef<string | null>(null)
  useEffect(() => {
    if (replyJumpRef === undefined) return
    replyJumpRef.current = () => {
      const pending = [...waitingForYou]
      if (pending.length === 0) return
      const next = pending[pending.indexOf(lastReplyJump.current ?? '') + 1] ?? (pending[0] as string)
      lastReplyJump.current = next
      jumpTo(next)
    }
    return () => { replyJumpRef.current = null }
  })

  const composerMounted = noteTarget !== null && onSendNote !== undefined
  const canAnswerInConversation = composerMounted && mesh !== undefined
  const canAnswerThought = composerMounted
  const meshOn = mesh !== undefined
  const replyToThought = useCallback((key: string, text: string): void => {
    if (noteTarget === null) return
    drafts.update(noteTarget, (d) => selectThought(d, { key, text }, meshOn))
    requestFocus(noteTarget)
  }, [drafts, noteTarget, meshOn, requestFocus])
  const stageIndex = mesh?.stages.findIndex((stage) => stage.id === stageId) ?? -1
  const stageAgent = participants.find((person) => person.id === `stage:${stageId}`)
  const stageExecutor = executorLabel(stageAgent?.command ?? '', stageAgent?.command_name, useUnknownCommandName())
  const unseen = useUnseenCount(following, stageId, arrivals + conversation.arrived)
  const filterContext = stageIndex >= 0 ? `Stage ${stageIndex + 1} of ${mesh!.stages.length}${stageExecutor.label ? ` · ${stageExecutor.label}` : ''}` : stageExecutor.label

  const quoteRestarts = mesh === undefined
  const rowEnv = useMemo<RowEnv>(() => ({
    imagePolicy,
    onOpenDialog,
    onReplyToThought: canAnswerThought && noteTarget !== null ? replyToThought : undefined,
    quoteRestarts,
    activeReplyKey,
    onEntered,
    state: rowState,
    actions: rowActions,
    imageRetries: { attempts: rowState.imageAttempts, onRetry: rowActions.retryImage },
    reports,
    countScope: listKey,
    onToggleRow,
  }), [imagePolicy, onOpenDialog, canAnswerThought, noteTarget, replyToThought, quoteRestarts, activeReplyKey, onEntered, rowState, rowActions, reports, listKey, onToggleRow])

  function renderRow(row: VirtualFeedRow, isFirst: boolean): ReactNode {
    if (row.kind !== 'conversation') {
      const entering = enteringKey !== null && (row.kind === 'framed' ? row.group.items.some((item) => item.key === enteringKey) : row.kind === 'tool-summary' ? false : row.item.key === enteringKey)
      return <FeedRowView row={row} env={rowEnv} isFirst={isFirst} enteringKey={entering ? enteringKey : null} />
    }
    const m = row.message
    return (
      <RowFrame row={row} isFirst={isFirst}>
        <ConversationMessage
          message={m}
          presentation="feed"
          rootTag="div"
          delivery={messageDelivered(m, conversationMessages, mesh?.deliveries ?? EMPTY_DELIVERIES) ? 'Delivered' : undefined}
          waitingForYou={waitingForYou.has(m.id)}
          isNew={messageEntrance.animate && m.id === newestMessage?.id}
          jumpTarget={highlight?.id === m.id}
          previousCreatedAt={row.previousCreatedAt}
          participants={participants}
          answered={m.in_reply_to !== undefined ? messageById.get(m.in_reply_to) : undefined}
          onJumpToQuote={jumpTo}
          replyActive={activeMeshReplyId === m.id}
          notAnswered={unanswered.has(m.id)}
          sideOutcome={sideAgentOutcome(m, conversationMessages, mesh?.sideFailures ?? new Set())}
          markdown
          role={legacy.get(m.id)?.role}
          evidence={legacy.get(m.id)?.evidence}
          raw={{
            open: rowState.openRaw.has(m.id),
            onToggle: (open) => {
              onToggleRow(m.id, open)
              rowActions.toggleRaw(m.id)
            },
          }}
          onReply={
            canAnswerInConversation && noteTarget !== null && canReplyInConversation(m, conversation.threads[m.thread_id], participants)
              ? () => {
                  drafts.update(noteTarget, (d) => selectConversation(d, {
                    messageId: m.id,
                    threadId: m.thread_id,
                    senderId: m.sender_id,
                    preview: messageText(m.body, true).slice(0, 120),
                    members: conversation.threads[m.thread_id]?.members ?? [],
                  }))
                  requestFocus(noteTarget)
                }
              : undefined
          }
        />
      </RowFrame>
    )
  }

  const working = stageId !== null && !paused ? workingLabel(stageId, participants, conversation) : null
  const footer = useMemo(() => (working === null ? null : <WorkingLine label={working} />), [working])
  const overlay = (
    <>
      {outsideHistory && (
        <div className="feed-jump-notice" role="status">
          Message is outside the loaded history
        </div>
      )}
      {!following && <JumpToLatestButton onClick={jumpToLatest} unseen={unseen} overlay />}
    </>
  )

  return (
    <section className="feed-workspace" aria-label="Feed">
      {(mesh !== undefined || conversationMessages.length > 0) && (
        <div className="feed-filter-row">
          <FeedFilterChips filter={filter} onChange={changeFilter} counts={filterCounts} />
          {filterContext && <span className="feed-filter-context" title={executorTooltip(stageExecutor) || undefined}>{filterContext}</span>}
        </div>
      )}
      {/* Фрагмент отделяет ключ слота от key={noteTarget} композера: совпавшие ключи осиротят DOM слота. */}
      <>{aboveFeed}</>
      {model.rows.length === 0 ? (
        <div className="feed-scroll-frame">
          <div id="feed-content" className="feed-scroll feed-scroll--empty">
            <div className="empty-hint feed-empty">{items.length + conversationMessages.length === 0 ? (emptyHint ?? 'No events yet') : 'Nothing to show for this filter'}</div>
            {footer}
          </div>
          {overlay}
        </div>
      ) : (
        <VirtualFeedList
          key={listKey}
          ref={list}
          rows={model.rows}
          renderRow={renderRow}
          following={following}
          onFollow={dispatchFollow}
          start={start}
          footer={footer}
          footerKey={working ?? ''}
          overlay={overlay}
        />
      )}

      {/* key=noteTarget: черновик не переезжает на другую стадию. */}
      {composerMounted && (
        <FeedComposer
          key={noteTarget}
          stageId={noteTarget}
          onSend={(text) => onSendNote(noteTarget, text)}
          draftStore={drafts}
          focusRequest={focusRequest.stageId === noteTarget ? focusRequest.seq : 0}
          conversationClosed={conversationClosed}
          holdActive={holdActive}
          pauseOnFocusEnabled={pauseOnFocusEnabled}
          onTogglePauseOnFocus={onTogglePauseOnFocus}
          paused={composerPaused}
          onFocus={onComposerFocus}
          onBlur={onComposerBlur}
          onResumeNow={onComposerResumeNow}
          mesh={mesh}
          reviseAvailable={reviseAvailable}
          conversationMessages={conversationMessages}
        />
      )}
    </section>
  )
}

function liveImageUrls(items: FeedItem[]): Set<string> {
  const urls = new Set<string>()
  for (const item of items) {
    if (!item.text.includes('[AFM image:')) continue
    for (const segment of splitImageMarkers(item.text)) if (segment.type === 'img') urls.add(imageUrl(item.stageId, segment.name))
  }
  return urls
}

// Счёт — разница arrived с моментом отпускания: не зависит от порядка и капа списка.
function useUnseenCount(stick: boolean, stageId: string | null, arrived: number): number {
  const [released, setReleased] = useState<{ stageId: string | null; arrived: number } | null>(null)
  if (stick) {
    if (released !== null) setReleased(null)
    return 0
  }
  if (released === null || released.stageId !== stageId || arrived < released.arrived) {
    setReleased({ stageId, arrived })
    return 0
  }
  return arrived - released.arrived
}

const EMPTY_PARTICIPANTS: MeshParticipant[] = []
const EMPTY_DELIVERIES: ReadonlySet<string> = new Set()

const FILTER_LABEL: Record<FeedFilter, string> = { all: 'All activity', conversations: 'Conversations', author: "Author's work" }

// Messages addressed to you stay visible under every filter.
function FeedFilterChips({ filter, onChange, counts }: { filter: FeedFilter; onChange: (f: FeedFilter) => void; counts: Record<FeedFilter, number> }): ReactElement {
  return (
    <div className="feed-filter-chips" role="group" aria-label="Show in the feed">
      {(['all', 'conversations', 'author'] as const).map((f) => (
        <button key={f} type="button" className="feed-filter-chip" aria-pressed={filter === f} onClick={() => onChange(f)}>
          {FILTER_LABEL[f]}
          <span className="feed-filter-count">{counts[f]}</span>
        </button>
      ))}
    </div>
  )
}

// The stage agent's own work is the feed itself, so it is not listed.
function workingLabel(stageId: string, participants: MeshParticipant[], conversation: StageConversation): string | null {
  const members = new Set(Object.values(conversation.threads).flatMap((t) => t.members))
  const working = participants.filter(
    (p) => p.activity === 'working' && p.id !== `stage:${stageId}` && (p.stage_id === stageId || members.has(p.id)),
  )
  if (working.length === 0) return null
  const handles = mentionHandles(participants)
  const names = working.map((p) => `@${handles.get(p.id) ?? p.id}`).join(', ')
  return `${names} ${working.length === 1 ? 'is' : 'are'} working`
}

function WorkingLine({ label }: { label: string }): ReactElement {
  return (
    <div className="feed-working" role="status">
      <span className="feed-working-dots" aria-hidden="true">
        <i />
        <i />
        <i />
      </span>
      {label}
    </div>
  )
}
