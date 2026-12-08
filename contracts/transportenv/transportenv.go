// Package transportenv names the variables through which afm passes secrets to a container or an agent process,
// and recognizes them so that no other child process inherits them.
package transportenv

import (
	"strings"

	"github.com/akopichin/afm/contracts/browser"
)

// Prefixes of the transport variables: the secret and the system prompt of a recipe command, and the resolved
// secrets of a lifecycle hook.
const (
	SecretPrefix     = "AFM_SECRET_"      //nolint:gosec // env-var name prefix, not a credential
	SyspromptPrefix  = "AFM_SYSPROMPT_"   //nolint:gosec // env-var name prefix, not a credential
	HookSecretPrefix = "AFM_HOOK_SECRET_" //nolint:gosec // env-var name prefix, not a credential
)

// Is reports whether an env entry ("KEY=VALUE") is a transport variable.
func Is(kv string) bool {
	return strings.HasPrefix(kv, SecretPrefix) || strings.HasPrefix(kv, SyspromptPrefix) ||
		strings.HasPrefix(kv, HookSecretPrefix) || browser.IsTransportEnv(kv)
}

// Strip returns env without the transport variables.
func Strip(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if !Is(kv) {
			out = append(out, kv)
		}
	}
	return out
}
