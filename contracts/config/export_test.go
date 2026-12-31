package config

import "testing"

func SetContainerMarkerPresentForTest(t *testing.T, present bool) {
	t.Helper()
	prev := containerMarkerPresent
	containerMarkerPresent = func() bool { return present }
	t.Cleanup(func() { containerMarkerPresent = prev })
}

// points the real detector at the given paths for one test
func SetContainerMarkerPathsForTest(t *testing.T, paths []string) {
	t.Helper()
	prev := containerMarkerPaths
	containerMarkerPaths = paths
	t.Cleanup(func() { containerMarkerPaths = prev })
}

func ProbeContainerMarkersForTest() bool { return defaultContainerMarkerPresent() }
