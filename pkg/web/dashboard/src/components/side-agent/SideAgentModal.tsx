import { useEffect, useRef, useState, type MouseEvent, type ReactElement } from 'react'
import { createPortal } from 'react-dom'
import { SideAgentHistory } from './SideAgentHistory'
import { SideAgentComposer } from './SideAgentComposer'
import { SideAgentQueue } from './SideAgentQueue'
import type { SideAgentApi } from '../../hooks/use-side-agent'
import type { AssistantProfile } from '../../types/assistant-profile'
import { trapTab } from '../../lib/focus-trap'
import { ExecutorBadge } from '../ExecutorBadge'

// 220ms с запасом, чтобы фолбэк не срезал анимацию закрытия.
const CLOSE_ANIM_MS = 220

type Phase = 'closed' | 'open' | 'closing'

export type SideAgentModalProps = {
  api: SideAgentApi
  // Кнопка в шапке сначала скрывает Side agent, затем открывает attention-воркспейс.
  attentionShortcut?: { label: string; onActivate: () => void } | null
  stages?: { id: string; title: string }[]
  assistantProfiles?: AssistantProfile[]
}

// Крестик только скрывает: агент продолжает работать на бэкенде.
export function SideAgentModal({ api, attentionShortcut = null, stages = [], assistantProfiles = [] }: SideAgentModalProps): ReactElement {
  const {
    isOpen, close, command, commandName, events, draft, setDraft, send, interrupt, requestState, activeSource, error, unavailable,
    quote, clearQuote, contextStageId, setContextStageId, queue, removal, removeQueued, submitting,
  } = api

  // closing отдельно: анимация доигрывается, но окно уже не интерактивно.
  const [phase, setPhase] = useState<Phase>('closed')
  const overlayRef = useRef<HTMLDivElement | null>(null)
  const modalRef = useRef<HTMLDivElement | null>(null)
  const openerRef = useRef<HTMLElement | null>(null)
  const downOnScrim = useRef(false)
  const closeTimer = useRef<ReturnType<typeof setTimeout> | null>(null)

  // Открытие прерывает идущее закрытие.
  useEffect(() => {
    if (closeTimer.current !== null) {
      clearTimeout(closeTimer.current)
      closeTimer.current = null
    }
    if (isOpen) {
      // Инициатора запоминаем до показа, чтобы вернуть ему фокус.
      if (phase === 'closed') openerRef.current = document.activeElement as HTMLElement | null
      setPhase('open')
      return
    }
    setPhase((prev) => {
      if (prev === 'closed') return 'closed'
      if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) return 'closed'
      closeTimer.current = setTimeout(() => {
        closeTimer.current = null
        setPhase('closed')
      }, CLOSE_ANIM_MS)
      return 'closing'
    })
  }, [isOpen]) // eslint-disable-line react-hooks/exhaustive-deps

  // inert снимается до фокуса: focus() внутри inert в браузере no-op (jsdom это не соблюдает).
  useEffect(() => {
    const el = overlayRef.current
    if (el !== null) el.inert = phase !== 'open'
    if (phase === 'open') {
      focusComposer()
    } else if (modalRef.current?.contains(document.activeElement) || document.activeElement === document.body) {
      openerRef.current?.focus()
    }
  }, [phase])

  useEffect(
    () => () => {
      if (closeTimer.current !== null) clearTimeout(closeTimer.current)
    },
    [],
  )

  function onScrimDown(e: MouseEvent): void {
    // Только если нажали и отпустили на scrim: выделение с отпусканием за окном не закрывает.
    downOnScrim.current = e.target === e.currentTarget
  }
  function onScrimUp(e: MouseEvent): void {
    if (downOnScrim.current && e.target === e.currentTarget) close()
    downOnScrim.current = false
  }

  function onKeyDown(e: React.KeyboardEvent): void {
    if (phase !== 'open' || e.nativeEvent.isComposing || e.keyCode === 229) return
    if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      close()
    } else if (modalRef.current !== null) {
      trapTab(e, modalRef.current)
    }
  }

  function focusComposer(): void {
    modalRef.current?.querySelector<HTMLTextAreaElement>('.side-agent-composer .chat-composer-input')?.focus()
  }

  const running = requestState === 'running'
  const statusText = running ? activeSource?.kind === 'mesh' ? `Replying to ${activeSource.sender}…` : 'Working…' : ''

  return createPortal(
    <div
      ref={overlayRef}
      className={`side-agent-overlay side-agent-${phase}`}
      hidden={phase === 'closed'}
      aria-hidden={phase !== 'open' ? true : undefined}
      onMouseDown={onScrimDown}
      onMouseUp={onScrimUp}
    >
      <div
        ref={modalRef}
        className="side-agent-modal"
        role="dialog"
        aria-modal="true"
        aria-labelledby="side-agent-title"
        onKeyDown={onKeyDown}
        onMouseDown={(e) => e.stopPropagation()}
      >
        <header className="side-agent-header">
          <div className="side-agent-title-wrap">
            <h2 id="side-agent-title" className="side-agent-title">Assistant</h2>
          </div>
          <div className="side-agent-header-actions">
            <span className="side-agent-status" aria-live="polite" title={statusText}>
              {statusText}
            </span>
            {attentionShortcut !== null && (
              <button
                type="button"
                className="side-agent-attention-shortcut"
                onClick={() => { close(); attentionShortcut.onActivate() }}
              >
                <span className="attn-dot" aria-hidden="true" />
                {attentionShortcut.label}
              </button>
            )}
            <button type="button" className="icon-btn side-agent-close" aria-label="Hide assistant" onClick={close}>
              ✕
            </button>
          </div>
        </header>

          <div className="side-agent-context-row">
            <span className="side-agent-context-label">{contextStageId !== '' || stages.length > 0 ? 'Context:' : 'Run-wide context'}</span>
            {stages.length > 0 ? (
              <select
                className="side-agent-context-select"
                aria-label="Conversation context stage"
                value={contextStageId}
                onChange={(e) => setContextStageId(e.target.value)}
              >
                <option value="">No stage</option>
                {stages.map((s) => (
                  <option key={s.id} value={s.id}>{s.title || s.id}</option>
                ))}
              </select>
            ) : (
              <span className="side-agent-context-value">{contextStageId}</span>
            )}
            <ExecutorBadge command={command} commandName={commandName} className="side-agent-command" />
          </div>

        {unavailable && (
          <div className="side-agent-banner side-agent-banner-warning" role="status">
            The conversation store is unavailable; new messages are paused.
          </div>
        )}
        {error !== null && (
          <div className="side-agent-banner side-agent-banner-error" role="alert">
            {error}
          </div>
        )}

        <div className="side-agent-body">
          <SideAgentHistory events={events} />
        </div>

        <SideAgentQueue queue={queue} removal={removal} stages={stages} onRemove={removeQueued} onFocusComposer={focusComposer} />

        <SideAgentComposer
          draft={draft}
          onDraftChange={setDraft}
          onSend={() => void send(draft)}
          onStop={activeSource?.kind === 'modal' ? interrupt : undefined}
          running={running}
          submitting={submitting}
          quote={quote}
          onCancelQuote={clearQuote}
          assistantProfiles={assistantProfiles}
        />
      </div>
    </div>,
    document.body,
  )
}
