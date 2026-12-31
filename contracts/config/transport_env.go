package config

import (
	"strings"

	"github.com/akopichin/afm/contracts/transportenv"
)

// префиксы переменных, передающих секрет и system prompt recipe-команды в контейнер и агенту
const (
	SecretEnvPrefix    = transportenv.SecretPrefix
	SyspromptEnvPrefix = transportenv.SyspromptPrefix
)

// CommandEnvName: только [A-Z0-9_], остальное '_'.
func CommandEnvName(cmd string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(cmd) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

// SecretEnvVar: переменная секрета команды (AFM_SECRET_<NAME>).
func SecretEnvVar(cmd string) string { return SecretEnvPrefix + CommandEnvName(cmd) }

// SyspromptEnvVar: переменная system prompt команды (AFM_SYSPROMPT_<NAME>).
func SyspromptEnvVar(cmd string) string { return SyspromptEnvPrefix + CommandEnvName(cmd) }
