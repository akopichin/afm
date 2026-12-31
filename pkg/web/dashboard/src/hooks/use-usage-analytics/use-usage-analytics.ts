import { useCallback, useEffect, useState } from 'react'
import { getUsageAnalytics, UsageAnalyticsRequestError } from '../../api/usage-analytics-client'
import {
  metricsForMode,
  type UsageAnalytics,
  type UsageAnalyticsMode,
  type UsageAnalyticsStatus,
  type UsageDir,
  type UsageGroup,
  type UsageMetric,
  type UsageScope,
  type UsageSort,
  type UsageView,
} from '../../types/usage-analytics'
import {
  buildRequest,
  initialQuery,
  matchesRequest,
  queryReducer,
  resolveQuery,
  type QueryAction,
  type ResolvedQuery,
  type UsageQueryState,
} from './usage-analytics-state'

// loading: данных для запроса ещё нет; stale: data прежняя; error: данных нет.
export type FetchState = 'idle' | 'loading' | 'ready' | 'stale' | 'error'

export type UsageAnalyticsController = {
  mode: UsageAnalyticsMode
  metrics: UsageMetric[]
  query: ResolvedQuery
  // page с 0; 0 страниц, пока jobs не грузились. Пока грузится соседняя, это номер видимых строк.
  page: number
  pageCount: number
  data: UsageAnalytics | null
  // Чтобы фильтры и итоги не мигали; null после смены рана.
  lastData: UsageAnalytics | null
  state: FetchState
  error: string
  setView: (view: UsageView) => void
  setGroup: (group: UsageGroup) => void
  setScope: (scope: UsageScope, stageId?: string) => void
  setAgent: (agent: string) => void
  setModel: (model: string) => void
  setSort: (key: UsageSort, dir: UsageDir) => void
  sortBy: (key: UsageSort) => void
  setMetric: (metric: UsageMetric) => void
  clearFilters: () => void
  drill: (target: { agent?: string; model?: string }) => void
  focusJob: (jobId: string) => void
  nextPage: () => void
  prevPage: () => void
  retry: () => void
}

type Loaded = { key: string; data: UsageAnalytics; page: number }
type Failure = { key: string; message: string }

type Held = { epoch: number; query: UsageQueryState; loaded: Loaded | null; failure: Failure | null; reloads: number }

function freshHeld(epoch: number): Held {
  return { epoch, query: initialQuery, loaded: null, failure: null, reloads: 0 }
}

// С выделенным job страница следует из его индекса.
function pageOf(requestedPage: number, jobs: UsageAnalytics['jobs']): number {
  const focusIndex = jobs?.focus?.status === 'found' ? jobs.focus.index : null
  return focusIndex !== null && jobs !== null && jobs.limit > 0 ? Math.floor(focusIndex / jobs.limit) : requestedPage
}

type Props = {
  // status null: capability нет.
  open: boolean
  status: Pick<UsageAnalyticsStatus, 'revision' | 'mode'> | null
  runEpoch: number
  // Без сервера ревизия не меняется: устаревание видно только по этому флагу.
  statusAvailable?: boolean
}

