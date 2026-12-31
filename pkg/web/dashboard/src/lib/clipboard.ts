// Clipboard API нет в небезопасном контексте (LAN-адрес): результат нужен, чтобы увидеть неудачу до удаления оригинала.
export async function copyToClipboard(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard === undefined) return false
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    return false
  }
}
