import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, test, vi } from 'vitest'
import * as api from '../../api/run-client'
import type { Stage, StageQuota } from '../../types'
import { LimitResetButton } from './LimitResetButton'

function makeStage(overrides: Partial<Stage>): Stage {
  return {
    id: 's1', name: 'Stage', status: 'running', updatedAt: '',
    interactive: false, autonomous: false, autoApprove: false, hasDialog: false,
    showPlan: true, showDialog: false, isScript: false, pausedFrom: '', preNote: '', buttons: [], ...overrides,
  }
}

const quota: StageQuota = { provider: 'claude/balian-key', window: '', source: 'structured', until: '', resetAt: '', pauseReason: '' }

afterEach(() => vi.restoreAllMocks())

describe('LimitResetButton', () => {
  test.each([
    ['a stage that waits', makeStage({ status: 'awaiting_quota', quota })],
    ['a stage paused by the limit', makeStage({ status: 'paused', pausedFrom: 'awaiting_quota', quota: { ...quota, pauseReason: 'no_reset' } })],
  ])('%s: resets the limit of its provider', async (_name, stage) => {
    const reset = vi.spyOn(api, 'resetUsageLimit').mockResolvedValue(undefined)
    render(<LimitResetButton stage={stage} />)
    fireEvent.click(screen.getByRole('button', { name: 'Limit reset, continue' }))
    await waitFor(() => expect(reset.mock.calls).toEqual([['claude/balian-key']]))
  })

  test.each([
    ['running', makeStage({ status: 'running' })],
    ['paused by a person', makeStage({ status: 'paused', pausedFrom: 'awaiting_quota', quota })],
    ['waiting on an older server without quota', makeStage({ status: 'awaiting_quota' })],
  ])('%s: no button', (_name, stage) => {
    const { container } = render(<LimitResetButton stage={stage} />)
    expect(container).toBeEmptyDOMElement()
  })
})
