package task

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestIdleCloseRenewalAtExpiry(test *testing.T) {
	for _, order := range []string{"timer-received", "both-ready"} {
		test.Run(order, func(test *testing.T) {
			synctest.Test(test, func(test *testing.T) {
				const delay = time.Second
				root := &ctx{
					state:     Running,
					idleDelay: delay,
					idleLoop:  true,
					chClosing: make(chan struct{}),
				}
				start := time.Now()
				renewed := false
				root.idleCloseLoop(func(timer *time.Timer, wake <-chan struct{}) bool {
					if renewed {
						return idleTimerExpired(timer, wake)
					}
					time.Sleep(delay) // Advance the bubble clock to the first expiry.
					if order == "timer-received" {
						<-timer.C
						root.CloseWhenIdle(delay)
					} else {
						root.CloseWhenIdle(delay)
						select {
						case <-wake:
						default:
							test.Fatal("renewal did not wake the armed timer")
						}
						select {
						case <-timer.C: // Choose the timer with both cases ready.
						default:
							test.Fatal("old timer was not ready at renewal")
						}
					}
					renewed = true
					return true
				})
				if elapsed := time.Since(start); root.Err() == nil || elapsed != 2*delay {
					test.Fatalf("idle close at %v with Err() = %v, want close at %v", elapsed, root.Err(), 2*delay)
				}
			})
		})
	}
}
