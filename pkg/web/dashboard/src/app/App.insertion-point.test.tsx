import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { App } from './App'

class Socket {
  static last: Socket
  onmessage: ((event: { data: string }) => void) | null = null
  constructor() { Socket.last = this }
  close() {}
}

class FakeNotification {
  static permission: NotificationPermission = 'granted'
  static titles: string[] = []
  onclick: (() => void) | null = null
  constructor(title: string) { FakeNotification.titles.push(title) }
  close() {}
}

const REASON = 'stage plan of tasks: plan/stages.json:\nstage "first" uses an unknown template'

const stageView = (id: string, status: string, extra: Record<string, unknown> = {}) =>
  ({ id, name: `The ${id}`, status, updated_at: '2026-12-01T10:00:00Z', show_plan: false, show_dialog: false, ...extra })
// The server shows a point only when it stands; its panel comes with it.
const point = (status: string, extra: Record<string, unknown> = {}) => {
  const stands = status === 'failed' || status === 'paused'
  return stageView('tasks', status, { stages_from: 'plan/stages.json', show_plan: stands, ...(stands ? {} : { hidden: true }), ...extra })
}

let stages: unknown[] = []

function setup(first: unknown[], { mesh = false } = {}) {
  stages = first
  return vi.spyOn(globalThis, 'fetch').mockImplementation(async (input) => {
    const url = String(input)
    const json = (value: unknown) => ({ ok: true, json: async () => value }) as Response
    if (url.includes('/api/status')) {
      return json({
        flow_name: 'f', run_id: 'r', run_status: 'running', flow_pause_state: 'none', stages, collaboration_mode: 'team',
        capabilities: { collaboration: mesh }, accounting: { health: 'ok', has_data: false, show_money: true },
      })
    }
    if (mesh && url.includes('/api/mesh/participants')) return json({ participants: [{ id: 'user', kind: 'user', scope: 'run', reachable: true }] })
    if (mesh && url.includes('/api/mesh/stages/')) return json({ messages: [], threads: [], next_cursor: 0, has_more: false })
    if (mesh && url.includes('/api/mesh/board')) return json({ entries: [] })
    if (mesh && url.includes('/api/mesh/threads')) return json({ threads: [] })
    if (url.includes('/api/mesh/')) return { ok: false, status: 404, json: async () => ({}) } as Response
    if (url.includes('/plan')) return { ok: true, text: async () => '' } as Response
    return json([])
  })
}

let seq = 0
// The page is not mounted again: the next status comes after a live event, as in a running flow.
async function statusBecomes(next: unknown[]) {
  stages = next
  seq += 1
  await act(async () => Socket.last.onmessage?.({ data: JSON.stringify({ type: 'agent_completed', seq, stage_id: 'plan', data: 'implementation' }) }))
}

const rail = () => document.getElementById('stages-list') as HTMLElement
const railStages = () => [...rail().querySelectorAll('[data-stage-id]')].map((row) => row.getAttribute('data-stage-id'))
const progress = () => document.getElementById('progress-text')?.textContent
const title = () => document.getElementById('detail-title')
const requested = () => vi.mocked(fetch).mock.calls.map(([input]) => String(input))

beforeEach(() => {
  vi.stubGlobal('WebSocket', Socket)
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  localStorage.clear()
})

it('shows only the ordinary stages before the insertion and the added ones at their place after it, without a reload', async () => {
  setup([stageView('plan', 'running'), point('pending'), stageView('check', 'pending')])
  render(<App />)
  await waitFor(() => expect(railStages()).toEqual(['plan', 'check']))
  expect(progress()).toBe('0 of 2 done')

  await statusBecomes([
    stageView('plan', 'done'), point('done'), stageView('first', 'running'), stageView('second', 'pending'), stageView('check', 'pending'),
  ])
  await waitFor(() => expect(railStages()).toEqual(['plan', 'first', 'second', 'check']))
  expect(progress()).toBe('1 of 4 done')
  // The workspace follows the run into the first of them.
  await waitFor(() => expect(title()).toHaveTextContent('first'))
})

it('a failed insertion point is a failed stage: it takes the attention, says why and offers Retry', async () => {
  setup([stageView('plan', 'running'), point('pending'), stageView('check', 'pending')])
  render(<App />)
  await waitFor(() => expect(railStages()).toEqual(['plan', 'check']))

  await statusBecomes([stageView('plan', 'done'), point('failed', { failure_reason: REASON }), stageView('check', 'pending')])
  await waitFor(() => expect(title()).toHaveTextContent('tasks'))
  expect(railStages()).toEqual(['plan', 'tasks', 'check'])
  expect(progress()).toBe('1 of 3 done')
  expect(screen.getByText('Stage failed')).toBeInTheDocument()
  expect(document.getElementById('failure-reason')?.textContent).toBe(REASON)
  expect(screen.queryByText('No plan yet')).toBeNull()

  fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
  await waitFor(() => expect(requested()).toContain('/api/stages/tasks/retry'))
  expect(requested()).not.toContain('/api/stages/tasks/plan')
})

it('a retried insertion point leaves the list and the workspace moves on to the added stage', async () => {
  setup([stageView('plan', 'done'), point('failed', { failure_reason: REASON }), stageView('check', 'pending')])
  render(<App />)
  await waitFor(() => expect(title()).toHaveTextContent('tasks'))

  await statusBecomes([stageView('plan', 'done'), point('done'), stageView('first', 'running'), stageView('check', 'pending')])
  await waitFor(() => expect(title()).toHaveTextContent('first'))
  expect(railStages()).toEqual(['plan', 'first', 'check'])
  expect(screen.queryByText('Stage failed')).toBeNull()
})

it('a failed insertion point has no agent to write to and takes no helper', async () => {
  setup([stageView('plan', 'done'), stageView('other', 'running'), point('failed', { failure_reason: REASON })], { mesh: true })
  render(<App />)
  await waitFor(() => expect(title()).toHaveTextContent('tasks'))
  fireEvent.click(screen.getByRole('tab', { name: 'Feed' }))
  expect(screen.queryByRole('combobox', { name: 'Message the mesh' })).toBeNull()
  expect(requested().filter((url) => url.includes('assistant-profiles') && url.includes('tasks'))).toEqual([])

  // The same run offers both on a stage with an agent.
  fireEvent.click(within(rail()).getByRole('button', { name: /^other/ }))
  expect(await screen.findByRole('combobox', { name: 'Message the mesh' })).toBeInTheDocument()
})

it('the run is not reported as completed while a hidden insertion point still has stages to add', async () => {
  FakeNotification.titles = []
  vi.stubGlobal('Notification', FakeNotification)
  localStorage.setItem('afm-notifications-enabled', '1')
  setup([stageView('plan', 'running'), point('pending')])
  render(<App />)
  await waitFor(() => expect(railStages()).toEqual(['plan']))

  await statusBecomes([stageView('plan', 'done'), point('running')])
  await waitFor(() => expect(progress()).toBe('1 of 1 done'))
  expect(FakeNotification.titles).toEqual([])

  await statusBecomes([stageView('plan', 'done'), point('done'), stageView('first', 'running')])
  await waitFor(() => expect(progress()).toBe('1 of 2 done'))
  await statusBecomes([stageView('plan', 'done'), point('done'), stageView('first', 'done')])
  await waitFor(() => expect(FakeNotification.titles).toEqual(['Flow completed']))
})
