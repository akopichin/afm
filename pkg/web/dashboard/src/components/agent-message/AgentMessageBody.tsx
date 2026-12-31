import { useState, type ReactElement } from 'react'
import { MarkdownRenderer } from '../plan-panel'
import { parseAgentResultBody, verdictLabel } from '../../lib/agent-result'
import { renderPlainMarkdownCached } from '../plan-panel/markdown'
import { highlightMentions } from './render-mentions'

type AgentMessageBodyProps = {
  body: string
  // Only an agent's body is read as a result object; a human's pasted JSON is shown as written.
  fromAgent: boolean
  markdown?: boolean
  // afm posted this as the agent's turn result; it woke nobody.
  autoResult?: boolean
  mentionHandles?: readonly string[]
  // Controlled by the caller so it survives row unmounting in the virtualized feed.
  raw?: { open: boolean; onToggle: (open: boolean) => void }
}

export const TURN_RESULT_TOOLTIP = "afm posted the agent's turn result as a reply; it does not wake the recipient"


// The one renderer of mesh/discussion message text for Team and the stage feed.
export function AgentMessageBody({ body, fromAgent, markdown = false, autoResult = false, mentionHandles, raw }: AgentMessageBodyProps): ReactElement {
  const [ownRawOpen, setOwnRawOpen] = useState(false)
  const rawOpen = raw?.open ?? ownRawOpen
  const toggleRaw = raw?.onToggle ?? setOwnRawOpen
  const result = fromAgent ? parseAgentResultBody(body) : null
  const text = result?.summary ?? body
  return (
    <>
      {autoResult && (
        <span className="agent-turn-result-tag" title={TURN_RESULT_TOOLTIP}>
          turn result
        </span>
      )}
      {result?.verdict !== undefined && (
        <span className="agent-result-verdict" data-verdict={result.verdict}>
          {verdictLabel(result.verdict)}
        </span>
      )}
      {markdown ? mentionHandles !== undefined ? (
        <div className="md" dangerouslySetInnerHTML={{ __html: highlightMentions(renderPlainMarkdownCached(text), mentionHandles) }} />
      ) : <MarkdownRenderer source={text} /> : text}
      {result !== null && (
        <details className="agent-result-raw" open={rawOpen} onToggle={(event) => { if (event.currentTarget.open !== rawOpen) toggleRaw(event.currentTarget.open) }}>
          <summary>Raw</summary>
          {rawOpen && <pre>{body}</pre>}
        </details>
      )}
    </>
  )
}
