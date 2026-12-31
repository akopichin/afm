import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactElement, type ReactNode } from 'react'
import { getReference, type TreeEntry } from '../../api/files-client'
import { copyToClipboard } from '../../lib/clipboard'
import { EMPTY_BROWSER_VIEW, FileBrowserModal, type BrowserView, type SelectedFile } from './FileBrowserModal'

type FileBrowserMode = 'browse' | 'picker'

type FileBrowserContextValue = {
  openBrowser: () => void
  pickFiles: (onInsert: (references: string[]) => void) => void
  // capabilities.file_browser с бэкенда; false запрещает и открытие модалки.
  enabled: boolean
}

const FileBrowserContext = createContext<FileBrowserContextValue | null>(null)

export function useFileBrowser(): FileBrowserContextValue {
  const ctx = useContext(FileBrowserContext)
  if (ctx === null) throw new Error('useFileBrowser must be used within a FileBrowserProvider')
  return ctx
}

// Только флаг enabled, чтобы решить до монтирования тех, кто зовёт useFileBrowser.
export function useFileBrowserEnabled(): boolean {
  const ctx = useContext(FileBrowserContext)
  return ctx?.enabled ?? false
}

export function useFileBrowserOptional(): FileBrowserContextValue | null {
  return useContext(FileBrowserContext)
}

type FileBrowserProviderProps = {
  children: ReactNode
  // Новый flowName/startedAt сбрасывает selection и закрывает модалку.
  flowName: string
  startedAt: string
  enabled?: boolean
  // Для App: подавить auto-attention за оверлеем.
  onOpenChange?: (open: boolean) => void
  attentionShortcut?: { label: string; onActivate: () => void } | null
}

// JSON.stringify: пара root/path без коллизий разделителей.
function selectionKey(root: string, path: string): string {
  return JSON.stringify([root, path])
}

// Selection и режим переживают закрытие: модалка при нём размонтируется.
export function FileBrowserProvider({ children, flowName, startedAt, enabled = true, onOpenChange, attentionShortcut = null }: FileBrowserProviderProps): ReactElement {
  const [open, setOpen] = useState(false)
  const [mode, setMode] = useState<FileBrowserMode>('browse')
  const [selection, setSelection] = useState<Map<string, SelectedFile>>(new Map())
  const [selectionError, setSelectionError] = useState<string | null>(null)
  const onInsertRef = useRef<((references: string[]) => void) | null>(null)
  const viewRef = useRef<BrowserView>(EMPTY_BROWSER_VIEW)

  // Эпоха selection: счётчик, а не boolean, эпох за жизнь провайдера много.
  const generationRef = useRef(0)
  const pendingRef = useRef<Set<string>>(new Set())

  const openerRef = useRef<HTMLElement | null>(null)
  function captureOpener(): void {
    openerRef.current = document.activeElement instanceof HTMLElement ? document.activeElement : null
  }
  function restoreOpener(): void {
    const el = openerRef.current
    openerRef.current = null
    // Кнопки может уже не быть (сменился прогон).
    if (el !== null && el.isConnected) el.focus()
  }

  function bumpGeneration(): void {
    generationRef.current += 1
    pendingRef.current.clear()
  }

  useEffect(() => {
    bumpGeneration()
    setOpen(false)
    setSelection(new Map())
    setSelectionError(null)
    onInsertRef.current = null
    viewRef.current = EMPTY_BROWSER_VIEW
    restoreOpener()
  }, [flowName, startedAt])

  // Через ref: смена callback не должна перезапускать эффект.
  const onOpenChangeRef = useRef(onOpenChange)
  onOpenChangeRef.current = onOpenChange
  useEffect(() => {
    onOpenChangeRef.current?.(open)
  }, [open])

  const openBrowser = useCallback(() => {
    if (!enabled) return
    captureOpener()
    setMode('browse')
    onInsertRef.current = null
    setOpen(true)
  }, [enabled])

  const pickFiles = useCallback(
    (onInsert: (references: string[]) => void) => {
      if (!enabled) return
      captureOpener()
      setMode('picker')
      onInsertRef.current = onInsert
      setOpen(true)
    },
    [enabled],
  )

  const close = useCallback(() => {
    // Иначе следующий pickFiles унаследует неразрешённый getReference отменённой сессии.
    if (mode === 'picker') bumpGeneration()
    setOpen(false)
    restoreOpener()
  }, [mode])

  const toggleSelect = useCallback(
    (root: string, entry: TreeEntry) => {
      const key = selectionKey(root, entry.path)
      if (selection.has(key)) {
        setSelection((prev) => {
          const next = new Map(prev)
          next.delete(key)
          return next
        })
        return
      }
      // Двойной клик не должен плодить два запроса.
      if (pendingRef.current.has(key)) return
      pendingRef.current.add(key)
      setSelectionError(null)
      const generation = generationRef.current
      void getReference(root, entry.path)
        .then((ref) => {
          pendingRef.current.delete(key)
          if (generation !== generationRef.current) return
          setSelection((prev) => {
            const next = new Map(prev)
            next.set(key, { root, path: entry.path, displayPath: ref.displayPath || entry.path, reference: ref.reference })
            return next
          })
        })
        .catch((e: unknown) => {
          pendingRef.current.delete(key)
          if (generation !== generationRef.current) return
          setSelectionError(e instanceof Error ? e.message : 'failed to reference file')
        })
    },
    [selection],
  )

  const removeSelect = useCallback((root: string, path: string) => {
    setSelection((prev) => {
      const next = new Map(prev)
      next.delete(selectionKey(root, path))
      return next
    })
  }, [])

  function submit(): void {
    const references = Array.from(selection.values()).map((f) => f.reference)
    if (mode === 'picker') {
      bumpGeneration()
      onInsertRef.current?.(references)
      setSelection(new Map())
      setOpen(false)
      restoreOpener()
      return
    }
    void copyToClipboard(references.join('\n'))
  }

  return (
    <FileBrowserContext.Provider value={{ openBrowser, pickFiles, enabled }}>
      {children}
      {open && (
        <FileBrowserModal
          mode={mode}
          selection={Array.from(selection.values())}
          onToggleSelect={toggleSelect}
          onRemoveSelect={removeSelect}
          onClose={close}
          onSubmit={submit}
          initialView={viewRef.current}
          onViewChange={(view) => {
            viewRef.current = view
          }}
          attentionShortcut={attentionShortcut}
        />
      )}
      {selectionError !== null && (
        <div className="file-browser-toast" role="alert">
          {selectionError}
        </div>
      )}
    </FileBrowserContext.Provider>
  )
}
