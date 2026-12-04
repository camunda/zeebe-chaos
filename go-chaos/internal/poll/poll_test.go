package poll

import (
	"testing"
	"time"
)

func TestAttemptsSleepsBetweenIterations(t *testing.T) {
	interval := 20 * time.Millisecond
	poller := New(time.Hour, interval)

	var starts []time.Time
	for range poller.AttemptsWithSleep() {
		starts = append(starts, time.Now())
		if len(starts) == 3 {
			break
		}
	}

	if len(starts) != 3 {
		t.Fatalf("expected 3 iterations, got %d", len(starts))
	}
	for i := 1; i < len(starts); i++ {
		if gap := starts[i].Sub(starts[i-1]); gap < interval {
			t.Errorf("gap before iteration %d was %s, expected at least %s", i, gap, interval)
		}
	}
}

func TestAttemptsSleepsOnContinue(t *testing.T) {
	interval := 20 * time.Millisecond
	poller := New(time.Hour, interval)

	begin := time.Now()
	count := 0
	for range poller.AttemptsWithSleep() {
		count++
		if count == 3 {
			break
		}
		continue
	}

	if elapsed := time.Since(begin); elapsed < 2*interval {
		t.Errorf("expected at least %s elapsed, got %s", 2*interval, elapsed)
	}
}

func TestAttemptsRunsOnceWhenIntervalExceedsTimeout(t *testing.T) {
	poller := New(time.Millisecond, time.Hour)

	begin := time.Now()
	count := 0
	for range poller.AttemptsWithSleep() {
		count++
	}

	if count != 1 {
		t.Errorf("expected 1 iteration, got %d", count)
	}
	if elapsed := time.Since(begin); elapsed > time.Second {
		t.Errorf("expected no sleep after the last iteration, took %s", elapsed)
	}
}

func TestAttemptsStopsAtDeadline(t *testing.T) {
	poller := New(100*time.Millisecond, 30*time.Millisecond)

	count := 0
	for range poller.AttemptsWithSleep() {
		count++
	}

	// Iteration k starts at least k*interval after the beginning, so 4 is a hard upper bound.
	// A lower bound would depend on scheduler delays.
	if count < 1 || count > 4 {
		t.Errorf("expected between 1 and 4 iterations, got %d", count)
	}
	if !poller.TimedOut() {
		t.Error("expected TimedOut to be true after the loop ended at the deadline")
	}
}

func TestTimedOutIsTrueWhenLoopEndsAtDeadline(t *testing.T) {
	poller := New(50*time.Millisecond, 10*time.Millisecond)

	for range poller.AttemptsWithSleep() {
	}

	if !poller.TimedOut() {
		t.Error("expected TimedOut to be true after the loop ended at the deadline")
	}
}

func TestTimedOutIsFalseAfterBreakEvenWhenDeadlinePassesLater(t *testing.T) {
	poller := New(50*time.Millisecond, 10*time.Millisecond)

	for range poller.AttemptsWithSleep() {
		break
	}
	time.Sleep(100 * time.Millisecond)

	if poller.TimedOut() {
		t.Error("expected TimedOut to be false after a break, even once the deadline has passed")
	}
}
