import { handleTextareaSubmit } from '../../lib/textarea-submit'
import { useCallback, useEffect, useRef, useState, type MutableRefObject, type ChangeEvent, type KeyboardEvent, type ReactElement, type ReactNode, type Ref, type TextareaHTMLAttributes } from 'react'
import { useAutoGrowTextarea } from '../../hooks/use-auto-grow-textarea'
import { useImagePaste, type ImagePasteDraft, type AttachmentActions } from '../../hooks/use-image-paste'
import { useCaretInsert } from '../../hooks/use-caret-insert'
import { useFileBrowserOptional } from '../file-browser'

type PasteableTextareaProps = {
  stageId: string
  value: string
  onChange: (value: string) => void
  placeholder?: string
  className?: string
  autoFocus?: boolean
  disabled?: boolean
  maxHeight?: number
  onKeyDown?: (event: KeyboardEvent<HTMLTextAreaElement>) => void
  // Нужны «pause on focus»: фокус ставит стадию на паузу, blur снимает.
  onFocus?: () => void
  onBlur?: () => void
  onSubmit?: () => void
  allowFileReferences?: boolean
  attachInline?: boolean
  toolbar?: ReactNode
  rows?: number
  attachmentDraft?: ImagePasteDraft
  attachmentActionsRef?: MutableRefObject<AttachmentActions | null>
  onAttachmentDraftChange?: (draft: ImagePasteDraft) => void
  textareaRef?: Ref<HTMLTextAreaElement>
  textareaProps?: Pick<TextareaHTMLAttributes<HTMLTextAreaElement>, 'aria-label' | 'aria-describedby' | 'aria-controls' | 'aria-expanded' | 'aria-activedescendant' | 'aria-autocomplete' | 'role'>
}

export function PasteableTextarea({
  stageId,
  value,
  onChange,
  placeholder,
  className,
  autoFocus,
  disabled,
  maxHeight = 400,
  onKeyDown,
  onFocus,
  onBlur,
  onSubmit,
  allowFileReferences = false,
  attachInline = false,
  toolbar,
  rows,
  attachmentDraft,
  attachmentActionsRef,
  onAttachmentDraftChange,
  textareaRef,
  textareaProps,
}: PasteableTextareaProps): ReactElement {
  const autoGrowRef = useAutoGrowTextarea(value, maxHeight)
  const { attachmentActions, nodeRef, attachments, onPaste, uploadFiles, retryAttachment, removeAttachment } = useImagePaste(stageId, value, onChange, attachmentDraft, onAttachmentDraftChange)
  if (attachmentActionsRef !== undefined) attachmentActionsRef.current = attachmentActions
  const imageInputRef = useRef<HTMLInputElement | null>(null)
  const { nodeRef: caretNodeRef, insertAtCaret } = useCaretInsert(value, onChange)
  // Загрузка изображения работает и в host-режиме, не только в Docker.
  const showAttachButton = allowFileReferences && disabled !== true

  const setRefs = useCallback(
    (node: HTMLTextAreaElement | null) => {
      if (typeof textareaRef === 'function') textareaRef(node)
      else if (textareaRef !== undefined && textareaRef !== null) (textareaRef as { current: HTMLTextAreaElement | null }).current = node
      nodeRef.current = node
      caretNodeRef.current = node
      autoGrowRef(node)
    },
    [textareaRef, autoGrowRef],
  )

  function handleChange(event: ChangeEvent<HTMLTextAreaElement>): void {
    onChange(event.target.value)
  }

  function handleKeyDown(event: KeyboardEvent<HTMLTextAreaElement>): void {
    if (onSubmit !== undefined && handleTextareaSubmit(event, onSubmit, !disabled)) return
    onKeyDown?.(event)
  }

  // Общий фрагмент гарантирует единственный <input type=file>.
  const attachControls = showAttachButton ? (
    <>
      <AttachMenu
        onInsertFileReference={insertAtCaret}
        onUploadImage={() => imageInputRef.current?.click()}
      />
      <input
        ref={imageInputRef}
        type="file"
        accept="image/*"
        multiple
        hidden
        onChange={(e) => {
          const files = Array.from(e.target.files ?? [])
          // Сброс value до await, иначе повторный выбор того же файла не вызовет onChange.
          e.target.value = ''
          if (files.length > 0) void uploadFiles(files)
        }}
      />
    </>
  ) : null

  const textarea = (
    <textarea
      {...textareaProps}
      ref={setRefs}
      className={className}
      value={value}
      placeholder={placeholder}
      autoFocus={autoFocus}
      disabled={disabled}
      rows={rows}
      onChange={handleChange}
      onPaste={onPaste}
      onKeyDown={handleKeyDown}
      onFocus={onFocus}
      onBlur={onBlur}
    />
  )

  const showStrip = attachments.length > 0 || (showAttachButton && !attachInline && toolbar === undefined)

  return (
    <div className="pasteable-textarea-wrap">
      {showStrip && (
        <div className="pasteable-attachments">
          {attachments.map((attachment) => {
            const reason = attachment.errorMsg ?? 'Upload failed'
            return (
              <div key={attachment.id} className="pasteable-attachment-item">
                <div className={`pasteable-attachment${attachment.uploading ? ' uploading' : ''}${attachment.failed ? ' failed' : ''}`}>
                  <img src={attachment.previewUrl} alt={attachment.failed ? `Failed upload: ${reason}` : 'Pasted screenshot'} />
                  {attachment.failed && (
                    <button
                      type="button"
                      className="pasteable-attachment-retry"
                      aria-label={`Retry upload (${reason})`}
                      onClick={() => retryAttachment(attachment.id)}
                    >
                      ↻
                    </button>
                  )}
                  <button
                    type="button"
                    className="pasteable-attachment-remove"
                    aria-label={attachment.failed ? 'Remove failed upload' : 'Remove pasted image'}
                    onClick={() => removeAttachment(attachment.id)}
                  >
                    ✕
                  </button>
                </div>
                {/* Причина видна текстом: на touch title не показывается. */}
                {attachment.failed && (
                  <span className="pasteable-attachment-reason" role="alert">{reason}</span>
                )}
              </div>
            )
          })}
          {!attachInline && toolbar === undefined && attachControls}
        </div>
      )}
      {toolbar !== undefined ? (
        <>
          {textarea}
          <div className="pasteable-toolbar">
            {attachControls}
            {toolbar}
          </div>
        </>
      ) : attachInline ? (
        <div className="pasteable-input-row">
          {attachControls}
          {textarea}
        </div>
      ) : (
        textarea
      )}
    </div>
  )
}

