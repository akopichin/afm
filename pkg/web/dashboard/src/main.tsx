import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { App } from './app'

// StrictMode дважды монтирует эффекты в dev: хуки обязаны переносить это через флаг отмены.
const rootElement = document.getElementById('root')

if (rootElement === null) {
  throw new Error('root element #root not found in index.html')
}

createRoot(rootElement).render(
  <StrictMode>
    <App />
  </StrictMode>,
)