// Состояние выше условного рендера, сброс при смене рана. Обновление по ревизии /api/status, без своего таймера.
export function useUsageAnalytics({ open, status, runEpoch, statusAvailable = true }: Props): UsageAnalyticsController {
  const [stored, setStored] = useState<Held>(() => freshHeld(runEpoch))
  // Прежние данные не показываются ни в одном кадре.
  if (stored.epoch !== runEpoch) setStored(freshHeld(runEpoch))
  const held = stored.epoch === runEpoch ? stored : freshHeld(runEpoch)

  const active = open && status !== null
  const mode: UsageAnalyticsMode = status?.mode ?? 'time_only'
  const revision = status?.revision ?? ''
  const query = resolveQuery(held.query, mode)
  const request = buildRequest(query)
  // Смена режима тоже требует нового ответа.
  const key = JSON.stringify({ mode, request })

  useEffect(() => {
    if (!active) return
    const controller = new AbortController()
    const failWith = (message: string): void =>
      setStored((prev) => (prev.epoch === runEpoch ? { ...prev, failure: { key, message } } : prev))

    getUsageAnalytics(request, controller.signal).then(
      (data) => {
        if (controller.signal.aborted) return
        if (!matchesRequest(request, data.query)) {
          failWith('Usage analytics answered a different request')
          return
        }
        const loaded = { key, data, page: pageOf(query.page, data.jobs) }
        setStored((prev) => (prev.epoch === runEpoch ? { ...prev, loaded, failure: null } : prev))
      },
      (error: unknown) => {
        if (controller.signal.aborted) return
        // Курсор привязан к ревизии: устарел, начинаем с первой страницы или job.
        if (error instanceof UsageAnalyticsRequestError && error.code === 'stale_cursor' && request.cursor !== '') {
          setStored((prev) => (prev.epoch === runEpoch ? { ...prev, query: queryReducer(prev.query, { type: 'cursorExpired' }) } : prev))
          return
        }
        failWith(error instanceof Error ? error.message : 'Usage analytics request failed')
      },
    )
    return () => controller.abort()
    // request выводится из key, остальные зависимости это условия повтора.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active, key, revision, held.reloads, runEpoch])

  const dispatch = useCallback(
    (action: QueryAction) =>
      setStored((prev) => (prev.epoch === runEpoch ? { ...prev, query: queryReducer(prev.query, action) } : prev)),
    [runEpoch],
  )

  const data = held.loaded?.key === key ? held.loaded.data : null
  const failure = held.failure?.key === key ? held.failure : null
  let state: FetchState = 'loading'
  if (!active) state = 'idle'
  else if (failure !== null) state = data !== null ? 'stale' : 'error'
  else if (data !== null) state = statusAvailable ? 'ready' : 'stale'

  const jobs = data?.jobs ?? null
  const page = held.loaded?.page ?? query.page
  // Из последнего ответа, чтобы пейджер не падал в «2 / 0».
  const lastJobs = held.loaded?.data.jobs ?? null
  const pageCount = lastJobs !== null && lastJobs.limit > 0 ? Math.max(1, Math.ceil(lastJobs.total / lastJobs.limit)) : 0

  return {
    mode,
    metrics: metricsForMode(mode),
    query,
    page,
    pageCount,
    data,
    lastData: held.loaded?.data ?? null,
    state,
    error: failure?.message ?? '',
    setView: (view) => dispatch({ type: 'setView', view }),
    setGroup: (group) => dispatch({ type: 'setGroup', group }),
    setScope: (scope, stageId = '') => dispatch({ type: 'setScope', scope, stageId }),
    setAgent: (agent) => dispatch({ type: 'setAgent', agent }),
    setModel: (model) => dispatch({ type: 'setModel', model }),
    setSort: (sortKey, dir) => dispatch({ type: 'setSort', key: sortKey, dir }),
    sortBy: (sortKey) => dispatch({ type: 'sortBy', key: sortKey, current: query.sort }),
    setMetric: (metric) => dispatch({ type: 'setMetric', metric }),
    clearFilters: () => dispatch({ type: 'clearFilters' }),
    drill: (target) => dispatch({ type: 'drill', ...target }),
    focusJob: (jobId) => dispatch({ type: 'focusJob', jobId }),
    nextPage: () => {
      if (jobs?.nextCursor) dispatch({ type: 'setPage', cursor: jobs.nextCursor, page: page + 1 })
    },
    prevPage: () => {
      if (jobs?.prevCursor) dispatch({ type: 'setPage', cursor: jobs.prevCursor, page: Math.max(0, page - 1) })
    },
    retry: () => setStored((prev) => (prev.epoch === runEpoch ? { ...prev, failure: null, reloads: prev.reloads + 1 } : prev)),
  }
}
