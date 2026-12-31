// Package clocktest: общие тестовые хелперы над pkg/clock для internal и external тестов.
package clocktest

import (
	"testing"
	"time"

	"github.com/akopichin/afm/contracts/clock"
)

// NewFakeWithPump возвращает fake-часы, которые горутина непрерывно проматывает, чтобы ретраи не спали.
func NewFakeWithPump(t *testing.T) *clock.FakeClock {
	t.Helper()
	fc := clock.NewFake(time.Unix(0, 0))
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
				fc.Advance(time.Hour)
			}
		}
	}()
	t.Cleanup(func() { close(stop) })
	return fc
}
