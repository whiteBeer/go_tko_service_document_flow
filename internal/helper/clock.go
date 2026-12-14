package helper

import "time"

// Clock предоставляет текущий момент времени (удобно подменять в юнит-тестах).
type Clock interface {
	Now() time.Time
}

// SystemClock возвращает текущее время в UTC, усечённое до секунд (под TIMESTAMPTZ(0)).
type SystemClock struct{}

func NewClock() Clock {
	return SystemClock{}
}

func (SystemClock) Now() time.Time {
	return time.Now().UTC().Truncate(time.Second)
}
