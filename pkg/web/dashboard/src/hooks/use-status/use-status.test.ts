import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, test, vi } from 'vitest'
import { normalizeStatus, useStatus } from './use-status'

describe('useStatus', () => {
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
    Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true })
  })

  test('normalizes durable run completion without inferring it from stage statuses', () => {
    const running = normalizeStatus({ run_status: 'running', elapsed_accumulated_ms: 4000, elapsed_since: '2026-09-25T10:00:04Z', stages: [{ id: 's1', status: 'done' }] })
    expect(running.runStatus).toBe('running')
    expect(running.endedAt).toBeNull()
    expect(running.elapsedAccumulatedMs).toBe(4000)
    expect(running.elapsedSince).toBe('2026-09-25T10:00:04Z')

    const finished = normalizeStatus({ run_status: 'finished', ended_at: '2026-09-25T10:00:05Z', elapsed_accumulated_ms: 5000, stages: [] })
    expect(finished.runStatus).toBe('finished')
    expect(finished.endedAt).toBe('2026-09-25T10:00:05Z')
    expect(finished.elapsedAccumulatedMs).toBe(5000)
  })

  test('reads the fields of an insertion point, which no other stage has', () => {
    const { stages } = normalizeStatus({ stages: [
      { id: 'plan', status: 'done' },
      { id: 'tasks', status: 'pending', stages_from: 'plan/stages.json', hidden: true },
      { id: 'more', status: 'failed', stages_from: 'plan/more.json', failure_reason: 'no such file' },
    ] })
    expect(stages.map(({ stagesFrom, hidden, failureReason }) => ({ stagesFrom, hidden, failureReason }))).toEqual([
      { stagesFrom: undefined, hidden: false, failureReason: undefined },
      { stagesFrom: 'plan/stages.json', hidden: true, failureReason: undefined },
      { stagesFrom: 'plan/more.json', hidden: false, failureReason: 'no such file' },
    ])
  })

  test('reports whether HTTP status is available without discarding the last snapshot', async () => {
    let available = true
    vi.spyOn(globalThis, 'fetch').mockImplementation(async () => {
      if (!available) throw new Error('offline')
      return { ok: true, json: async () => ({ flow_name: 'demo', stages: [] }) } as Response
    })
    const { result } = renderHook(() => useStatus())
    await waitFor(() => expect(result.current.statusAvailable).toBe(true))
    available = false
    act(() => result.current.refresh())
    await waitFor(() => expect(result.current.statusAvailable).toBe(false))
    expect(result.current.flowName).toBe('demo')
  })

  test('marks a once-healthy status endpoint stale when later polls never return', async () => {
    vi.useFakeTimers({ now: new Date('2026-09-25T10:00:00Z').getTime() })
    let calls = 0
    vi.spyOn(globalThis, 'fetch').mockImplementation(async () => {
      calls++
      if (calls > 1) return new Promise<Response>(() => {})
      return { ok: true, json: async () => ({ flow_name: 'demo', stages: [] }) } as Response
    })
    const { result } = renderHook(() => useStatus())
    await act(async () => { await vi.advanceTimersByTimeAsync(0) })
    expect(result.current.statusAvailable).toBe(true)
    await act(async () => { await vi.advanceTimersByTimeAsync(7000) })
    expect(result.current.statusAvailable).toBe(false)
    expect(result.current.flowName).toBe('demo')
  })

  test('normalizes /api/status (ordered stages array) into Stage[]', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue({
      ok: true,
      json: async () => ({
        flow_name: 'demo',
        started_at: '2026-07-10T10:00:00Z',
        stages: [
          { id: 'propose', name: 'Propose', status: 'done', updated_at: '2026-07-10T10:01:00Z',
            interactive: false, autonomous: false, auto_approve: false, has_dialog: false,
            show_plan: true, show_dialog: false },
          { id: 'plan', name: 'Plan', status: 'running', updated_at: '2026-07-10T10:02:00Z',
            interactive: false, autonomous: false, auto_approve: false, has_dialog: false,
            show_plan: true, show_dialog: false },
        ],
      }),
    } as Response)

    const { result } = renderHook(() => useStatus())

    await waitFor(() => {
      expect(result.current.stages).toHaveLength(2)
    })

    expect(result.current.flowName).toBe('demo')
    expect(result.current.startedAt).toBe('2026-07-10T10:00:00Z')
    expect(result.current.stages[0]).toEqual({
      id: 'propose',
      name: 'Propose',
      status: 'done',
      updatedAt: '2026-07-10T10:01:00Z',
      interactive: false,
      autonomous: false,
      autoApprove: false,
      hasDialog: false,
      showPlan: true,
      showDialog: false,
      isScript: false,
      pausedFrom: '',
      preNote: '',
      buttons: [],
      awaitingAssistantsBlocked: false,
      preCompletionBlocked: false,
      hidden: false,
    })
    expect(result.current.stages[1]?.status).toBe('running')
  })

  test('парсит buttons (массив строк), дефолт [] при отсутствии/мусоре', () => {
    const raw = {
      flow_name: 'demo',
      stages: [
        { id: 's1', status: 'running', buttons: ['Run linter', 'Rebuild'] },
        { id: 's2', status: 'running' },
        { id: 's3', status: 'running', buttons: 'not-an-array' },
        { id: 's4', status: 'running', buttons: ['ok', 42, null] },
      ],
    }
    const { stages } = normalizeStatus(raw)
    const byId = new Map(stages.map((s) => [s.id, s]))
    expect(byId.get('s1')?.buttons).toEqual(['Run linter', 'Rebuild'])
    expect(byId.get('s2')?.buttons).toEqual([])
    expect(byId.get('s3')?.buttons).toEqual([])
    expect(byId.get('s4')?.buttons).toEqual(['ok'])
  })

  test('парсит verify (Task 7): валидный объект → StageVerify, отсутствие/битая фаза/мусор → undefined', () => {
    const raw = {
      flow_name: 'demo',
      stages: [
        { id: 's1', status: 'running', verify: { step: 2, command: 'codex', phase: 'needs_changes' } },
        { id: 's2', status: 'running' },
        { id: 's3', status: 'running', verify: { step: 1, command: 'codex', phase: 'not-a-real-phase' } },
        { id: 's4', status: 'running', verify: 'not-an-object' },
        { id: 's5', status: 'running', verify: { step: 'not-a-number', command: 42, phase: 'running' } },
      ],
    }
    const { stages } = normalizeStatus(raw)
    const byId = new Map(stages.map((s) => [s.id, s]))
    expect(byId.get('s1')?.verify).toEqual({ step: 2, command: 'codex', phase: 'needs_changes' })
    expect(byId.get('s2')?.verify).toBeUndefined()
    expect(byId.get('s3')?.verify).toBeUndefined()
    expect(byId.get('s4')?.verify).toBeUndefined()
    // step/command защитно коэрсятся (0/''), но валидная phase всё равно даёт запись.
    expect(byId.get('s5')?.verify).toEqual({ step: 0, command: '', phase: 'running' })
  })

  test('verify keeps the check name, kind and server command_name for the rail tooltip', () => {
    const { stages } = normalizeStatus({
      stages: [{ id: 's1', status: 'running', verify: { step: 2, command: 'codex-as-claude', kind: 'agent', name: 'Code review', command_name: 'Codex Reviewer', phase: 'running' } }],
    })
    expect(stages[0]?.verify).toEqual({ step: 2, command: 'codex-as-claude', kind: 'agent', name: 'Code review', commandName: 'Codex Reviewer', phase: 'running' })
  })

  test('unknown_command_name is the fallback prefix; missing or blank means Unknown', () => {
    expect(normalizeStatus({ unknown_command_name: 'test' }).unknownCommandName).toBe('test')
    expect(normalizeStatus({}).unknownCommandName).toBe('Unknown')
    expect(normalizeStatus({ unknown_command_name: '  ' }).unknownCommandName).toBe('Unknown')
    expect(normalizeStatus({ unknown_command_name: 7 }).unknownCommandName).toBe('Unknown')
  })

  // accepted_stalemate — синтезированный afm терминальный ПРИНЯТЫЙ исход должен пережить нормализацию
  // /api/status, иначе бейдж стадии пропадёт.
  test('парсит verify phase accepted_stalemate (review_patience) без отбрасывания', () => {
    const raw = {
      flow_name: 'demo',
      stages: [{ id: 's1', status: 'done', verify: { step: 2, command: 'codex', phase: 'accepted_stalemate' } }],
    }
    const { stages } = normalizeStatus(raw)
    expect(stages[0]?.verify).toEqual({ step: 2, command: 'codex', phase: 'accepted_stalemate' })
  })

  test('парсит is_script/paused_from/pre_note', () => {
    const raw = {
      flow_name: 'demo',
      stages: [
        { id: 's1', status: 'paused', is_script: true, paused_from: 'running', pre_note: 'учти лимиты' },
        { id: 's2', status: 'running' },
      ],
    }
    const { stages } = normalizeStatus(raw)
    const byId = new Map(stages.map((s) => [s.id, s]))
    expect(byId.get('s1')?.isScript).toBe(true)
    expect(byId.get('s1')?.pausedFrom).toBe('running')
    expect(byId.get('s1')?.preNote).toBe('учти лимиты')
    expect(byId.get('s2')?.isScript).toBe(false)
    expect(byId.get('s2')?.pausedFrom).toBe('')
    expect(byId.get('s2')?.preNote).toBe('')
  })

  // T7.9: awaiting_assistants_blocked различает «помощник ещё работает» (false/отсутствует) от «нужно решение
  // человека» (true) — дашборд рисует actionable attention только во втором случае.
  test('парсит awaiting_assistants_blocked, дефолт false при отсутствии/мусоре', () => {
    const raw = {
      flow_name: 'demo',
      stages: [
        { id: 's1', status: 'awaiting_assistants', awaiting_assistants_blocked: true },
        { id: 's2', status: 'awaiting_assistants', awaiting_assistants_blocked: false },
        { id: 's3', status: 'awaiting_assistants' },
        { id: 's4', status: 'awaiting_assistants', awaiting_assistants_blocked: 'yes' },
      ],
    }
    const { stages } = normalizeStatus(raw)
    const byId = new Map(stages.map((s) => [s.id, s]))
    expect(byId.get('s1')?.awaitingAssistantsBlocked).toBe(true)
    expect(byId.get('s2')?.awaitingAssistantsBlocked).toBe(false)
    expect(byId.get('s3')?.awaitingAssistantsBlocked).toBe(false)
    expect(byId.get('s4')?.awaitingAssistantsBlocked).toBe(false)
  })

  test('parses the pre-completion round and its blocked flag, ignoring a round without an id', () => {
    const round = { round_id: 'round-7', phase: 'reviewing', decision: 'needs_decision', correction_count: 1, max_failures: 2, task_ids: ['t1', 3] }
    const { stages } = normalizeStatus({
      flow_name: 'demo',
      stages: [
        { id: 's1', status: 'awaiting_pre_completion', pre_completion: round, pre_completion_blocked: true },
        { id: 's2', status: 'awaiting_pre_completion', pre_completion: { ...round, round_id: '' } },
        { id: 's3', status: 'running' },
      ],
    })
    expect(stages[0]?.preCompletion).toEqual({ roundId: 'round-7', phase: 'reviewing', decision: 'needs_decision', correctionCount: 1, maxFailures: 2, taskIds: ['t1'] })
    expect(stages[0]?.preCompletionBlocked).toBe(true)
    expect(stages[1]?.preCompletion).toBeUndefined()
    expect(stages[1]?.preCompletionBlocked).toBe(false)
    expect(stages[2]?.preCompletion).toBeUndefined()
  })

  test('парсит interactive/autonomous/has_dialog с дефолтом false', () => {
    const raw = {
      flow_name: 'demo',
      stages: [
        { id: 's1', status: 'running', interactive: true },
        { id: 's2', status: 'pending', autonomous: true, has_dialog: true },
        { id: 's3', status: 'pending' },
      ],
    }
    const { stages } = normalizeStatus(raw)
    const byId = new Map(stages.map((s) => [s.id, s]))
    expect(byId.get('s1')?.interactive).toBe(true)
    expect(byId.get('s1')?.autonomous).toBe(false)
    expect(byId.get('s1')?.hasDialog).toBe(false)
    expect(byId.get('s2')?.interactive).toBe(false)
    expect(byId.get('s2')?.autonomous).toBe(true)
    expect(byId.get('s2')?.hasDialog).toBe(true)
    expect(byId.get('s3')?.interactive).toBe(false)
    expect(byId.get('s3')?.autonomous).toBe(false)
    expect(byId.get('s3')?.hasDialog).toBe(false)
  })

  test('preserves array order as sent by the backend (no client-side sort)', () => {
    const raw = {
      flow_name: 'demo',
      stages: [
        { id: 'b', status: 'pending' },
        { id: 'a', status: 'running' },
        { id: 'c', status: 'done' },
      ],
    }
    const { stages } = normalizeStatus(raw)
    expect(stages.map((s) => s.id)).toEqual(['b', 'a', 'c'])
  })

  test('an empty stages array yields no stages', () => {
    const raw = { flow_name: 'demo', stages: [] }
    const { stages } = normalizeStatus(raw)
    expect(stages).toEqual([])
  })

  test('a missing/malformed stages field yields no stages', () => {
    const { stages } = normalizeStatus({ flow_name: 'demo' })
    expect(stages).toEqual([])
  })

  test('normalizes the optional description field when present', () => {
    const raw = {
      flow_name: 'demo',
      stages: [{ id: 's1', status: 'pending' }],
      description: 'Проект X: очистка изображений',
    }
    const status = normalizeStatus(raw)
    expect(status.description).toBe('Проект X: очистка изображений')
  })

  test('leaves description undefined when the backend does not send it', () => {
    const raw = {
      flow_name: 'demo',
      stages: [{ id: 's1', status: 'pending' }],
    }
    const status = normalizeStatus(raw)
    expect(status.description).toBeUndefined()
  })

  test('normalizes an unrecognized stage status to "pending"', () => {
    const raw = {
      flow_name: 'demo',
      stages: [{ id: 's1', status: 'not_a_real_status' }],
    }
    const { stages } = normalizeStatus(raw)
    expect(stages[0]?.status).toBe('pending')
  })

  test('skips a stage entry without a string id', () => {
    const raw = {
      flow_name: 'demo',
      stages: [{ status: 'running' }, { id: 's1', status: 'pending' }],
    }
    const { stages } = normalizeStatus(raw)
    expect(stages.map((s) => s.id)).toEqual(['s1'])
  })

  test('fetch rejection leaves status at the empty initial state', async () => {
    vi.spyOn(globalThis, 'fetch').mockRejectedValue(new Error('network down'))

    const { result } = renderHook(() => useStatus())

    await waitFor(() => {
      expect(globalThis.fetch).toHaveBeenCalled()
    })
    expect(result.current.flowName).toBe('')
    expect(result.current.stages).toEqual([])
    expect(result.current.startedAt).toBe('')
  })

  test('response.ok === false leaves status at the empty initial state', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue({
      ok: false,
      json: async () => ({ flow_name: 'should-not-apply', stages: [] }),
    } as Response)

    const { result } = renderHook(() => useStatus())

    await waitFor(() => {
      expect(globalThis.fetch).toHaveBeenCalled()
    })
    expect(result.current.flowName).toBe('')
    expect(result.current.stages).toEqual([])
  })

  test('CRITICAL: discards a stale response that resolves after a newer request was issued', async () => {
    // Живой баг: несколько значимых WS-событий подряд issue несколько независимых fetch.
    let callIndex = 0
    const deferred: Array<(data: unknown) => void> = []
    vi.spyOn(globalThis, 'fetch').mockImplementation(() => {
      const idx = callIndex++
      return new Promise<Response>((resolve) => {
        deferred[idx] = (data) => resolve({ ok: true, json: async () => data } as Response)
      })
    })

    const { result } = renderHook(() => useStatus())
    await waitFor(() => expect(deferred[0]).toBeDefined())

    // Второй (более новый) запрос issued до того, как первый успел резолвиться.
    result.current.refresh()
    await waitFor(() => expect(deferred[1]).toBeDefined())

    // Резолвим НЕ по порядку: новый запрос отвечает первым.
    deferred[1]!({ flow_name: 'newer', stages: [] })
    await waitFor(() => expect(result.current.flowName).toBe('newer'))

    // Устаревший запрос отвечает последним — не должен откатить состояние назад.
    deferred[0]!({ flow_name: 'stale', stages: [] })
    await new Promise((r) => setTimeout(r, 10))
    expect(result.current.flowName).toBe('newer')
  })

  test('refresh() triggers a fresh fetch on demand (WS refresh channel)', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValue({
      ok: true,
      json: async () => ({ flow_name: 'v1', stages: [] }),
    } as Response)

    const { result } = renderHook(() => useStatus())

    await waitFor(() => {
      expect(result.current.flowName).toBe('v1')
    })

    const callsBefore = fetchSpy.mock.calls.length
    result.current.refresh()

    await waitFor(() => {
      expect(fetchSpy.mock.calls.length).toBeGreaterThan(callsBefore)
    })
  })

  test('normalizeStatus parses idle/backoff fields', () => {
    const result = normalizeStatus({
      flow_name: 'demo',
      stages: [{ id: 's1', status: 'running', updated_at: '' }],
      idle_accumulated_ms: 5000,
      idle_since: '2026-08-07T10:00:00Z',
      backoff_accumulated_ms: 3000,
      backoff_open_since: ['2026-08-07T10:05:00Z', '2026-08-07T10:06:00Z'],
    })

    expect(result.idleAccumulatedMs).toBe(5000)
    expect(result.idleSince).toBe('2026-08-07T10:00:00Z')
    expect(result.backoffAccumulatedMs).toBe(3000)
    expect(result.backoffOpenSince).toEqual(['2026-08-07T10:05:00Z', '2026-08-07T10:06:00Z'])
  })

  test('normalizeStatus defaults idle/backoff fields when absent', () => {
    const result = normalizeStatus({ flow_name: 'demo', stages: [] })

    expect(result.idleAccumulatedMs).toBe(0)
    expect(result.idleSince).toBeNull()
    expect(result.backoffAccumulatedMs).toBe(0)
    expect(result.backoffOpenSince).toEqual([])
  })

  test('normalizeStatus: reads the ordered stages array directly (no per-id maps)', () => {
    const raw = {
      flow_name: 'demo',
      started_at: '2026-08-10T00:00:00Z',
      stages: [
        { id: 'b', name: 'Stage B', status: 'running', updated_at: '2026-08-10T00:01:00Z',
          interactive: false, autonomous: true, auto_approve: false, has_dialog: false,
          show_plan: false, show_dialog: true },
        { id: 'a', name: '', status: 'pending', updated_at: '',
          interactive: true, autonomous: false, auto_approve: true, has_dialog: false,
          show_plan: true, show_dialog: true },
      ],
      idle_accumulated_ms: 0,
      backoff_accumulated_ms: 0,
    }

    const status = normalizeStatus(raw)

    expect(status.stages.map((s) => s.id)).toEqual(['b', 'a']) // order preserved, not sorted
    expect(status.stages[0]).toMatchObject({
      id: 'b', name: 'Stage B', status: 'running', autonomous: true, showPlan: false, showDialog: true,
    })
    expect(status.stages[1]).toMatchObject({
      id: 'a', interactive: true, autoApprove: true, showPlan: true, showDialog: true,
    })
  })

  test('refetches status when the tab regains visibility (background-tab poll throttling)', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue({
      ok: true,
      json: async () => ({ flow_name: 'demo', stages: [] }),
    } as Response)

    renderHook(() => useStatus())
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))

    Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true })
    document.dispatchEvent(new Event('visibilitychange'))

    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
  })

  test('ignores visibilitychange while the tab is still hidden', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue({
      ok: true,
      json: async () => ({ flow_name: 'demo', stages: [] }),
    } as Response)

    renderHook(() => useStatus())
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))

    Object.defineProperty(document, 'visibilityState', { value: 'hidden', configurable: true })
    document.dispatchEvent(new Event('visibilitychange'))

    await new Promise((resolve) => setTimeout(resolve, 10))
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  test('normalizeStatus maps capabilities.file_browser to capabilities.fileBrowser', () => {
    const result = normalizeStatus({
      flow_name: 'demo',
      stages: [],
      capabilities: { file_browser: true },
    })

    expect(result.capabilities.fileBrowser).toBe(true)
  })

  test('normalizeStatus maps the budget capabilities and defaults them to off', () => {
    const on = normalizeStatus({ flow_name: 'demo', stages: [], capabilities: { budgets: true, budget_export: true } })
    expect(on.capabilities).toMatchObject({ budgets: true, budgetExport: true })
    const off = normalizeStatus({ flow_name: 'demo', stages: [], capabilities: { budgets: 'yes' } })
    expect(off.capabilities).toMatchObject({ budgets: false, budgetExport: false })
  })

  test('normalizeStatus defaults capabilities.fileBrowser to false when absent', () => {
    const result = normalizeStatus({ flow_name: 'demo', stages: [] })

    expect(result.capabilities.fileBrowser).toBe(false)
  })

  test('normalizeStatus maps capabilities.side_agent to capabilities.sideAgent', () => {
    const result = normalizeStatus({ flow_name: 'demo', stages: [], capabilities: { side_agent: true } })
    expect(result.capabilities.sideAgent).toBe(true)
  })

  test('normalizeStatus defaults capabilities.sideAgent to false when absent (old backend)', () => {
    expect(normalizeStatus({ flow_name: 'demo', stages: [] }).capabilities.sideAgent).toBe(false)
    expect(normalizeStatus({ flow_name: 'demo', stages: [], capabilities: {} }).capabilities.sideAgent).toBe(false)
  })

  test('normalizeStatus maps capabilities.add_stage and graph_revision (Этап 9)', () => {
    const result = normalizeStatus({ flow_name: 'demo', stages: [], capabilities: { add_stage: true }, graph_revision: 7 })
    expect(result.capabilities.addStage).toBe(true)
    expect(result.graphRevision).toBe(7)
  })

  test('normalizeStatus defaults capabilities.addStage to false and graphRevision to 0 when absent', () => {
    const result = normalizeStatus({ flow_name: 'demo', stages: [] })
    expect(result.capabilities.addStage).toBe(false)
    expect(result.graphRevision).toBe(0)
  })

  test('normalizeStatus maps capabilities.collaboration to capabilities.collaboration', () => {
    const result = normalizeStatus({ flow_name: 'demo', stages: [], capabilities: { collaboration: true } })
    expect(result.capabilities.collaboration).toBe(true)
  })

  test('normalizeStatus defaults capabilities.collaboration to false when absent (old backend)', () => {
    expect(normalizeStatus({ flow_name: 'demo', stages: [] }).capabilities.collaboration).toBe(false)
    expect(normalizeStatus({ flow_name: 'demo', stages: [], capabilities: {} }).capabilities.collaboration).toBe(false)
  })

  test('normalizeStatus maps collaboration_mode "assistants" and "team"', () => {
    expect(normalizeStatus({ flow_name: 'demo', stages: [], collaboration_mode: 'assistants' }).collaborationMode).toBe('assistants')
    expect(normalizeStatus({ flow_name: 'demo', stages: [], collaboration_mode: 'team' }).collaborationMode).toBe('team')
  })

  test('normalizeStatus falls back to collaborationMode "team" when collaboration_mode is absent (old backend) or unknown', () => {
    expect(normalizeStatus({ flow_name: 'demo', stages: [] }).collaborationMode).toBe('team')
    expect(normalizeStatus({ flow_name: 'demo', stages: [], collaboration_mode: 'garbage' }).collaborationMode).toBe('team')
    expect(normalizeStatus({ flow_name: 'demo', stages: [], collaboration_mode: 'Assistants' }).collaborationMode).toBe('team')
    expect(normalizeStatus({ flow_name: 'demo', stages: [], collaboration_mode: 7 }).collaborationMode).toBe('team')
    expect(normalizeStatus({ flow_name: 'demo', stages: [], collaboration_mode: null }).collaborationMode).toBe('team')
  })

  test('normalizeStatus maps hide_attach_helpers only for a boolean true', () => {
    expect(normalizeStatus({ flow_name: 'demo', stages: [], hide_attach_helpers: true }).hideAttachHelpers).toBe(true)
    expect(normalizeStatus({ flow_name: 'demo', stages: [], hide_attach_helpers: false }).hideAttachHelpers).toBe(false)
  })

  test('normalizeStatus falls back to hideAttachHelpers false when the field is absent (old backend) or malformed', () => {
    expect(normalizeStatus({ flow_name: 'demo', stages: [] }).hideAttachHelpers).toBe(false)
    expect(normalizeStatus({ flow_name: 'demo', stages: [], hide_attach_helpers: 'true' }).hideAttachHelpers).toBe(false)
    expect(normalizeStatus({ flow_name: 'demo', stages: [], hide_attach_helpers: 1 }).hideAttachHelpers).toBe(false)
    expect(normalizeStatus({ flow_name: 'demo', stages: [], hide_attach_helpers: null }).hideAttachHelpers).toBe(false)
  })

  test('a failed poll keeps the last received hideAttachHelpers', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValueOnce({
      ok: true,
      json: async () => ({ flow_name: 'demo', stages: [], hide_attach_helpers: true }),
    } as Response)

    const { result } = renderHook(() => useStatus())
    await waitFor(() => expect(result.current.hideAttachHelpers).toBe(true))

    fetchSpy.mockRejectedValue(new Error('network down'))
    const callsBefore = fetchSpy.mock.calls.length
    result.current.refresh()
    await waitFor(() => expect(fetchSpy.mock.calls.length).toBeGreaterThan(callsBefore))

    expect(result.current.hideAttachHelpers).toBe(true)
  })

  test('normalizeStatus reads run_id and defaults to "" when absent/non-string', () => {
    expect(normalizeStatus({ flow_name: 'demo', stages: [], run_id: 'demo-123-ab12' }).runId).toBe('demo-123-ab12')
    expect(normalizeStatus({ flow_name: 'demo', stages: [] }).runId).toBe('')
    expect(normalizeStatus({ flow_name: 'demo', stages: [], run_id: 42 }).runId).toBe('')
  })

  test('maps flow_pause_state and flow_paused_stages', () => {
    const s = normalizeStatus({ flow_name: 'demo', stages: [], flow_pause_state: 'paused', flow_paused_stages: ['s1'] })
    expect(s.flowPauseState).toBe('paused')
    expect(s.flowPausedStages).toEqual(['s1'])
  })

  test('normalizeStatus maps flow_pause_state "resuming"', () => {
    const s = normalizeStatus({ flow_name: 'demo', stages: [], flow_pause_state: 'resuming' })
    expect(s.flowPauseState).toBe('resuming')
  })

  test('normalizeStatus defaults flow_pause_state to "none" and flow_paused_stages to [] when absent/malformed', () => {
    const s = normalizeStatus({ flow_name: 'demo', stages: [] })
    expect(s.flowPauseState).toBe('none')
    expect(s.flowPausedStages).toEqual([])

    const s2 = normalizeStatus({ flow_name: 'demo', stages: [], flow_pause_state: 'bogus', flow_paused_stages: 'not-an-array' })
    expect(s2.flowPauseState).toBe('none')
    expect(s2.flowPausedStages).toEqual([])
  })

  test('refetches status on window focus', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue({
      ok: true,
      json: async () => ({ flow_name: 'demo', stages: [] }),
    } as Response)

    renderHook(() => useStatus())
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))

    window.dispatchEvent(new Event('focus'))

    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
  })

  test('normalizeStatus: fully old JSON shape (no accounting, no cost, no coverage_issues)', () => {
    const raw = {
      flow_name: 'old-backend',
      started_at: '2026-09-15T10:00:00Z',
      stages: [
        { id: 's1', status: 'running', name: 'Stage 1', updated_at: '2026-09-15T10:01:00Z' },
        { id: 's2', status: 'pending', name: 'Stage 2', updated_at: '' },
      ],
      idle_accumulated_ms: 0,
      backoff_accumulated_ms: 0,
      // NO accounting, NO coverage_issues, NO cost on stages, NO run_cost/run_overhead_cost
    }

    const status = normalizeStatus(raw)

    // accounting должен быть {supported: false} для старого бэкенда
    expect(status.accounting).toEqual({ supported: false })
    // coverageIssues должен быть пустым массивом
    expect(status.coverageIssues).toEqual([])
    // runCost и runOverheadCost отсутствуют (undefined)
    expect(status.runCost).toBeUndefined()
    expect(status.runOverheadCost).toBeUndefined()
    // Стадии не имеют cost
    expect(status.stages[0]?.cost).toBeUndefined()
    expect(status.stages[1]?.cost).toBeUndefined()
  })

  test('normalizeStatus: new shape with full accounting, cost, and coverage_issues', () => {
    const raw = {
      flow_name: 'new-backend',
      started_at: '2026-09-15T10:00:00Z',
      stages: [
        {
          id: 's1',
          status: 'done',
          name: 'Stage 1',
          updated_at: '2026-09-15T10:01:00Z',
          cost: {
            display_cost: '$0.42',
            coverage: 'full',
            estimated_cost_usd: 0.42,
            metered: 100,
            priced_invocations: 1,
            unpriced: 0,
            unmetered: 0,
            models: ['claude-3-5-sonnet-20241022'],
            uncached_input: 500,
            cache_read: 100,
            cache_write_5m: 50,
            cache_write_1h: 0,
            cache_write_other: 0,
            output: 200,
            reasoning_output: 0,
            total_tokens: 850,
            cache_write_total: 50,
            cache_hit_ratio: 0.15,
            phases: { planning: 850 },
          },
        },
      ],
      run_cost: {
        display_cost: '$0.50',
        coverage: 'partial',
        estimated_cost_usd: 0.50,
        metered: 120,
        priced_invocations: 1,
        unpriced: 10,
        unmetered: 0,
        models: ['claude-3-5-sonnet-20241022'],
        uncached_input: 600,
        cache_read: 150,
        cache_write_5m: 60,
        cache_write_1h: 0,
        cache_write_other: 0,
        output: 250,
        reasoning_output: 0,
        total_tokens: 1000,
        cache_write_total: 60,
        cache_hit_ratio: 0.2,
        phases: { planning: 1000 },
      },
      run_overhead_cost: {
        display_cost: '$0.08',
        coverage: 'none',
        estimated_cost_usd: 0.08,
        metered: 20,
        priced_invocations: 0,
        unpriced: 20,
        unmetered: 0,
        models: [],
        uncached_input: 100,
        cache_read: 0,
        cache_write_5m: 0,
        cache_write_1h: 0,
        cache_write_other: 0,
        output: 50,
        reasoning_output: 0,
        total_tokens: 150,
        cache_write_total: 0,
        cache_hit_ratio: null,
        phases: { overhead: 150 },
      },
      coverage_issues: [
        {
          kind: 'unpriced',
          attribution: { kind: 'run_overhead' },
          phase: 'planning',
          channel: 'stdout',
          model: 'claude-3-5-sonnet-20241022',
          reason: 'Model not in pricing database',
          count: 10,
        },
        {
          kind: 'unmetered',
          attribution: { kind: 'stage', stage_id: 's1' },
          phase: 'implementation',
          channel: 'stderr',
          model: 'claude-3-5-sonnet-20241022',
          reason: 'Could not detect token count',
          count: 5,
        },
      ],
      accounting: {
        health: 'ok',
        has_data: true,
      },
      idle_accumulated_ms: 0,
      backoff_accumulated_ms: 0,
    }

    const status = normalizeStatus(raw)

    // accounting должен быть {supported: true, health: 'ok', hasData: true}.
    // show_money отсутствует в raw → showMoney дефолтит в false.
    expect(status.accounting).toEqual({ supported: true, health: 'ok', hasData: true, showMoney: false })

    // runCost должен быть маппирован
    expect(status.runCost).toBeDefined()
    expect(status.runCost?.displayCost).toBe('$0.50')
    expect(status.runCost?.coverage).toBe('partial')
    expect(status.runCost?.estimatedCostUsd).toBe(0.50)
    expect(status.runCost?.cacheHitRatio).toBe(0.2)

    // runOverheadCost должен быть маппирован
    expect(status.runOverheadCost).toBeDefined()
    expect(status.runOverheadCost?.displayCost).toBe('$0.08')
    expect(status.runOverheadCost?.coverage).toBe('none')
    expect(status.runOverheadCost?.cacheHitRatio).toBeNull()

    // coverageIssues должны быть маппированы
    expect(status.coverageIssues).toHaveLength(2)
    expect(status.coverageIssues[0]).toMatchObject({
      kind: 'unpriced',
      attribution: { kind: 'run_overhead' },
      phase: 'planning',
    })
    expect(status.coverageIssues[1]).toMatchObject({
      kind: 'unmetered',
      attribution: { kind: 'stage', stageId: 's1' },
      phase: 'implementation',
    })

    // Stage cost должен быть маппирован
    expect(status.stages[0]?.cost).toBeDefined()
    expect(status.stages[0]?.cost?.displayCost).toBe('$0.42')
    expect(status.stages[0]?.cost?.coverage).toBe('full')
    expect(status.stages[0]?.cost?.pricedInvocations).toBe(1)
    expect(status.stages[0]?.cost?.cacheHitRatio).toBe(0.15)
    expect(status.stages[0]?.cost?.phases).toEqual({ planning: 850 })
  })

  test('normalizeStatus reads version from obj.version and defaults to "" when missing/non-string', () => {
    expect(normalizeStatus({ flow_name: 'demo', stages: [], version: 'v1.1.28' }).version).toBe('v1.1.28')
    expect(normalizeStatus({ flow_name: 'demo', stages: [], version: 'dev' }).version).toBe('dev')
    // Отсутствует → '' (старый бэкенд без поля version).
    expect(normalizeStatus({ flow_name: 'demo', stages: [] }).version).toBe('')
    // Не строка → '' (защитно).
    expect(normalizeStatus({ flow_name: 'demo', stages: [], version: 42 }).version).toBe('')
  })

  test('normalizeStatus maps host time zone and utc offset; older server yields "" and null', () => {
    const tokyo = normalizeStatus({ flow_name: 'f', stages: [], time_zone: 'Asia/Tokyo', utc_offset_minutes: 540 })
    expect(tokyo.timeZone).toBe('Asia/Tokyo')
    expect(tokyo.utcOffsetMinutes).toBe(540)

    // Новый бэкенд с неопознанной зоной: имя пустое, но подписанный offset сохраняется (включая 0 и отрицательные).
    const offsetOnly = normalizeStatus({ flow_name: 'f', stages: [], time_zone: '', utc_offset_minutes: -210 })
    expect(offsetOnly.timeZone).toBe('')
    expect(offsetOnly.utcOffsetMinutes).toBe(-210)
    expect(normalizeStatus({ flow_name: 'f', stages: [], time_zone: '', utc_offset_minutes: 0 }).utcOffsetMinutes).toBe(0)

    // Старый бэкенд без обоих полей → '' и null (сигнал для browser-local fallback в провайдере).
    const older = normalizeStatus({ flow_name: 'f', stages: [] })
    expect(older.timeZone).toBe('')
    expect(older.utcOffsetMinutes).toBeNull()

    // Неверные типы трактуются как отсутствие.
    const bad = normalizeStatus({ flow_name: 'f', stages: [], time_zone: 42, utc_offset_minutes: 'x' })
    expect(bad.timeZone).toBe('')
    expect(bad.utcOffsetMinutes).toBeNull()
  })

  test('normalizeStatus: accounting.show_money=true maps to showMoney:true', () => {
    const raw = {
      flow_name: 'f',
      started_at: '2026-01-01T00:00:00Z',
      stages: [],
      accounting: { health: 'ok', has_data: true, show_money: true },
    }
    const status = normalizeStatus(raw)
    expect(status.accounting).toEqual({ supported: true, health: 'ok', hasData: true, showMoney: true })
  })

  test('парсит quota (awaiting_quota / quota-пауза) в camelCase, мусор и отсутствие дают undefined', () => {
    const { stages } = normalizeStatus({
      stages: [
        {
          id: 'a', status: 'awaiting_quota',
          quota: { provider: 'claude', window: 'five_hour', source: 'structured', until: '2026-10-23T17:02:06Z', reset_at: '2026-10-23T17:02:00Z' },
        },
        { id: 'b', status: 'paused', paused_from: 'awaiting_quota', quota: { provider: 'codex', source: 'text', reset_at: '2026-10-24T05:00:00Z', pause_reason: 'exceeds_max_wait' } },
        { id: 'c', status: 'running' },
        { id: 'd', status: 'awaiting_quota', quota: 'oops' },
        { id: 'e', status: 'awaiting_quota', quota: { source: 'probe' } },
        { id: 'f', status: 'awaiting_quota', quota: { provider: 'claude', source: 'bogus', pause_reason: 'bogus' } },
      ],
    })
    const byId = new Map(stages.map((s) => [s.id, s]))
    expect(byId.get('a')?.status).toBe('awaiting_quota')
    expect(byId.get('a')?.quota).toEqual({
      provider: 'claude', window: 'five_hour', source: 'structured', until: '2026-10-23T17:02:06Z', resetAt: '2026-10-23T17:02:00Z', pauseReason: '',
    })
    expect(byId.get('b')?.pausedFrom).toBe('awaiting_quota')
    expect(byId.get('b')?.quota).toEqual({
      provider: 'codex', window: '', source: 'text', until: '', resetAt: '2026-10-24T05:00:00Z', pauseReason: 'exceeds_max_wait',
    })
    expect(byId.get('c')?.quota).toBeUndefined()
    expect(byId.get('d')?.quota).toBeUndefined()
    expect(byId.get('e')?.quota).toBeUndefined() // provider обязателен
    expect(byId.get('f')?.quota).toMatchObject({ provider: 'claude', source: 'text', pauseReason: '' }) // неизвестные enum → безопасные значения
  })

  test('парсит declared_assistants: битые элементы отброшены, старый сервер и пустой список дают undefined', () => {
    const { stages } = normalizeStatus({
      stages: [
        {
          id: 'a', status: 'pending',
          declared_assistants: [
            { profile: 'reviewer', name: 'Code reviewer', trigger: 'checkpoints', mode: 'required', loop_every: '5m' },
            { profile: 'scribe', name: '', trigger: 'on_full_moon' },
            { profile: '', name: 'no profile', trigger: 'one_shot', mode: 'advisory' },
            { profile: 'x' },
            'oops',
          ],
        },
        { id: 'b', status: 'pending' },
        { id: 'c', status: 'pending', declared_assistants: [] },
        { id: 'd', status: 'pending', declared_assistants: 'oops' },
      ],
    })
    const byId = new Map(stages.map((s) => [s.id, s]))
    expect(byId.get('a')?.declaredAssistants).toEqual([
      { profile: 'reviewer', name: 'Code reviewer', trigger: 'checkpoints', mode: 'required', loopEvery: '5m' },
      { profile: 'scribe', name: 'scribe', trigger: 'on_full_moon', mode: 'advisory', loopEvery: undefined },
    ])
    expect(byId.get('b')?.declaredAssistants).toBeUndefined()
    expect(byId.get('c')?.declaredAssistants).toBeUndefined()
    expect(byId.get('d')?.declaredAssistants).toBeUndefined()
  })

  test('парсит timing по Go-контракту StageTimingView, мусор и отсутствие дают undefined', () => {
    const { stages } = normalizeStatus({
      stages: [
        {
          id: 'a', status: 'running',
          timing: {
            started: true, complete: true,
            work_ms: 1500, approval_ms: 0, helpers_ms: 20, backoff_ms: 30, scheduling_ms: 40, paused_ms: 50,
            open: { kind: 'work', since: '2026-10-30T20:44:12Z' },
          },
        },
        { id: 'b', status: 'pending', timing: { started: false, complete: true } },
        { id: 'c', status: 'done', timing: { started: true, complete: true, work_ms: 7, approval_ms: 0, helpers_ms: 0, backoff_ms: 0, scheduling_ms: 0, paused_ms: 0 } },
        { id: 'd', status: 'running', timing: { started: true, complete: false } },
        { id: 'e', status: 'running' },
        { id: 'f', status: 'running', timing: 'oops' },
        { id: 'g', status: 'running', timing: { started: 'yes', complete: true } },
        // Полные данные без числа в сумме не превращаются в выдуманный ноль.
        { id: 'h', status: 'running', timing: { started: true, complete: true, work_ms: 5 } },
        { id: 'i', status: 'running', timing: { started: true, complete: true, work_ms: 5, approval_ms: 0, helpers_ms: 0, backoff_ms: 0, scheduling_ms: 0, paused_ms: 0, open: { kind: 'bogus', since: '2026-10-30T20:44:12Z' } } },
      ],
    })
    const byId = new Map(stages.map((s) => [s.id, s]))
    expect(byId.get('a')?.timing).toEqual({
      started: true, complete: true,
      ms: { work: 1500, approval: 0, helpers: 20, backoff: 30, scheduling: 40, paused: 50 },
      open: { kind: 'work', sinceMs: Date.parse('2026-10-30T20:44:12Z') },
    })
    expect(byId.get('b')?.timing).toEqual({ started: false, complete: true })
    expect(byId.get('c')?.timing?.open).toBeUndefined()
    expect(byId.get('c')?.timing?.ms?.work).toBe(7)
    expect(byId.get('d')?.timing).toEqual({ started: true, complete: false })
    expect(byId.get('e')?.timing).toBeUndefined()
    expect(byId.get('f')?.timing).toBeUndefined()
    expect(byId.get('g')?.timing).toBeUndefined()
    expect(byId.get('h')?.timing).toEqual({ started: true, complete: false })
    expect(byId.get('i')?.timing?.open).toBeUndefined()
  })

  test('normalizeStatus maps the usage analytics capability and status block', () => {
    const result = normalizeStatus({
      flow_name: 'demo', stages: [], capabilities: { usage_analytics: true }, analytics: { revision: 'u7.j12.m3', mode: 'no_money', models: 2, agents: 4 },
    })
    expect(result.usageAnalytics).toEqual({ revision: 'u7.j12.m3', mode: 'no_money', counts: { models: 2, agents: 4 } })
  })

  test('normalizeStatus has no usage analytics without the capability or with a broken block (old backend)', () => {
    expect(normalizeStatus({ flow_name: 'demo', stages: [] }).usageAnalytics).toBeNull()
    expect(normalizeStatus({ flow_name: 'demo', stages: [], capabilities: { usage_analytics: true } }).usageAnalytics).toBeNull()
    expect(normalizeStatus({ flow_name: 'demo', stages: [], capabilities: { usage_analytics: true }, analytics: { revision: 'r', mode: 'free' } }).usageAnalytics).toBeNull()
    expect(normalizeStatus({ flow_name: 'demo', stages: [], capabilities: {}, analytics: { revision: 'r', mode: 'full' } }).usageAnalytics).toBeNull()
  })
})
