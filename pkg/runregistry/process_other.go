//go:build !linux && !darwin

package runregistry

func ProcessStart(int) (string, error) {
	return "", ErrUnsupported
}
