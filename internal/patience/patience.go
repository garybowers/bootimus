package patience

import (
	"errors"
	"sync"
	"time"
)

const Limit = 3 * time.Second

var ErrNotResponding = errors.New("not responding")

var (
	mu    sync.Mutex
	stuck = map[string]int{}
)

func Try[T any](key string, limit time.Duration, work func() (T, error)) (T, error) {
	type result struct {
		value T
		err   error
	}
	var none T
	mu.Lock()
	waiting := stuck[key] > 0
	mu.Unlock()
	if waiting {
		return none, ErrNotResponding
	}
	done := make(chan result, 1)
	go func() {
		value, err := work()
		done <- result{value, err}
	}()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.value, r.err
	case <-timer.C:
	}
	mu.Lock()
	stuck[key]++
	mu.Unlock()
	go func() {
		<-done
		mu.Lock()
		defer mu.Unlock()
		if stuck[key]--; stuck[key] == 0 {
			delete(stuck, key)
		}
	}()
	return none, ErrNotResponding
}
