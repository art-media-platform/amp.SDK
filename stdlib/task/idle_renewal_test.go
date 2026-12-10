package task

// idle_renewal_test.go covers when an idle countdown starts, restarts, and ends.

import (
	"testing"
	"testing/synctest"
	"time"
)

// TestIdleCloseRenewalAtExpiry checks that renewal invalidates an expired timer.
// The both-ready case also checks that renewal closed wake and that the timer was readable.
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

func startIdleTestRoot(test *testing.T, idleClose time.Duration) *ctx {
	test.Helper()
	root, err := Start(Task{Info: Info{IdleClose: idleClose}})
	if err != nil {
		test.Fatal(err)
	}
	return root.(*ctx)
}

func requireDoneAfter(test *testing.T, root Context, start time.Time, want time.Duration) {
	test.Helper()
	<-root.Done()
	if elapsed := time.Since(start); elapsed != want {
		test.Fatalf("closed after %v, want %v", elapsed, want)
	}
}

// TestIdleCloseChildStartsDuringDelay checks that an owned child's departure starts a full idle delay.
func TestIdleCloseChildStartsDuringDelay(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		root := startIdleTestRoot(test, 0)
		start := time.Now()
		root.CloseWhenIdle(time.Second)
		time.Sleep(500 * time.Millisecond)
		child, err := Go(root, "owned", func(Context) { time.Sleep(2 * time.Second) })
		if err != nil {
			test.Fatal(err)
		}
		requireDoneAfter(test, root, start, 3500*time.Millisecond+child.Info().IdleClose)
	})
}

// TestIdleCloseFloorExtendedDuringDelay checks that a new floor supersedes the running timer.
func TestIdleCloseFloorExtendedDuringDelay(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		root := startIdleTestRoot(test, 0)
		start := time.Now()
		root.CloseWhenIdle(time.Second)
		time.Sleep(500 * time.Millisecond)
		root.PreventIdleClose(2 * time.Second)
		requireDoneAfter(test, root, start, 2500*time.Millisecond)
	})
}

// TestIdleCloseLoopExitsWhileBusy checks that Close wakes the loop before an owned child drains.
func TestIdleCloseLoopExitsWhileBusy(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		root := startIdleTestRoot(test, 0)
		release := make(chan struct{})
		if _, err := Go(root, "owned", func(Context) { <-release }); err != nil {
			test.Fatal(err)
		}
		root.CloseWhenIdle(time.Second)
		synctest.Wait()
		root.Close()
		synctest.Wait()
		if root.idleLoop {
			test.Error("idle loop still waiting for the owned child after Close")
		}
		close(release)
		<-root.Done()
	})
}

// TestIdleCloseLoopExitsDuringDelay checks that Close stops the loop without waiting for timer expiry.
func TestIdleCloseLoopExitsDuringDelay(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		root := startIdleTestRoot(test, 0)
		root.CloseWhenIdle(time.Hour)
		synctest.Wait()
		start := time.Now()
		root.Close()
		requireDoneAfter(test, root, start, 0)
		synctest.Wait()
		if root.idleLoop {
			test.Error("idle loop still waiting for the timer after Close")
		}
	})
}

// TestIdleCloseDisableAndRestart checks that a nonpositive delay stops the loop and a positive delay starts it again.
func TestIdleCloseDisableAndRestart(test *testing.T) {
	for _, delay := range []time.Duration{0, -time.Second} {
		test.Run(delay.String(), func(test *testing.T) {
			synctest.Test(test, func(test *testing.T) {
				root := startIdleTestRoot(test, 0)
				root.CloseWhenIdle(time.Second)
				time.Sleep(500 * time.Millisecond)
				root.CloseWhenIdle(delay)
				synctest.Wait()
				if root.idleLoop {
					test.Error("idle loop still running after disabling idle close")
				}
				time.Sleep(10 * time.Second)
				if err := root.Err(); err != nil {
					test.Fatalf("root closed while idle close was disabled: %v", err)
				}
				start := time.Now()
				root.CloseWhenIdle(time.Second)
				requireDoneAfter(test, root, start, time.Second)
			})
		})
	}
}

// TestIdleCloseDetachedChildChurn checks that detached children leave the parent's deadline intact.
func TestIdleCloseDetachedChildChurn(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		root := startIdleTestRoot(test, 0)
		defer root.Close()
		start := time.Now()
		root.CloseWhenIdle(time.Second)
		ticker := time.NewTicker(600 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-root.Done():
				if elapsed := time.Since(start); elapsed != time.Second {
					test.Fatalf("closed after %v, want 1s", elapsed)
				}
				return
			case <-ticker.C:
				if time.Since(start) > time.Second {
					test.Fatal("root still open past its 1s idle delay")
				}
				child, err := Detach(root, "detached", func(Context) {})
				if err != nil {
					test.Fatal(err)
				}
				<-child.Done()
			}
		}
	})
}

// TestIdleCloseWithoutBodyOrChild checks that Info.IdleClose alone leaves a root open.
func TestIdleCloseWithoutBodyOrChild(test *testing.T) {
	synctest.Test(test, func(test *testing.T) {
		root := startIdleTestRoot(test, time.Second)
		time.Sleep(10 * time.Second)
		if err := root.Err(); err != nil {
			test.Errorf("empty root closed before an explicit Close: %v", err)
		}
		root.Close()
		<-root.Done()
	})
}
