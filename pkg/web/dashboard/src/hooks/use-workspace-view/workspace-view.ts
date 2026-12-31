import { isGateBlocked } from '../../types'
import type { Stage } from '../../types'

// 'assistant', 'team', 'board' открываются только вручную и не входят в attention-очередь.
export type WorkspaceView = 'feed' | 'cost' | 'attention' | 'plan-history' | 'dialog-history' | 'assistant' | 'team' | 'board'

// Список синхронизируется с hooks/use-attention вручную: там failed и hook_failed это один 'failed'.
export type AttentionKind = 'approval' | 'question' | 'failed' | 'hook_failed' | 'paused' | 'assistants'

export type AttentionItem = { stageId: string; kind: AttentionKind; episode: string }

// awaiting_assistants это attention только с awaitingAssistantsBlocked.
export function attentionKindForStatus(stage: Stage): AttentionKind | null {
  switch (stage.status) {
    case 'awaiting_approval':
      return 'approval'
    case 'awaiting_user_input':
      return 'question'
    case 'failed':
      return 'failed'
    case 'hook_failed':
      return 'hook_failed'
    case 'paused':
      return 'paused'
    case 'awaiting_assistants':
    case 'awaiting_pre_completion':
      return isGateBlocked(stage) ? 'assistants' : null
    default:
      return null
  }
}

export function deriveAttentionItems(stages: Stage[]): AttentionItem[] {
  const items: AttentionItem[] = []
  for (const s of stages) {
    const kind = attentionKindForStatus(s)
    if (kind !== null) items.push({ stageId: s.id, kind, episode: s.updatedAt })
  }
  return items
}

export function sig(item: AttentionItem): string {
  return `${item.stageId}:${item.kind}:${item.episode}`
}

// Здесь, а не в CostPanel: детали переживают переключение вкладок и attention-эпизод.
export type CostView = 'overview' | 'details'

export interface WorkspaceState {
  view: WorkspaceView
  costView: CostView
  items: AttentionItem[]
  // null: очередь пуста или attention не открыт.
  activeStageId: string | null
  // handled: элемент больше сам фокус не крадёт.
  handledSignatures: string[]
  returnView: 'feed' | 'cost'
}

export const initialWorkspaceState: WorkspaceState = {
  view: 'feed',
  costView: 'overview',
  items: [],
  activeStageId: null,
  handledSignatures: [],
  returnView: 'feed',
}

export type WorkspaceAction =
  // ownedHandledSigs: паузы, поставленные самим пользователем через фокус композера.
  | { type: 'sync'; items: AttentionItem[]; suppressed: boolean; ownedHandledSigs?: string[] }
  | { type: 'openAttention'; stageId?: string }
  | { type: 'openFeed' }
  | { type: 'openCost' }
  | { type: 'openCostDetails' }
  | { type: 'closeCostDetails' }
  | { type: 'openHistory'; view: 'plan-history' | 'dialog-history' }
  // Какую задачу выбрали, хранит Selection в App.
  | { type: 'openAssistant' }
  | { type: 'openTeam' }
  | { type: 'openBoard' }

// null и тогда, когда view не attention.
export function activeItem(state: WorkspaceState): AttentionItem | null {
  if (state.view !== 'attention' || state.activeStageId === null) return null
  return state.items.find((it) => it.stageId === state.activeStageId) ?? null
}

export function countByKind(items: AttentionItem[], kind: AttentionKind): number {
  return items.reduce((n, it) => (it.kind === kind ? n + 1 : n), 0)
}

function globalReturnView(view: WorkspaceView): 'feed' | 'cost' {
  return view === 'cost' ? view : 'feed'
}

// Исчезнувшие забываются, чтобы повторное появление стало новым прибытием.
function retainSigs(sigs: string[], items: AttentionItem[]): string[] {
  const present = new Set(items.map(sig))
  return sigs.filter((s) => present.has(s))
}

function reduceSync(
  state: WorkspaceState,
  items: AttentionItem[],
  suppressed: boolean,
  ownedHandledSigs: string[] = [],
): WorkspaceState {
  const handled = retainSigs(state.handledSignatures, items)

  let view = state.view
  let activeStageId = state.activeStageId
  let returnView = state.returnView

  // Активный исчез: следующий элемент или returnView.
  if (view === 'attention') {
    const stillActive = items.some((it) => it.stageId === activeStageId)
    if (!stillActive) {
      const next = items[0]
      if (next) {
        activeStageId = next.stageId
      } else {
        view = returnView
        activeStageId = null
      }
    }
  }

  // Не handled: и отложенные под suppression, и новые.
  const candidates = items.filter((it) => !handled.includes(sig(it)))

  // Свою паузу внимания требовать не нужно.
  const ownedSet = new Set(ownedHandledSigs)
  for (const c of candidates) {
    if (ownedSet.has(sig(c))) handled.push(sig(c))
  }
  const openable = candidates.filter((it) => !ownedSet.has(sig(it)))
  const first = openable[0]

  // Под suppression кандидаты остаются не-handled: auto-open откладывается.
  if (first && !suppressed) {
    for (const c of openable) handled.push(sig(c))
    if (view !== 'attention') {
      // History-виды не восстанавливаемы: возврат в 'feed'.
      returnView = globalReturnView(view)
      view = 'attention'
      activeStageId = first.stageId
    }
  }

  // Активный attention = показан = handled.
  if (view === 'attention' && activeStageId !== null) {
    const active = items.find((it) => it.stageId === activeStageId)
    if (active && !handled.includes(sig(active))) handled.push(sig(active))
  }

  return { ...state, view, items, activeStageId, handledSignatures: handled, returnView }
}

export function workspaceReducer(state: WorkspaceState, action: WorkspaceAction): WorkspaceState {
  switch (action.type) {
    case 'sync':
      return reduceSync(state, action.items, action.suppressed, action.ownedHandledSigs ?? [])
    case 'openAttention': {
      const first = state.items[0]
      if (!first) return state
      const target =
        action.stageId && state.items.some((it) => it.stageId === action.stageId)
          ? action.stageId
          : state.activeStageId && state.items.some((it) => it.stageId === state.activeStageId)
            ? state.activeStageId
            : first.stageId
      // Ручное открытие тоже handled, иначе после возврата в Feed он снова украл бы фокус.
      const selected = state.items.find((it) => it.stageId === target)
      const handledSignatures =
        selected && !state.handledSignatures.includes(sig(selected))
          ? [...state.handledSignatures, sig(selected)]
          : state.handledSignatures
      // Как в reduceSync: иначе beacon из history вернул бы в устаревший cost.
      const returnView = state.view === 'attention' ? state.returnView : globalReturnView(state.view)
      return { ...state, view: 'attention', activeStageId: target, handledSignatures, returnView }
    }
    case 'openFeed':
      return { ...state, view: 'feed', returnView: 'feed' }
    case 'openCost':
      return { ...state, view: 'cost', returnView: 'cost' }
    case 'openCostDetails':
      return { ...state, view: 'cost', costView: 'details', returnView: 'cost' }
    case 'closeCostDetails':
      return { ...state, costView: 'overview' }
    case 'openHistory':
      return { ...state, view: action.view }
    case 'openAssistant':
      return { ...state, view: 'assistant' }
    case 'openTeam':
      return { ...state, view: 'team' }
    case 'openBoard':
      return { ...state, view: 'board' }
    default:
      return state
  }
}
