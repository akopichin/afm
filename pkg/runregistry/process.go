package runregistry

import "errors"

var ErrUnsupported = errors.New("runregistry: process start marker is not supported on this platform")
