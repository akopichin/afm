// Package redact содержит потоковый редактор секретов и строковый хелпер.
package redact

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"unicode/utf8"
)

// DefaultMarker: маркер по умолчанию.
const DefaultMarker = "[REDACTED]"

// Writer: io.Writer, заменяющий известные секреты на маркер перед записью.
type Writer struct {
	w       io.Writer
	secrets []string // дедуп, по убыванию длины
	marker  string   // не содержит секрета, его суффиксы не префиксы секретов, и сам не подстрока секрета
	maxLen  int      // длина самого длинного секрета
	buf     []byte   // сырой хвост ≤ maxLen-1: возможное начало секрета на границе Write
}

// NewWriter отбрасывает пустые и повторные значения.
func NewWriter(w io.Writer, secrets []string) *Writer {
	seen := map[string]bool{}
	nonEmpty := make([]string, 0, len(secrets))
	longest := 0
	for _, s := range secrets {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		nonEmpty = append(nonEmpty, s)
		if len(s) > longest {
			longest = len(s)
		}
	}
	slices.SortFunc(nonEmpty, func(a, b string) int { return len(b) - len(a) })
	return &Writer{w: w, secrets: nonEmpty, marker: marker(nonEmpty), maxLen: longest}
}

// Write редактирует потоково без привязки к строкам: buf после вызова ≤ maxLen-1.
func (r *Writer) Write(p []byte) (int, error) {
	r.buf = append(r.buf, p...)
	red := all(r.buf, r.secrets, r.marker)
	hold := r.longestSecretPrefixSuffix(red)
	flush := len(red) - hold
	if flush > 0 {
		if _, err := r.w.Write(red[:flush]); err != nil {
			return 0, err
		}
	}
	r.buf = append(r.buf[:0], red[flush:]...) // хвост = сырой частичный префикс
	return len(p), nil
}

// longestSecretPrefixSuffix: самый длинный суффикс b, равный собственному префиксу секрета.
func (r *Writer) longestSecretPrefixSuffix(b []byte) int {
	return longestSecretPrefixSuffix(string(b), r.secrets)
}

// longestSecretPrefixSuffix: то же для строки.
func longestSecretPrefixSuffix(s string, secrets []string) int {
	best := 0
	for _, sec := range secrets {
		lim := min(len(sec)-1, len(s))
		for k := lim; k > best; k-- {
			if strings.HasPrefix(sec, s[len(s)-k:]) {
				best = k
				break
			}
		}
	}
	return best
}

// TrimSecretPrefix отрезает суффикс, который может быть началом ещё не дописанного секрета; граница по руне.
func TrimSecretPrefix(s string, secrets []string) string {
	cut := len(s) - longestSecretPrefixSuffix(s, secrets)
	for cut < len(s) && cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// Close редактирует удержанный хвост: новых Write уже не будет.
func (r *Writer) Close() error {
	if len(r.buf) > 0 {
		if _, err := r.w.Write(all(r.buf, r.secrets, r.marker)); err != nil {
			return err
		}
		r.buf = nil
	}
	return nil
}

// marker возвращает "", если безопасного маркера нет.
func marker(secrets []string) string {
	for _, cand := range []string{DefaultMarker, "[[hook-secret-redacted]]", "\x00REDACTED\x00"} {
		if !containsAnySecret(cand, secrets) && !anySuffixIsSecretPrefix(cand, secrets) && !anySecretContains(cand, secrets) {
			return cand
		}
	}
	return ""
}

func containsAnySecret(s string, secrets []string) bool {
	for _, sec := range secrets {
		if sec != "" && strings.Contains(s, sec) {
			return true
		}
	}
	return false
}

func anySuffixIsSecretPrefix(s string, secrets []string) bool {
	for _, sec := range secrets {
		if sec == "" {
			continue
		}
		for k := 1; k <= len(s) && k <= len(sec); k++ {
			if strings.HasPrefix(sec, s[len(s)-k:]) {
				return true
			}
		}
	}
	return false
}

func anySecretContains(mark string, secrets []string) bool {
	for _, sec := range secrets {
		if sec != "" && strings.Contains(sec, mark) {
			return true
		}
	}
	return false
}

// all заменяет до неподвижной точки: замена одного секрета может синтезировать другой.
func all(b []byte, secrets []string, mark string) []byte {
	maxPasses := len(b) + 1 // зафиксировать до цикла:
	// при маркере "" строка сжимается, и пересчёт len(b) дал бы ранний выход с остатком секрета.
	for pass := 0; pass < maxPasses; pass++ {
		changed := false
		for _, s := range secrets {
			if s == "" {
				continue
			}
			if bytes.Contains(b, []byte(s)) {
				b = bytes.ReplaceAll(b, []byte(s), []byte(mark))
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return b
}

// String редактирует все вхождения secrets в s.
func String(s string, secrets []string) string {
	if len(secrets) == 0 {
		return s
	}
	return string(all([]byte(s), secrets, marker(secrets)))
}
