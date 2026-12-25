import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, test, vi } from 'vitest'
import { AddStageDialog } from './AddStageDialog'

const stages = [
  { id: 'build', title: 'Build' },
  { id: 'deploy', title: 'Deploy' },
]

function renderDialog(overrides: Partial<Parameters<typeof AddStageDialog>[0]> = {}) {
  const onCommitted = vi.fn()
  const onCancel = vi.fn()
  render(
    <AddStageDialog
      capabilityEnabled={true}
      graphRevision={3}
      stages={stages}
      onCommitted={onCommitted}
      onCancel={onCancel}
      {...overrides}
    />,
  )
  return { onCommitted, onCancel }
}

function okResponse(body: unknown): Response {
  return { ok: true, json: async () => body } as Response
}

function errResponse(status: number, code: string): Response {
  return { ok: false, status, json: async () => ({ error: code }) } as Response
}

function fillCommonFields(stageId: string, command: string, prompt: string): void {
  fireEvent.change(screen.getByLabelText(/^stage id$/i), { target: { value: stageId } })
  fireEvent.change(screen.getByLabelText(/^command$/i), { target: { value: command } })
  fireEvent.change(screen.getByLabelText(/^prompt$/i), { target: { value: prompt } })
}

describe('AddStageDialog', () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  // TestDialog_ShowsDependencyDiffNotJustPosition — dev-plan.md §11.3: inserting before an existing stage must
  // surface the actual dependency DIFF of the target (before vs. after), not merely "a new row will appear".
  test('TestDialog_ShowsDependencyDiffNotJustPosition', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      okResponse({
        stage: { id: 'lint', command: 'claude', prompt: 'lint it', depends_on: ['build'], extra_deps: { deploy: ['lint'] } },
        graph_revision: 4,
      }),
    )
    renderDialog()

    fireEvent.click(screen.getByRole('radio', { name: /insert before an existing stage/i }))
    fireEvent.change(screen.getByLabelText(/target stage/i), { target: { value: 'deploy' } })
    fillCommonFields('lint', 'claude', 'lint it')

    const before = (await screen.findByText(/before — deploy depends on/i)).closest('.graph-preview-diff-col')
    const after = screen.getByText(/after — deploy depends on/i).closest('.graph-preview-diff-col')
    expect(before).toHaveTextContent('build')
    expect(before).not.toHaveTextContent('lint')
    expect(after).toHaveTextContent('build')
    expect(after).toHaveTextContent('lint')
  })

  // The commit names only the target: the server takes the real dependencies of the target itself.
  test('a hidden insertion point shows as the stages it still has to add, and goes away once they are there', async () => {
    const preview = (dependsOn: string[], plannedIn: Record<string, string>, revision: number) => okResponse({
      stage: { id: 'lint', command: 'claude', prompt: 'lint it', depends_on: dependsOn, planned_in: plannedIn, extra_deps: { deploy: ['lint'] } },
      graph_revision: revision,
    })
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValue(preview(['tasks'], { tasks: 'plan/stages.json' }, 4))
    renderDialog()
    fireEvent.click(screen.getByRole('radio', { name: /insert before an existing stage/i }))
    fireEvent.change(screen.getByLabelText(/target stage/i), { target: { value: 'deploy' } })
    fillCommonFields('lint', 'claude', 'lint it')

    const deps = (side: string) => [...document.querySelectorAll(`[data-side="${side}"] li`)].map((li) => li.textContent)
    await waitFor(() => expect(deps('before')).toEqual(['stages planned in plan/stages.json']))
    expect(deps('after')).toEqual(['stages planned in plan/stages.json', 'lint'])

    fetchSpy.mockResolvedValue(preview(['tasks', 'first', 'second'], { tasks: '' }, 5))
    fireEvent.change(screen.getByLabelText(/^prompt$/i), { target: { value: 'lint it well' } })
    await waitFor(() => expect(deps('before')).toEqual(['first', 'second']))
    expect(deps('after')).toEqual(['first', 'second', 'lint'])

    fireEvent.click(screen.getByRole('button', { name: 'Add stage' }))
    await waitFor(() => expect(fetchSpy.mock.calls.at(-1)?.[0]).toBe('/api/run/graph/commit'))
    const commit = JSON.parse(String(fetchSpy.mock.calls.at(-1)?.[1]?.body))
    expect(commit).toMatchObject({ kind: 'insert_before', target_id: 'deploy', expected_revision: 5 })
    expect(commit).not.toHaveProperty('depends_on')
  })

  test('a target without dependencies has an empty list', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(okResponse({
      stage: { id: 'lint', command: 'claude', prompt: 'lint it', depends_on: null, extra_deps: { build: ['lint'] } }, graph_revision: 4,
    }))
    renderDialog()
    fireEvent.click(screen.getByRole('radio', { name: /insert before an existing stage/i }))
    fireEvent.change(screen.getByLabelText(/target stage/i), { target: { value: 'build' } })
    fillCommonFields('lint', 'claude', 'lint it')
    expect(await screen.findByText('nothing')).toBeInTheDocument()
  })

  test('the preview names the executor readably while the request keeps the raw command', async () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      okResponse({
        stage: { id: 'review', command: 'codex-as-claude', command_name: 'Codex Reviewer', prompt: 'review it', depends_on: ['build'] },
        graph_revision: 4,
      }),
    )
    renderDialog()
    fillCommonFields('review', 'codex-as-claude', 'review it')

    expect(await screen.findByText('Codex Reviewer')).toHaveAttribute('title', 'Codex Reviewer\nCommand: codex-as-claude')
    const [, init] = fetchSpy.mock.calls[0]!
    expect(JSON.parse(String((init as RequestInit).body))).toMatchObject({ command: 'codex-as-claude' })
    // The input still holds what the user typed.
    expect(screen.getByLabelText(/^command$/i)).toHaveValue('codex-as-claude')
  })

  // TestDialog_ShowsWhatNewStageWillWaitFor — appending to the end must name the actual dependency ids the
  // new stage will wait for, with any warning (e.g. a failed dependency) visibly flagged, not buried in prose.
  test('TestDialog_ShowsWhatNewStageWillWaitFor', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      okResponse({
        stage: {
          id: 'notify',
          command: 'claude',
          prompt: 'notify the team',
          depends_on: ['review', 'docs'],
          warnings: ['dependency "review" is currently failed'],
        },
        graph_revision: 4,
      }),
    )
    renderDialog()

    fillCommonFields('notify', 'claude', 'notify the team')

    await screen.findByText('review')
    expect(screen.getByText('docs')).toBeInTheDocument()
    expect(screen.getByRole('alert')).toHaveTextContent(/review.*currently failed/i)
  })

  // TestDialog_DisabledWhenCapabilityOff — when the server reports capabilities.add_stage === false, the
  // dialog must not let the user submit anything, and must never even attempt a preview round trip.
  test('TestDialog_DisabledWhenCapabilityOff', () => {
    const fetchSpy = vi.spyOn(globalThis, 'fetch')
    renderDialog({ capabilityEnabled: false })

    expect(screen.getByRole('button', { name: /add stage/i })).toBeDisabled()
    expect(screen.getByLabelText(/^stage id$/i)).toBeDisabled()
    expect(screen.getByText(/does not support adding stages/i)).toBeInTheDocument()
    expect(fetchSpy).not.toHaveBeenCalled()
  })

  // TestDialog_StaleRevisionShowsFreshPreview — a stale_revision rejection must trigger an automatic re-fetch
  // of a fresh preview instead of leaving the user staring at a dead error.
  test('TestDialog_StaleRevisionShowsFreshPreview', async () => {
    let call = 0
    vi.spyOn(globalThis, 'fetch').mockImplementation(async () => {
      call += 1
      if (call === 1) return errResponse(409, 'stale_revision')
      return okResponse({
        stage: { id: 'notify', command: 'claude', prompt: 'notify the team', depends_on: ['docs'] },
        graph_revision: 9,
      })
    })
    renderDialog()

    fillCommonFields('notify', 'claude', 'notify the team')

    await screen.findByText('docs')
    expect(call).toBe(2)
    expect(screen.queryByText(/preview failed/i)).not.toBeInTheDocument()
  })

  // TestDialog_ThemesAndKeyboard — shares the same theme-agnostic modal-overlay/modal-content classes and
  // focus-trap mechanics as AttachAssistantDialog: initial focus lands inside the dialog, Escape cancels.
  test('TestDialog_ThemesAndKeyboard', () => {
    const { onCancel } = renderDialog()

    const dialog = screen.getByRole('dialog')
    expect(dialog.querySelector('.modal-content.add-stage-dialog')).not.toBeNull()
    expect(dialog.contains(document.activeElement)).toBe(true)

    fireEvent.keyDown(document, { key: 'Escape' })
    expect(onCancel).toHaveBeenCalledTimes(1)
  })
})
