import { useState, type ReactElement } from 'react'
import { render, screen, fireEvent } from '@testing-library/react'
import { describe, it, expect, vi } from 'vitest'
import { SideAgentComposer, type SideAgentComposerProps } from './SideAgentComposer'
import type { AssistantProfile } from '../../types/assistant-profile'

const PROFILES: AssistantProfile[] = [
  { id: 'frontendDeveloper', title: 'Frontend reviewer', command: 'claude', available: true, unavailableReason: '' },
  { id: 'qaEngineer', title: 'QA engineer', command: 'claude', available: true, unavailableReason: '' },
]

// A real draft round trip: replaceRange reads the `draft` prop as its base, a static prop would drift.
function ControlledComposer(props: Omit<SideAgentComposerProps, 'draft' | 'onDraftChange'> & { initialDraft?: string }): ReactElement {
  const [draft, setDraft] = useState(props.initialDraft ?? '')
  return <SideAgentComposer {...props} draft={draft} onDraftChange={setDraft} />
}

describe('SideAgentComposer', () => {
  it('uses one composer card for the fixed recipient, textarea and labelled Send toolbar', () => {
    render(<ControlledComposer onSend={vi.fn()} running={false} assistantProfiles={PROFILES} />)
    const card = document.querySelector('.chat-composer-card')
    expect(card).toContainElement(screen.getByRole('group', { name: 'Recipients' }))
    expect(card).toContainElement(screen.getByRole('combobox'))
    expect(card).toContainElement(screen.getByRole('button', { name: 'Send' }))
    expect(screen.getByRole('button', { name: 'Send' })).toHaveTextContent('Send')
    fireEvent.click(screen.getByRole('button', { name: 'Mention a role' }))
    expect(screen.getByRole('listbox', { name: 'Mention a role' })).toBeInTheDocument()
    fireEvent.keyDown(screen.getByRole('combobox'), { key: 'Enter' })
    expect(screen.getByRole('combobox')).toHaveValue('@frontendDeveloper ')
  })

  it('sends on Enter when non-empty and idle', () => {
    const onSend = vi.fn()
    render(<SideAgentComposer draft="hello" onDraftChange={vi.fn()} onSend={onSend} onStop={vi.fn()} running={false} />)
    const ta = screen.getByRole('combobox')
    fireEvent.keyDown(ta, { key: 'Enter' })
    expect(onSend).toHaveBeenCalledTimes(1)
  })

  it('Shift+Enter does not send or prevent the newline', () => {
    const onSend = vi.fn()
    render(<SideAgentComposer draft="hello" onDraftChange={vi.fn()} onSend={onSend} onStop={vi.fn()} running={false} />)
    expect(fireEvent.keyDown(screen.getByRole('combobox'), { key: 'Enter', shiftKey: true })).toBe(true)
    expect(onSend).not.toHaveBeenCalled()
  })

  it('does not send whitespace-only drafts', () => {
    const onSend = vi.fn()
    render(<SideAgentComposer draft="   " onDraftChange={vi.fn()} onSend={onSend} onStop={vi.fn()} running={false} />)
    expect(screen.getByRole('button', { name: 'Send' })).toBeDisabled()
    fireEvent.keyDown(screen.getByRole('combobox'), { key: 'Enter', metaKey: true })
    expect(onSend).not.toHaveBeenCalled()
  })

  it('while running: textarea editable, Send enabled and queues, Stop shown', () => {
    const onStop = vi.fn()
    const onSend = vi.fn()
    render(<SideAgentComposer draft="next" onDraftChange={vi.fn()} onSend={onSend} onStop={onStop} running />)
    expect(screen.getByRole('combobox')).not.toBeDisabled()
    expect(screen.getByRole('button', { name: 'Send' })).toBeEnabled()
    expect(screen.getByText(/new messages wait in the queue/)).toBeTruthy()
    fireEvent.keyDown(screen.getByRole('combobox'), { key: 'Enter', metaKey: true })
    expect(onSend).toHaveBeenCalledTimes(1)
    fireEvent.click(screen.getByRole('button', { name: 'Stop' }))
    expect(onStop).toHaveBeenCalledTimes(1)
  })

  it('while the server is accepting a message: Send is disabled, the draft stays editable', () => {
    const onSend = vi.fn()
    render(<SideAgentComposer draft="next" onDraftChange={vi.fn()} onSend={onSend} running={false} submitting />)
    expect(screen.getByRole('combobox')).not.toBeDisabled()
    expect(screen.getByRole('button', { name: 'Send' })).toBeDisabled()
    fireEvent.keyDown(screen.getByRole('combobox'), { key: 'Enter', metaKey: true })
    expect(onSend).not.toHaveBeenCalled()
  })

  it('no Stop button when idle', () => {
    render(<SideAgentComposer draft="" onDraftChange={vi.fn()} onSend={vi.fn()} onStop={vi.fn()} running={false} />)
    expect(screen.queryByRole('button', { name: 'Stop' })).toBeNull()
  })

  it('no quote chip when quote is null/omitted', () => {
    render(<SideAgentComposer draft="" onDraftChange={vi.fn()} onSend={vi.fn()} onStop={vi.fn()} running={false} />)
    expect(document.querySelector('.side-agent-quote-chip')).toBeNull()
  })

  it('shows the quote chip with label and verbatim body when quote is set', () => {
    const quote = '## Review notes\n- Line 1; original: "foo": bar'
    render(
      <SideAgentComposer draft="" onDraftChange={vi.fn()} onSend={vi.fn()} onStop={vi.fn()} running={false} quote={quote} />,
    )
    const chip = document.querySelector('.side-agent-quote-chip')
    expect(chip).toBeInTheDocument()
    expect(screen.getByText('↩ File comments')).toBeInTheDocument()
    // The "> " quoting happens later, at send time.
    const body = document.querySelector('.side-agent-quote-chip-body')
    expect(body?.textContent).toBe(quote)
    expect(body?.textContent?.startsWith('>')).toBe(false)
  })

  it('quote does not gate sendability: Send still needs a non-empty draft', () => {
    const { rerender } = render(
      <SideAgentComposer draft="" onDraftChange={vi.fn()} onSend={vi.fn()} onStop={vi.fn()} running={false} quote="Q" />,
    )
    expect(screen.getByRole('button', { name: 'Send' })).toBeDisabled()
    rerender(
      <SideAgentComposer draft="hi" onDraftChange={vi.fn()} onSend={vi.fn()} onStop={vi.fn()} running={false} quote="Q" />,
    )
    expect(screen.getByRole('button', { name: 'Send' })).not.toBeDisabled()
  })

  it('opens the mention menu on @ and filters as the query narrows', () => {
    render(<ControlledComposer onSend={vi.fn()} onStop={vi.fn()} running={false} assistantProfiles={PROFILES} />)
    const ta = screen.getByRole('combobox')
    fireEvent.change(ta, { target: { value: '@', selectionStart: 1 } })
    expect(screen.getByRole('listbox')).toBeInTheDocument()
    expect(screen.getAllByRole('option')).toHaveLength(2)

    fireEvent.change(ta, { target: { value: '@fro', selectionStart: 4 } })
    expect(screen.getAllByRole('option')).toHaveLength(1)
    expect(screen.getByText('@frontendDeveloper')).toBeInTheDocument()
  })

  it('Enter inside the mention list selects the profile and does not send', () => {
    const onSend = vi.fn()
    render(<ControlledComposer onSend={onSend} onStop={vi.fn()} running={false} assistantProfiles={PROFILES} />)
    const ta = screen.getByRole('combobox') as HTMLTextAreaElement
    fireEvent.change(ta, { target: { value: '@fro', selectionStart: 4 } })
    fireEvent.keyDown(ta, { key: 'Enter' })
    expect(onSend).not.toHaveBeenCalled()
    expect(ta.value).toBe('@frontendDeveloper ')
  })

  it('Cmd/Ctrl+Enter still sends once there is no open mention list', () => {
    const onSend = vi.fn()
    render(<ControlledComposer initialDraft="hello" onSend={onSend} onStop={vi.fn()} running={false} assistantProfiles={PROFILES} />)
    fireEvent.keyDown(screen.getByRole('combobox'), { key: 'Enter', metaKey: true })
    expect(onSend).toHaveBeenCalledTimes(1)
  })

  it.each([{ shiftKey: true }, { isComposing: true }, { keyCode: 229 }, { repeat: true }])(
    'does not select a mention or send on modified Enter: %j', (keys) => {
      const onSend = vi.fn()
      render(<ControlledComposer onSend={onSend} running={false} assistantProfiles={PROFILES} />)
      const ta = screen.getByRole('combobox')
      fireEvent.change(ta, { target: { value: '@fro', selectionStart: 4 } })
      expect(fireEvent.keyDown(ta, { key: 'Enter', ...keys })).toBe(!('repeat' in keys))
      expect(ta).toHaveValue('@fro')
      expect(screen.getByRole('listbox')).toBeInTheDocument()
      expect(onSend).not.toHaveBeenCalled()
    },
  )

  it('first Escape closes the mention list without reaching a parent handler, second Escape propagates', () => {
    const parentEscape = vi.fn()
    render(
      <div onKeyDown={(e) => { if (e.key === 'Escape') parentEscape() }}>
        <ControlledComposer onSend={vi.fn()} onStop={vi.fn()} running={false} assistantProfiles={PROFILES} />
      </div>,
    )
    const ta = screen.getByRole('combobox')
    fireEvent.change(ta, { target: { value: '@fro', selectionStart: 4 } })
    expect(screen.getByRole('listbox')).toBeInTheDocument()

    fireEvent.keyDown(ta, { key: 'Escape' })
    expect(parentEscape).not.toHaveBeenCalled()
    expect(screen.queryByRole('listbox')).toBeNull()

    fireEvent.keyDown(ta, { key: 'Escape' })
    expect(parentEscape).toHaveBeenCalledTimes(1)
  })

  it('does not open the mention menu for an email-like @ (no preceding whitespace)', () => {
    render(<ControlledComposer onSend={vi.fn()} onStop={vi.fn()} running={false} assistantProfiles={PROFILES} />)
    const ta = screen.getByRole('combobox')
    fireEvent.change(ta, { target: { value: 'contact user@example.com', selectionStart: 25 } })
    expect(screen.queryByRole('listbox')).toBeNull()
  })

  it('inserting a mention mid-text preserves surrounding text and places the caret after it', () => {
    render(<ControlledComposer onSend={vi.fn()} onStop={vi.fn()} running={false} assistantProfiles={PROFILES} />)
    const ta = screen.getByRole('combobox') as HTMLTextAreaElement
    fireEvent.change(ta, { target: { value: 'ask @fro please', selectionStart: 8 } })
    fireEvent.keyDown(ta, { key: 'Enter' })
    expect(ta.value).toBe('ask @frontendDeveloper  please')
  })

  it('supports multiple mentions in one message', () => {
    render(<ControlledComposer onSend={vi.fn()} onStop={vi.fn()} running={false} assistantProfiles={PROFILES} />)
    const ta = screen.getByRole('combobox') as HTMLTextAreaElement

    fireEvent.change(ta, { target: { value: '@fro', selectionStart: 4 } })
    fireEvent.keyDown(ta, { key: 'Enter' })
    expect(ta.value).toBe('@frontendDeveloper ')

    const withSecond = '@frontendDeveloper and @qa'
    fireEvent.change(ta, { target: { value: withSecond, selectionStart: withSecond.length } })
    fireEvent.keyDown(ta, { key: 'Enter' })
    expect(ta.value).toBe('@frontendDeveloper and @qaEngineer ')
  })

  it('hides the mention menu entirely when no assistant profiles are available (capability off)', () => {
    render(<ControlledComposer onSend={vi.fn()} onStop={vi.fn()} running={false} />)
    const ta = screen.getByRole('combobox')
    fireEvent.change(ta, { target: { value: '@fro', selectionStart: 4 } })
    expect(screen.queryByRole('listbox')).toBeNull()
  })
})
