package patience

import (
	"errors"
	"testing"
	"time"
)

func TestTry(t *testing.T) {
	failure := errors.New("failure")
	if value, err := Try("quick", time.Second, func() (int, error) { return 7, failure }); value != 7 || err != failure {
		t.Fatalf("Try = %d, %v", value, err)
	}

	release := make(chan struct{})
	calls := make(chan struct{}, 10)
	slow := func() (int, error) {
		calls <- struct{}{}
		<-release
		return 1, nil
	}
	if _, err := Try("slow", 20*time.Millisecond, slow); err != ErrNotResponding {
		t.Fatalf("err = %v", err)
	}
	started := time.Now()
	if _, err := Try("slow", time.Minute, slow); err != ErrNotResponding || time.Since(started) > 10*time.Second {
		t.Fatalf("err = %v after %s", err, time.Since(started))
	}
	if len(calls) != 1 {
		t.Fatalf("%d calls", len(calls))
	}
	if value, err := Try("other", time.Second, func() (int, error) { return 2, nil }); value != 2 || err != nil {
		t.Fatalf("other = %d, %v", value, err)
	}

	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if value, err := Try("slow", time.Second, slow); err == nil && value == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("still not responding")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
