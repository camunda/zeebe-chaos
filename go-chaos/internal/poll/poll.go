package poll

import "time"

// Poller bounds a polling loop by a total timeout, waiting interval between iterations.
type Poller struct {
	timeout  time.Duration
	deadline time.Time
	interval time.Duration
	timedOut bool
}

func New(timeout time.Duration, interval time.Duration) *Poller {
	deadline := time.Now().Add(timeout)
	return &Poller{
		timeout:  timeout,
		deadline: deadline,
		interval: interval,
	}
}

// TimedOut returns true when a loop over AttemptsWithSleep stopped because another
// interval would pass the deadline. It stays false when the loop ended by break or return, and
// its value does not change with the time elapsed since the loop exited.
func (p *Poller) TimedOut() bool {
	return p.timedOut
}

// AttemptsWithSleep yields at least once, sleeps interval before every iteration but the first,
// and stops when another interval would pass the deadline.
func (p *Poller) AttemptsWithSleep() func(yield func(i int) bool) {
	return func(yield func(i int) bool) {
		p.timedOut = false
		for i := 0; ; i++ {
			if i > 0 {
				p.wait()
			}
			if !yield(i) {
				return
			}

			if !time.Now().Add(p.interval).Before(p.deadline) {
				p.timedOut = true
				return
			}
		}
	}
}

// Timeout returns the total duration the Poller was created with.
func (p *Poller) Timeout() time.Duration {
	return p.timeout
}

// wait blocks for one interval.
func (p *Poller) wait() {
	time.Sleep(p.interval)
}

// Remaining returns the time left until the deadline, negative once timed out.
func (p *Poller) Remaining() time.Duration {
	return time.Until(p.deadline)
}
