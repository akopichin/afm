import { copyFileSync } from 'node:fs'

// После сборки index.html остаётся собранным (его встраивает pkg/web), это возвращает dev-шаблон.
copyFileSync('index.dev.html', 'index.html')
