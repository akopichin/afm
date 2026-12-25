package config

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// runArgPattern — длинный флаг, значение только через "=": отдельное слово Docker мог бы принять за имя образа.
var runArgPattern = regexp.MustCompile(`^--[a-z][a-z0-9-]*(=|$)`)

// ownRunFlags задаёт сам afm: без них контейнер не переключится на пользователя хоста, не остановится вместе с
// afm или не найдёт проект.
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
