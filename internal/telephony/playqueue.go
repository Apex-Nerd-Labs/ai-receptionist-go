package telephony

import (
	"sync"
	"time"
)

// playQueue estimates how much queued audio has not been played yet, assuming
// playback proceeds in real time at bytesPerSecond once audio is queued.
type PlayQueue struct {
	mu       sync.Mutex
	queued   float64 // bytes still to play as of last
	last     time.Time
	bytesSec float64
	now      func() time.Time
}

func NewPlayQueue(bytesPerSecond int) *PlayQueue {
	return &PlayQueue{bytesSec: float64(bytesPerSecond), now: time.Now}
}

func (q *PlayQueue) advance() {
	now := q.now()
	if !q.last.IsZero() && q.queued > 0 {
		q.queued -= now.Sub(q.last).Seconds() * q.bytesSec
		if q.queued < 0 {
			q.queued = 0
		}
	}
	q.last = now
}

func (q *PlayQueue) Add(n int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.advance()
	q.queued += float64(n)
}

func (q *PlayQueue) Clear() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.advance()
	q.queued = 0
}

func (q *PlayQueue) Remaining() time.Duration {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.advance()
	return time.Duration(q.queued / q.bytesSec * float64(time.Second))
}