// Отдельный компонент: textarea остаётся пригодной без провайдера.
function AttachMenu({
  onInsertFileReference,
  onUploadImage,
}: {
  onInsertFileReference: (text: string) => void
  onUploadImage: () => void
}): ReactElement | null {
  // Не бросает вне провайдера: «Upload image…» доступен и без него.
  const fb = useFileBrowserOptional()
  const enabled = fb?.enabled ?? false
  const [open, setOpen] = useState(false)
  const wrapRef = useRef<HTMLDivElement | null>(null)
  const attachBtnRef = useRef<HTMLButtonElement | null>(null)

  // Picker-callback не должен вставлять ссылки после размонтирования редактора.
  const mountedRef = useRef(true)
  useEffect(
    () => () => {
      mountedRef.current = false
    },
    [],
  )

  useEffect(() => {
    if (!open) return
    const onDown = (e: MouseEvent): void => {
      if (wrapRef.current !== null && !wrapRef.current.contains(e.target as Node)) setOpen(false)
    }
    const onKey = (e: globalThis.KeyboardEvent): void => {
      if (e.key !== 'Escape') return
      // Поглощаем Escape, чтобы тем же нажатием не выйти из фокуса Feed.
      e.preventDefault()
      setOpen(false)
    }
    document.addEventListener('mousedown', onDown)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('mousedown', onDown)
      document.removeEventListener('keydown', onKey)
    }
  }, [open])

  function chooseProjectFile(): void {
    // Провайдер запоминает document.activeElement как opener.
    attachBtnRef.current?.focus()
    setOpen(false)
    fb?.pickFiles((refs) => {
      if (!mountedRef.current) {
        window.alert('Target comment is no longer available')
        return
      }
      onInsertFileReference(refs.join('\n'))
    })
  }

  function uploadImage(): void {
    setOpen(false)
    onUploadImage()
  }

  return (
    <div className="pasteable-attach" ref={wrapRef}>
      <button
        ref={attachBtnRef}
        type="button"
        className="pasteable-attach-btn"
        aria-haspopup="menu"
        aria-expanded={open}
        aria-label="Attach"
        onClick={() => setOpen((v) => !v)}
      >
        <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
          <path d="M21 11.5 12.5 20a5 5 0 0 1-7-7l8-8a3.2 3.2 0 0 1 4.5 4.5l-8 8a1.5 1.5 0 0 1-2-2l7.5-7.5" />
        </svg>
        <span className="pasteable-attach-label">Attach</span>
      </button>
      {open && (
        <ul className="pasteable-attach-menu" role="menu">
          {enabled && (
            <li role="none">
              <button type="button" role="menuitem" onClick={chooseProjectFile}>Choose project file…</button>
            </li>
          )}
          <li role="none">
            <button type="button" role="menuitem" onClick={uploadImage}>Upload image…</button>
          </li>
        </ul>
      )}
    </div>
  )
}
