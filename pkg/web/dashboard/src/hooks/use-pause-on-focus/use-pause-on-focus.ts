import { useCallback, useRef, useState } from 'react'

const STORAGE_KEY = 'afm.pauseOnFocus'

// pausing ждёт подтверждения, owned разрешает снять свою паузу, resuming ждёт Continue.
type OpState = 'pausing' | 'owned' | 'resuming'

export type PauseOnFocusApi = {
  enabled: boolean
  setEnabled: (v: boolean) => void
  // Пауза подтверждена нами; по ней показывается баннер.
  isOwned: (stageId: string) => boolean
  // Композер держим смонтированным всё это время, включая Send, чтобы не потерять черновик.
  hasActiveOp: (stageId: string) => boolean
  // Чтобы своя пауза не открыла attention и не выкинула из композера.
  shouldSuppressAttention: (stageId: string) => boolean
  onFocus: (stageId: string, status: string) => void
  onBlur: (stageId: string, hasDraft: boolean) => void
  resumeNow: (stageId: string) => void
  // Только для 'owned': терминал снимает, running после увиденной паузы тоже.
  reconcile: (stages: { id: string; status: string }[]) => void
  handleSend: (stageId: string, text: string) => Promise<void>
}

type Deps = {
  pauseStage: (id: string) => Promise<unknown>
  continueStage: (id: string) => Promise<void>
  reviseStage: (id: string, t: string) => Promise<void>
  runEpoch?: number
}

function readStored(): boolean {
  try {
    return localStorage.getItem(STORAGE_KEY) === 'true'
  } catch {
    return false
  }
}

