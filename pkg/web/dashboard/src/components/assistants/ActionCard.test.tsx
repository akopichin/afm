import { render, screen } from '@testing-library/react'
import { describe, expect, test } from 'vitest'
import { ActionCard } from './ActionCard'

function renderCard(overrides: Partial<Parameters<typeof ActionCard>[0]> = {}): void {
  render(
    <ActionCard
      roleTitle="QA Engineer"
      stageTitle="Frontend"
      title="Look at this"
      instruction="Please review the mobile scenario"
      executor="Claude Code"
      executorTitle={"Claude Code\nCommand: claude"}
      maxDepth={3}
      remainingDepth={2}
      atDepthLimit={false}
      {...overrides}
    />,
  )
}

describe('ActionCard', () => {
  test('TestCard_RendersAllPolicyFields', () => {
    renderCard()
    expect(screen.getByText('QA Engineer')).toBeInTheDocument()
    expect(screen.getByText('Configured executor')).toBeInTheDocument()
    expect(screen.getByText('Claude Code')).toHaveAttribute('title', 'Claude Code\nCommand: claude')
    expect(screen.getByText('Frontend')).toBeInTheDocument()
    expect(screen.getByText('Look at this')).toBeInTheDocument()
    expect(screen.getByText('Please review the mobile scenario')).toBeInTheDocument()
    expect(screen.getByText(/advisory/i)).toBeInTheDocument()
    expect(screen.getByText(/one[- ]shot/i)).toBeInTheDocument()
    expect(screen.getByText(/3/)).toBeInTheDocument()
    expect(screen.getByText(/2/)).toBeInTheDocument()
    expect(screen.getByText(/won.t need a separate click/i)).toBeInTheDocument()
  })

  test('TestCard_DisabledAtDepthLimit', () => {
    renderCard({ maxDepth: 0, remainingDepth: -1, atDepthLimit: true })
    expect(screen.getByRole('alert')).toHaveTextContent(/delegation depth limit/i)
    expect(screen.queryByText(/won.t need a separate click/i)).not.toBeInTheDocument()
  })

  test('TestCard_RequiredMode', () => {
    renderCard({ mode: 'required' })
    expect(screen.getByText(/required/i)).toBeInTheDocument()
    expect(screen.queryByText(/advisory/i)).not.toBeInTheDocument()
  })

  // A caller with no maxDepth omits the depth row instead of showing 0/0.
  test('TestCard_NoDepthDataOmitsDepthRow', () => {
    renderCard({ maxDepth: undefined, remainingDepth: undefined, atDepthLimit: undefined })
    expect(screen.queryByText(/delegation depth/i)).not.toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.getByText(/won.t need a separate click/i)).toBeInTheDocument()
  })
})
