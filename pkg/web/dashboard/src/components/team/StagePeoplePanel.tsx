import { useContext, useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type ReactElement } from 'react'
import type { AssistantTask } from '../../types/assistant-task'
import type { Stage } from '../../types'
import type { AssistantProfile } from '../../types/assistant-profile'
import type { MeshParticipant } from '../../api/mesh-client'
import { RunTeamList, teamStagesOf } from './RunTeamList'
import { AddRunAgentDialog } from './AddRunAgentDialog'
import { visibleFocusables, trapTab, DialogOpenContext } from '../../lib/focus-trap'
import { usePanelResize } from '../layout/use-panel-resize'

export const STAGE_PEOPLE_ID = 'stage-people'
// Keep in sync with the media query in skins/base/mesh.css.
export const STAGE_PEOPLE_DRAWER_QUERY = '(max-width: 1180px)'

function peopleToggle(): HTMLElement | null {
  return document.querySelector<HTMLElement>('.stage-people-toggle')
}

export type StagePeoplePanelProps = {
  stageId: string
  helperTasks?: readonly AssistantTask[]
  // App's roster poll plus run agents added here and not polled yet (the composer resolves picks against it).
  participants: MeshParticipant[]
  stages: Stage[]
  profiles: AssistantProfile[]
  open: boolean
  // The same flag resolved `open`, so they never disagree while the viewport crosses the breakpoint.
  drawer: boolean
  onClose: () => void
  onPick?: (participant: MeshParticipant) => void
  // So the owner shows it before the next poll.
  onAgentAdded: (participant: MeshParticipant) => void
  onAttachHelper?: (stageId: string) => void
}

// Only the drawer closes itself after an action.
export function StagePeoplePanel({ stageId, participants, stages, profiles, open, drawer, onClose, onPick, onAgentAdded, onAttachHelper, helperTasks }: StagePeoplePanelProps): ReactElement {
  const [search, setSearch] = useState('')
  const [addOpen, setAddOpen] = useState(false)
  const drawerRef = useRef<HTMLDivElement | null>(null)
  const openerRef = useRef<HTMLElement | null>(null)
  const resize = usePanelResize({
    storageKey: 'afm.peopleWidth', defaultWidth: 280, container: 'parent', direction: -1,
    drawerQuery: STAGE_PEOPLE_DRAWER_QUERY, drawer, toggleSelector: '.stage-people-toggle',
  })

  const reportOpen = useContext(DialogOpenContext)
  useLayoutEffect(() => {
    if (!open || !resize.isDrawer) return
    reportOpen(true)
    return () => reportOpen(false)
  }, [open, resize.isDrawer, reportOpen])

  useLayoutEffect(() => {
    const layout = resize.targetRef.current?.parentElement
    layout?.style.setProperty('--people-width', `${resize.effectiveWidth}px`)
    return () => { layout?.style.removeProperty('--people-width') }
  }, [resize.effectiveWidth, resize.targetRef])

  useEffect(() => {
    const drawer = drawerRef.current
    if (!resize.isDrawer) openerRef.current = null
    if (!open || !resize.isDrawer || drawer === null) return
    const opener = document.activeElement
    openerRef.current = opener instanceof HTMLElement && opener !== document.body ? opener : null
    visibleFocusables(drawer)[0]?.focus()
  }, [open, resize.isDrawer])

  // Return focus to the opener unless it moved on. A resize between layouts or an unmount never moves focus.
  const layout = resize.isDrawer ? 'drawer' : 'wide'
  const shown = open ? layout : null
  const previouslyShown = useRef(shown)
  useEffect(() => {
    const wasShown = previouslyShown.current
    previouslyShown.current = shown
    if (wasShown !== layout || shown !== null) return
    const active = document.activeElement
    if (active === null || active === document.body || drawerRef.current?.contains(active)) {
      const returnTo = openerRef.current ?? peopleToggle()
      returnTo?.focus()
    }
    openerRef.current = null
  }, [shown, layout])

  // Focus People first, so the dialog's Cancel/Escape do not return into the hidden drawer.
  function closeDrawerForDialog(): void {
    if (!resize.isDrawer) return
    peopleToggle()?.focus()
    onClose()
  }

  function handleTab(e: ReactKeyboardEvent<HTMLDivElement>): void {
    if (open && resize.isDrawer && drawerRef.current !== null) trapTab(e, drawerRef.current)
  }

  useEffect(() => {
    if (!open || !resize.isDrawer) return
    function onKeyDown(e: KeyboardEvent): void {
      if (e.key === 'Escape') onClose()
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [open, resize.isDrawer, onClose])

  return (
    <>
      {/* Not its own landmark: the roster inside is the "People" navigation. */}
      <div id={STAGE_PEOPLE_ID} ref={(node) => { drawerRef.current = node; resize.targetRef.current = node }} className={`stage-people${open ? ' open' : ''}`} onKeyDown={handleTab} tabIndex={-1} role={open && resize.isDrawer ? 'dialog' : undefined} aria-label={open && resize.isDrawer ? 'Stage people' : undefined} aria-modal={open && resize.isDrawer ? true : undefined}>
        <div
          ref={resize.handleRef}
          className="panel-resizer stage-people-resizer"
          role="separator"
          aria-orientation="vertical"
          aria-label="Resize people panel"
          aria-valuemin={200}
          aria-valuemax={resize.maxWidth}
          aria-valuenow={resize.effectiveWidth}
          aria-hidden={resize.isDrawer ? true : undefined}
          tabIndex={resize.isDrawer ? -1 : 0}
          onMouseDown={resize.onMouseDown}
          onKeyDown={resize.onKeyDown}
          onDoubleClick={resize.onDoubleClick}
        ><span className="panel-resizer-grip" aria-hidden="true" /></div>
        <RunTeamList
          id={`${STAGE_PEOPLE_ID}-roster`}
          drawer={false}
          focusStageId={stageId}
          helperTasks={helperTasks}
          search={search}
          onSearchChange={setSearch}
          onClose={onClose}
          participants={participants}
          stages={teamStagesOf(stages)}
          onPick={
            onPick === undefined
              ? undefined
              : (p) => {
                  onPick(p)
                  if (resize.isDrawer) onClose()
                }
          }
          pickHint={onPick === undefined ? 'You can write to them here while the run is going.' : undefined}
          onAddRunAgent={() => {
            closeDrawerForDialog()
            setAddOpen(true)
          }}
          onAttachHelper={
            onAttachHelper === undefined
              ? undefined
              : () => {
                  closeDrawerForDialog()
                  onAttachHelper(stageId)
                }
          }
        />
      </div>
      {open && resize.isDrawer && <button type="button" className="stage-people-scrim" aria-label="Close people" onClick={onClose} />}
      {addOpen && (
        <AddRunAgentDialog
          profiles={profiles}
          originStage={stageId}
          onAttached={(_, participant) => {
            setAddOpen(false)
            onAgentAdded(participant)
          }}
          onCancel={() => setAddOpen(false)}
        />
      )}
    </>
  )
}
