package web

import (
	"bytes"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/akopichin/afm/contracts/config"
)

// Активный skin_dir; среди значений EffectiveTheme его нет.
const themeCustom = "custom"

const skinIndexFile = "index.css"

// Порядок поиска важен: берётся первый найденный.
var skinFaviconCandidates = []string{"favicon.svg", "favicon.png"}

const skinTitleFile = "title.txt"

const (
	mimeSVG = "image/svg+xml"
	mimePNG = "image/png"
)

const defaultFaviconHref = "./favicon.svg"

const customSkinRoute = "/skins/custom/"

const dashboardCSP = "default-src 'self'; " +
	"img-src 'self' data: blob:; " +
	"style-src 'self' 'unsafe-inline'; " +
	"script-src 'self' 'sha256-lZhgtiuhrcX+JCIbk+3Pi4xUGHjw107eJYKPorMPpdQ='; " +
	"connect-src 'self' ws: wss:; " +
	"font-src 'self' data:; " +
	"base-uri 'self'; object-src 'none'; frame-ancestors 'none'"

// Theme — встроенный скин, SkinDir — каталог своего скина.
type HandlerConfig struct {
	Theme   string
	SkinDir string
}

type handler struct {
	indexBytes []byte
	fileServer http.Handler
}

func NewHandler(cfg HandlerConfig) http.Handler {
	h := &handler{fileServer: http.FileServer(http.FS(FS))}

	skinName := builtinSkinName(cfg.Theme)
	skinHref := skinHrefFor(skinName)
	faviconHref, faviconMimeType, faviconFound := embeddedFavicon(skinName)
	if !faviconFound {
		faviconHref, faviconMimeType = defaultFaviconHref, mimeSVG
	}
	titleText := ""
	if data, err := fs.ReadFile(FS, "skins/"+skinName+"/"+skinTitleFile); err == nil {
		titleText = strings.TrimSpace(string(data))
	}

	// Без index.css в skin_dir остаётся встроенный скин.
	var customSkinServer http.Handler
	if cfg.SkinDir != "" {
		if _, err := os.Stat(filepath.Join(cfg.SkinDir, skinIndexFile)); err != nil {
			fmt.Fprintf(os.Stderr, "warning: skin_dir %q has no %s, using skin %q\n", cfg.SkinDir, skinIndexFile, skinName)
		} else {
			customSkinServer = http.FileServer(http.FS(os.DirFS(cfg.SkinDir)))
			skinName = themeCustom
			skinHref = skinHrefFor(themeCustom)
			faviconHref, faviconMimeType = defaultFaviconHref, mimeSVG
			if href, mime, ok := findSkinFavicon("./skins/custom", func(name string) bool {
				_, err := os.Stat(filepath.Join(cfg.SkinDir, name))
				return err == nil
			}); ok {
				faviconHref, faviconMimeType = href, mime
			}
			titleText = ""
			if data, err := os.ReadFile(filepath.Join(cfg.SkinDir, skinTitleFile)); err == nil {
				titleText = strings.TrimSpace(string(data))
			}
		}
	}

	// Замены строковые: сами файлы скина отдают fileServer и customSkinServer.
	indexBytes, err := fs.ReadFile(FS, "index.html")
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: read embedded index.html: %v\n", err)
	} else {
		indexBytes = bytes.ReplaceAll(indexBytes,
			[]byte(`href="`+skinHrefFor(config.ThemeGraphite)+`"`), []byte(`href="`+skinHref+`"`))
		indexBytes = bytes.ReplaceAll(indexBytes,
			[]byte(`class="theme-`+config.ThemeGraphite+`"`), []byte(`class="theme-`+skinName+`"`))
		indexBytes = bytes.ReplaceAll(indexBytes,
			[]byte(`type="`+mimeSVG+`" href="`+defaultFaviconHref+`"`),
			[]byte(`type="`+faviconMimeType+`" href="`+faviconHref+`"`))
		if titleText != "" {
			indexBytes = bytes.ReplaceAll(indexBytes,
				[]byte(`<title>afm Dashboard</title>`), []byte(`<title>`+titleText+`</title>`))
		}
		h.indexBytes = indexBytes
	}

	mux := http.NewServeMux()
	if customSkinServer != nil {
		// Имя фиксированное, поэтому не кэшируем.
		mux.Handle(customSkinRoute, http.StripPrefix(customSkinRoute, noStore(customSkinServer)))
	}
	mux.HandleFunc("/", h.serveStatic)
	return mux
}

func faviconMIME(name string) string {
	if strings.HasSuffix(name, ".png") {
		return mimePNG
	}
	return mimeSVG
}

func skinHrefFor(name string) string {
	return "./skins/" + name + "/" + skinIndexFile
}

// Возвращает относительный href и MIME; statFn смотрит в embed или на диск.
func findSkinFavicon(base string, statFn func(name string) bool) (href, mime string, found bool) {
	for _, name := range skinFaviconCandidates {
		if statFn(name) {
			return base + "/" + name, faviconMIME(name), true
		}
	}
	return "", "", false
}

// Неизвестные значения и устаревший алиас "coffee" дают "graphite".
func builtinSkinName(theme string) string {
	switch theme {
	case config.ThemeGoga:
		return config.ThemeGoga
	case config.ThemeNovacorps:
		return config.ThemeNovacorps
	default:
		return config.ThemeGraphite
	}
}

func embeddedFavicon(skinName string) (href, mime string, found bool) {
	return findSkinFavicon("./skins/"+skinName, func(name string) bool {
		_, err := fs.Stat(FS, "skins/"+skinName+"/"+name)
		return err == nil
	})
}

func noStore(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store, must-revalidate")
		h.ServeHTTP(w, r)
	})
}

func (h *handler) serveStatic(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/" || r.URL.Path == "/index.html" {
		h.serveIndex(w, r)
		return
	}
	// Имена скинов фиксированные, без хэша: браузер не должен держать старый CSS.
	if strings.HasPrefix(r.URL.Path, "/skins/") {
		w.Header().Set("Cache-Control", "no-store, must-revalidate")
	}
	h.fileServer.ServeHTTP(w, r)
}

// Пустой indexBytes — чтение embed не удалось.
func (h *handler) serveIndex(w http.ResponseWriter, r *http.Request) {
	// Имя фиксированное: из кэша пришла бы старая ссылка на assets после пересборки.
	w.Header().Set("Cache-Control", "no-store, must-revalidate")
	w.Header().Set("Content-Security-Policy", dashboardCSP)
	if len(h.indexBytes) == 0 {
		h.fileServer.ServeHTTP(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(h.indexBytes)
}
