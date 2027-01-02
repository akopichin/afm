import { useEffect, useMemo, useRef, useState } from 'react'
import type { AfmEvent } from '../../types'
import { mergeCapped, readHistory, toEvent, type HistoryRead } from '../use-event-feed'
import { useRunEpoch } from '../use-run-epoch'
import { isRunBudgetNotice } from '../../types/budget'

// Отдельный от глобальной ленты кап: не раздувать память на долгих ранах.
const MAX_STAGE_EVENTS = 2000

// Независимо от глобального окна. Привязана к (stage, runEpoch): при авто-повторе stage ID тот же, seq свой.
type StageHistory = { stageId: string; runEpoch: number; events: AfmEvent[]; read?: HistoryRead }

const EMPTY_HISTORY: StageHistory = { stageId: '', runEpoch: 0, events: [] }

export function useStageEvents(stageId: string | null, globalEvents: AfmEvent[], runId: string): AfmEvent[] {
  const runEpoch = useRunEpoch(runId)
  const [history, setHistory] = useState<StageHistory>(EMPTY_HISTORY)
  const gen = useRef(0)

  useEffect(() => {
    // gen растёт и при null, чтобы старый fetch не записал историю.
    const myGen = ++gen.current

    if (stageId === null) {
      setHistory(EMPTY_HISTORY)
      return
    }

    readHistory(`/api/events?stage=${encodeURIComponent(stageId)}`)
      .then(({ rows, read }) => {
        if (gen.current !== myGen) return
        // Старый сервер может игнорировать ?stage. Обрезаем до конвертации.
        const events = rows
          .filter((item) => isFromStage(item, stageId))
          .slice(-MAX_STAGE_EVENTS)
          .map(toEvent)
        setHistory({ stageId, runEpoch, events, read })
      })
      .catch(() => {
        // Сеть или старый сервер: остаётся live-хвост.
      })
  }, [stageId, runEpoch])

  // Чужие стадии не должны пересчитывать ленту: пока срез тот же, массив прежний.
  const liveRef = useRef<AfmEvent[]>([])
  const live = useMemo(() => {
    // Notices рана не принадлежат стадии: каждая показывает их у себя.
    const next = globalEvents.filter((e) => e.stageId === stageId || isRunBudgetNotice(e)).slice(-MAX_STAGE_EVENTS)
    if (isSameEvents(liveRef.current, next)) return liveRef.current
    liveRef.current = next
    return next
  }, [stageId, globalEvents])

  return useMemo(() => {
    if (stageId === null) return []
    // history может ещё быть от прежней стадии или рана.
    const hist = history.stageId === stageId && history.runEpoch === runEpoch ? history : EMPTY_HISTORY
    return mergeCapped(hist.events, live, MAX_STAGE_EVENTS, hist.read)
  }, [stageId, runEpoch, history, live])
}

function isFromStage(item: unknown, stageId: string): boolean {
  return typeof item === 'object' && item !== null && (item as { stage_id?: unknown }).stage_id === stageId
}

function isSameEvents(a: AfmEvent[], b: AfmEvent[]): boolean {
  return a.length === b.length && a.every((e, i) => e === b[i])
}
