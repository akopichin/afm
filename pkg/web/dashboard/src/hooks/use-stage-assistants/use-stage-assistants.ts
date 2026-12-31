import { useEffect, useRef, useState } from 'react'
import { listStageAssistants, type AssistantTaskWire } from '../../api/run-client'
import { parseStageQuota } from '../../types/stage'
import {
  isAssistantTaskMode,
  isAssistantRequestOutcome,
  isAssistantTaskStatus,
  parsePendingRequestCount,
  type AssistantTask,
  type AssistantTaskNode,
} from '../../types/assistant-task'

// Its own request, not bolted onto /api/status.
const POLL_INTERVAL_MS = 3000

// The full tree stays behind this poll; /api/status is not fattened.
export type StageAssistantsSummary = {
  tasks: AssistantTask[]
  roots: AssistantTaskNode[]
  count: number
  hasAttention: boolean
}

const EMPTY_SUMMARY: StageAssistantsSummary = { tasks: [], roots: [], count: 0, hasAttention: false }

function toAssistantTask(raw: AssistantTaskWire): AssistantTask {
  return {
    id: raw.id,
    parentTaskId: raw.parent_task_id ?? null,
    profileId: raw.profile_id,
    title: raw.title ?? '',
    mode: isAssistantTaskMode(raw.mode) ? raw.mode : 'advisory',
    trigger: raw.trigger,
    status: isAssistantTaskStatus(raw.status) ? raw.status : 'queued',
    statusReason: raw.status_reason ?? '',
    depth: typeof raw.depth === 'number' && raw.depth > 0 ? raw.depth : 1,
    watchPasses: typeof raw.watch_passes === 'number' ? raw.watch_passes : null,
    watchLastCheckpointSeq: typeof raw.watch_last_checkpoint_seq === 'number' ? raw.watch_last_checkpoint_seq : null,
    blocksRootCompletion: raw.blocks_root_completion === true,
    waived: raw.waived === true,
    waiverReason: raw.waiver_reason ?? '',
    quota: parseStageQuota(raw.quota),
    activeRequestId: raw.active_request_id !== '' ? raw.active_request_id : undefined,
    queuedRequests: parsePendingRequestCount(raw.pending_requests),
    lastRequestId: raw.last_request_id !== '' ? raw.last_request_id : undefined,
    pausedByUser: raw.paused_by_user === true,
    lastOutcome: isAssistantRequestOutcome(raw.last_outcome) ? raw.last_outcome : undefined,
    turn: typeof raw.turn === 'number' ? raw.turn : undefined,
  }
}

// Today only depth-1 tasks exist; the walk is general on purpose for recursion.
export function buildTree(tasks: AssistantTask[]): AssistantTaskNode[] {
  const byParent = new Map<string, AssistantTask[]>()
  const roots: AssistantTask[] = []
  for (const t of tasks) {
    if (t.parentTaskId === null) {
      roots.push(t)
      continue
    }
    const siblings = byParent.get(t.parentTaskId)
    if (siblings) siblings.push(t)
    else byParent.set(t.parentTaskId, [t])
  }
  const toNode = (t: AssistantTask): AssistantTaskNode => ({
    ...t,
    children: (byParent.get(t.id) ?? []).map(toNode),
  })
  return roots.map(toNode)
}

function summarize(tasks: AssistantTask[]): StageAssistantsSummary {
  if (tasks.length === 0) return EMPTY_SUMMARY
  return {
    tasks,
    roots: buildTree(tasks),
    count: tasks.length,
    // 'paused' is the one status where a helper waits on the user.
    hasAttention: tasks.some((t) => t.status === 'paused'),
  }
}

// Fingerprint of rendered fields, so an unchanged poll skips rebuilding; order counts as a change.
function quotaSignature(t: AssistantTask): string {
  const q = t.quota
  return q === undefined ? '' : `${q.provider}/${q.window}/${q.source}/${q.until}/${q.resetAt}/${q.pauseReason}`
}

function tasksSignature(tasks: AssistantTask[]): string {
  return tasks
    .map(
      (t) =>
        `${t.id}|${t.parentTaskId ?? ''}|${t.status}|${t.statusReason}|${t.title}|${t.mode}|${t.depth}|${t.watchPasses ?? ''}|${t.watchLastCheckpointSeq ?? ''}|${t.blocksRootCompletion}|${t.waived}|${quotaSignature(t)}|${t.activeRequestId ?? ''}|${t.queuedRequests ?? ''}|${t.lastRequestId ?? ''}|${t.lastOutcome ?? ''}|${t.turn ?? ''}`,
    )
    .join('\n')
}

// Off or no ids: no calls, empty map. A transient error keeps the last summary.
export function useStageAssistants(stageIds: string[], enabled: boolean): Record<string, StageAssistantsSummary> {
  const [data, setData] = useState<Record<string, StageAssistantsSummary>>({})
  // What data[id] was built from: unchanged ticks reuse the same object.
  const signatures = useRef<Record<string, string>>({})
  // Keyed on the joined ids so the interval is not rebuilt for a new but equal stages array.
  const key = stageIds.join(' ')

  useEffect(() => {
    if (!enabled) {
      setData({})
      return
    }
    const ids = key.length === 0 ? [] : key.split(' ')
    if (ids.length === 0) {
      setData({})
      return
    }

    let cancelled = false
    // Per tick: `cancelled` does not stop a slower earlier tick from overwriting a fresher one.
    const generation = { current: 0 }
    const load = (): void => {
      const gen = ++generation.current
      Promise.all(
        ids.map((id) =>
          listStageAssistants(id)
            .then((res): [string, AssistantTask[] | null] => [id, res.tasks.map(toAssistantTask)])
            .catch((): [string, AssistantTask[] | null] => [id, null]),
        ),
      ).then((results) => {
        if (cancelled || gen !== generation.current) return
        setData((prev) => {
          let changedAny = false
          const next = { ...prev }
          for (const [id, tasks] of results) {
            if (tasks === null) continue // transient error: keep the last
            const sig = tasksSignature(tasks)
            if (signatures.current[id] === sig && prev[id] !== undefined) continue // unchanged: reuse prev
            signatures.current[id] = sig
            next[id] = summarize(tasks)
            changedAny = true
          }
          return changedAny ? next : prev
        })
      })
    }

    load()
    const timer = setInterval(load, POLL_INTERVAL_MS)
    return () => {
      cancelled = true
      clearInterval(timer)
    }
  }, [key, enabled])

  return data
}