export function usePauseOnFocus({ pauseStage, continueStage, reviseStage, runEpoch = 0 }: Deps): PauseOnFocusApi {
  const [enabled, setEnabledState] = useState<boolean>(readStored)

  // Refs: синхронный доступ без гонок с батчингом; version перерисовывает.
  const opsRef = useRef<Map<string, OpState>>(new Map())
  const pendingRef = useRef<Map<string, Promise<unknown>>>(new Map())
  const resumingRef = useRef<Map<string, Promise<void>>>(new Map())
  const sawPausedRef = useRef<Map<string, boolean>>(new Map())
  const genRef = useRef<Map<string, number>>(new Map())
  // continue этого эпизода уже прошёл.
  const resumedRef = useRef<Set<string>>(new Set())
  const epochRef = useRef(runEpoch)
  // Тот же stage id в другом ране не наследует владение и старые хвосты запросов.
  if (epochRef.current !== runEpoch) {
    epochRef.current = runEpoch
    opsRef.current.clear()
    pendingRef.current.clear()
    resumingRef.current.clear()
    sawPausedRef.current.clear()
    genRef.current.clear()
    resumedRef.current.clear()
  }
  const isCurrentRun = useCallback(() => epochRef.current === runEpoch, [runEpoch])

  const [, setVersion] = useState(0)
  const bump = useCallback((): void => setVersion((v) => v + 1), [])

  const curGen = useCallback((stageId: string): number => genRef.current.get(stageId) ?? 0, [])
  // Новый gen отсекает все прежние in-flight развязки стадии.
  const nextGen = useCallback((stageId: string): number => {
    const g = (genRef.current.get(stageId) ?? 0) + 1
    genRef.current.set(stageId, g)
    return g
  }, [])

  const setOp = useCallback(
    (stageId: string, op: OpState): void => {
      opsRef.current.set(stageId, op)
      bump()
    },
    [bump],
  )

  // Инвалидирует и gen: висящая развязка ничего не тронет.
  const clearOp = useCallback(
    (stageId: string): void => {
      sawPausedRef.current.delete(stageId)
      resumedRef.current.delete(stageId)
      genRef.current.set(stageId, (genRef.current.get(stageId) ?? 0) + 1)
      if (opsRef.current.delete(stageId)) bump()
    },
    [bump],
  )

  const isOwned = useCallback((stageId: string): boolean => opsRef.current.get(stageId) === 'owned', [])
  const hasActiveOp = useCallback((stageId: string): boolean => opsRef.current.has(stageId), [])
  const shouldSuppressAttention = hasActiveOp

  const awaitPending = useCallback(async (stageId: string): Promise<void> => {
    const p = pendingRef.current.get(stageId)
    if (p === undefined) return
    try {
      await p
    } catch {
      // pause отклонён: обработано в onFocus.catch
    }
  }, [])

  // Single-flight: blur и «Resume now» делят один запрос.
  const continueOnce = useCallback(
    (stageId: string): Promise<void> => {
      const existing = resumingRef.current.get(stageId)
      if (existing !== undefined) return existing
      const p = continueStage(stageId)
        .then(() => {
          if (!isCurrentRun()) return
          resumedRef.current.add(stageId)
        })
        .finally(() => {
          if (!isCurrentRun()) return
          resumingRef.current.delete(stageId)
        })
      resumingRef.current.set(stageId, p)
      return p
    },
    [continueStage, isCurrentRun],
  )

  // Отмена без отправки; nextGen не даёт хвосту Send тронуть op.
  const resume = useCallback(
    async (stageId: string): Promise<void> => {
      await awaitPending(stageId)
      if (!isCurrentRun()) return
      if (!opsRef.current.has(stageId)) return
      const g = nextGen(stageId)
      setOp(stageId, 'resuming')
      // Второй continue вернул бы 400, просто снимаем владение.
      if (resumedRef.current.has(stageId)) {
        clearOp(stageId)
        return
      }
      try {
        await continueOnce(stageId)
        if (!isCurrentRun()) return
        if (curGen(stageId) === g) clearOp(stageId)
      } catch (err: unknown) {
        if (!isCurrentRun()) return
        // Откат в 'owned' для повтора, если интенция ещё наша.
        if (curGen(stageId) === g && opsRef.current.get(stageId) === 'resuming') setOp(stageId, 'owned')
        console.error('Failed to resume stage on pause-on-focus:', err)
      }
    },
    [awaitPending, nextGen, continueOnce, curGen, setOp, clearOp, isCurrentRun],
  )

  const setEnabled = useCallback(
    (v: boolean): void => {
      setEnabledState(v)
      try {
        localStorage.setItem(STORAGE_KEY, v ? 'true' : 'false')
      } catch {
        /* storage недоступен: не персистим */
      }
      // Запросы вне setState-апдейтера (StrictMode).
      if (!v) {
        for (const id of [...opsRef.current.keys()]) {
          void resume(id)
        }
      }
    },
    [resume],
  )

  const onFocus = useCallback(
    (stageId: string, status: string): void => {
      if (!isCurrentRun()) return
      if (!enabled || status !== 'running') return
      if (opsRef.current.has(stageId)) return // уже есть операция
      sawPausedRef.current.delete(stageId)
      resumedRef.current.delete(stageId)
      const g = nextGen(stageId)
      setOp(stageId, 'pausing')
      const p = pauseStage(stageId)
      pendingRef.current.set(stageId, p)
      p.then(() => {
        if (!isCurrentRun()) return
        pendingRef.current.delete(stageId)
        // Только если эпизод тот же и ещё pausing: Send/blur или новый onFocus могли его сменить.
        if (curGen(stageId) === g && opsRef.current.get(stageId) === 'pausing') setOp(stageId, 'owned')
      }).catch((err: unknown) => {
        if (!isCurrentRun()) return
        pendingRef.current.delete(stageId)
        if (curGen(stageId) === g && opsRef.current.get(stageId) === 'pausing') clearOp(stageId)
        console.error('Failed to pause stage on focus:', err)
      })
    },
    [enabled, pauseStage, nextGen, curGen, setOp, clearOp, isCurrentRun],
  )

  const onBlur = useCallback(
    (stageId: string, hasDraft: boolean): void => {
      // С черновиком паузу оставляем: Send потом сам возобновит.
      if (hasDraft) return
      if (!opsRef.current.has(stageId)) return
      void resume(stageId)
    },
    [resume],
  )

  const resumeNow = useCallback((stageId: string): void => void resume(stageId), [resume])

  const reconcile = useCallback(
    (stages: { id: string; status: string }[]): void => {
      for (const { id, status } of stages) {
        if (opsRef.current.get(id) !== 'owned') continue

        if (status === 'done' || status === 'failed') {
          clearOp(id)
          continue
        }
        // 'running' считается внешним Continue только после увиденной паузы, а не из старого снапшота.
        if (status === 'paused' || status === 'revising') {
          if (sawPausedRef.current.get(id) !== true) {
            sawPausedRef.current.set(id, true)
            bump()
          }
          continue
        }
        if (status === 'running' && sawPausedRef.current.get(id) === true) {
          clearOp(id)
        }
      }
    },
    [bump, clearOp],
  )

  const handleSend = useCallback(
    async (stageId: string, text: string): Promise<void> => {
      // Дождаться паузы, иначе continue/revise обгонят её.
      await awaitPending(stageId)
      if (!isCurrentRun()) return
      if (!opsRef.current.has(stageId)) {
        await reviseStage(stageId, text)
        return
      }
      const g = nextGen(stageId)
      setOp(stageId, 'resuming') // Композер держим весь in-flight Send; если эпизод уже резюмирован, второй continue не шлём.
      let continued = resumedRef.current.has(stageId)
      if (!continued) {
        // Отказ терпим: 400 от уже running стадии не мешает доставке заметки.
        try {
          await continueOnce(stageId)
          continued = true
        } catch (err: unknown) {
          if (!isCurrentRun()) return
          console.error('Failed to resume stage on send:', err)
        }
      }
      if (!isCurrentRun()) return
      try {
        await reviseStage(stageId, text)
      } catch (err: unknown) {
        if (!isCurrentRun()) return
        if (curGen(stageId) === g) {
          if (continued) clearOp(stageId)
          else setOp(stageId, 'owned')
        }
        throw err
      }
      // Владение снимаем сразу по промису, а не по polling.
      if (isCurrentRun() && curGen(stageId) === g) clearOp(stageId)
    },
    [awaitPending, nextGen, continueOnce, reviseStage, curGen, setOp, clearOp, isCurrentRun],
  )

  return {
    enabled,
    setEnabled,
    isOwned,
    hasActiveOp,
    shouldSuppressAttention,
    onFocus,
    onBlur,
    resumeNow,
    reconcile,
    handleSend,
  }
}
