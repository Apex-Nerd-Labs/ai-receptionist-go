package session

import (
	"time"
)

const pcmBytesPerMs = 24000 * 2 / 1000

// notePlayedItem records agent audio for barge-in truncation.
func (c *Call) notePlayedItem(item string, n int) {
	if item == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.itemBytes == nil {
		c.itemBytes = map[string]int{}
		c.itemQueued = map[string]time.Duration{}
		c.itemStarted = map[string]time.Time{}
	}
	if _, seen := c.itemBytes[item]; !seen {
		c.itemQueued[item] = c.d.Transport.QueuedDuration()
		c.itemStarted[item] = time.Now()
	}
	c.itemBytes[item] += n
	c.playItem = item
}

// truncateOnBargeIn tells the model how much of the current assistant audio the
// caller actually heard, mirroring the LiveKit OpenAI plugin's interruption
// handling. Without it the model's context keeps text the caller never heard.
func (c *Call) truncateOnBargeIn() {
	c.mu.Lock()
	item := c.playItem
	if item == "" || c.itemBytes == nil {
		c.mu.Unlock()
		return
	}
	total := time.Duration(c.itemBytes[item]/pcmBytesPerMs) * time.Millisecond
	elapsed := time.Since(c.itemStarted[item]) - c.itemQueued[item]
	c.playItem = ""
	c.mu.Unlock()
	if elapsed < 0 {
		elapsed = 0
	}
	if elapsed >= total {
		return // fully played
	}
	if err := c.model.Truncate(c.ctx, item, int(elapsed/time.Millisecond)); err != nil {
		c.log.Warn("truncate failed", "err", err)
	}
}
