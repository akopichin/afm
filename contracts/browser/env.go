package browser

import (
	"os"
	"strings"
)

// TransportEnvPrefix starts every managed-browser transport variable.
const TransportEnvPrefix = "AFM_BROWSER_"

// IsTransportEnv: the entry must be stripped from non-author child environments.
func IsTransportEnv(kv string) bool {
	return strings.HasPrefix(kv, TransportEnvPrefix)
}

// UnsetTransportVars removes AFM_BROWSER_* from afm's own environment.
func UnsetTransportVars() {
	for _, kv := range os.Environ() {
		name, _, ok := strings.Cut(kv, "=")
		if ok && strings.HasPrefix(name, TransportEnvPrefix) {
			_ = os.Unsetenv(name)
		}
	}
}
