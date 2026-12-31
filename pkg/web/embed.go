package web

import (
	"embed"
	"io/fs"
)

// Явный список assets исключает исходники и node_modules из бинарника.
//
//go:embed dashboard/index.html dashboard/favicon.svg dashboard/quarium-logo.png dashboard/skins dashboard/assets dashboard/side-agent.css dashboard/chat-composer.css
var embedded embed.FS

// FS отдаёт файлы по их веб-путям, без префикса dashboard/.
var FS, _ = fs.Sub(embedded, "dashboard")
