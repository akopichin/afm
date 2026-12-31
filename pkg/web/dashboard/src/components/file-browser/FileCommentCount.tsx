import type { ReactElement } from 'react'

export function FileCommentCount({ count }: { count: number }): ReactElement | null {
  if (count === 0) return null
  return (
    <span className="file-comment-count" role="img" aria-label={`${count} ${count === 1 ? 'comment' : 'comments'}`}>
      ● {count}
    </span>
  )
}

// По границе пути: `foo` не захватывает `foobar/…`.
export function countInFolder(paths: readonly string[], dir: string): number {
  const prefix = `${dir}/`
  return paths.filter((path) => path.startsWith(prefix)).length
}

export const noComments = (): number => 0
