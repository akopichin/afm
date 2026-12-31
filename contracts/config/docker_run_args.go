package config

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// значение только через "=": отдельное слово Docker мог бы принять за образ
var runArgPattern = regexp.MustCompile(`^--[a-z][a-z0-9-]*(=|$)`)

// задаёт сам afm: без них нет пользователя хоста, остановки вместе с afm и проекта
var ownRunFlags = []string{"--detach", "--entrypoint", "--init", "--rm", "--stop-timeout", "--user", "--workdir"}

func validateRunArgs(args []string) error {
	for _, arg := range args {
		if !runArgPattern.MatchString(arg) {
			return fmt.Errorf("%q: write each item as --flag or --flag=value, with the long name of the flag", arg)
		}
		if name, _, _ := strings.Cut(arg, "="); slices.Contains(ownRunFlags, name) {
			return fmt.Errorf("%s is set by afm and cannot be changed", name)
		}
	}
	return nil
}
