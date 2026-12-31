// Package clock абстрагирует время, чтобы тесты проматывали его вручную: Real() в проде, NewFake() в тестах.
package clock

import "time"

// Clock: операции над временем, которыми пользуется прод-код.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
	NewTimer(d time.Duration) Timer
	NewTicker(d time.Duration) Ticker
}

// Reset нужен idle-таймеру исполнителя.
type Timer interface {
	C() <-chan time.Time
	Reset(d time.Duration) bool
	Stop() bool
}

// Ticker: часть интерфейса time.Ticker.
type Ticker interface {
	C() <-chan time.Time
	Stop()
}
