package auth

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	l := Limiter{Max: 8, Window: time.Minute}
	var let atomic.Int32
	var wg sync.WaitGroup
	for range 200 {
		wg.Go(func() {
			if l.Try("alex 192.0.2.1") {
				let.Add(1)
			}
		})
	}
	wg.Wait()
	if n := let.Load(); n != 8 {
		t.Errorf("%d attempts at once got through, want 8", n)
	}
	if !l.Try("alex 192.0.2.2") {
		t.Error("somebody else's guesses locked alex out")
	}
	l.Undo("alex 192.0.2.1")
	if !l.Try("alex 192.0.2.1") || l.Try("alex 192.0.2.1") {
		t.Error("undoing an attempt should allow exactly one more")
	}
}
