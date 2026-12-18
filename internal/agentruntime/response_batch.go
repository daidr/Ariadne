package agentruntime

import (
	"cmp"
	"errors"
	"slices"
	"time"
)

// Model output and tool RPCs are separate streams. The final RPC may run
// after response-complete, and concurrent RPC handlers may start out of order.
type responseBatch struct {
	expected map[string]int
	received []Event
	complete bool
	raw      bool
}

func (b *responseBatch) announce(id string) error {
	if b.expected == nil {
		b.expected = make(map[string]int)
	}
	if _, exists := b.expected[id]; id == "" || exists || len(b.expected) >= 128 {
		return errors.New("invalid or duplicate native tool announcement")
	}
	b.expected[id] = len(b.expected)
	return nil
}

func (b *responseBatch) ready() bool {
	if !b.complete || len(b.expected) != len(b.received) {
		return false
	}
	var seen [128]bool
	for _, call := range b.received {
		i, ok := b.expected[call.RemoteID]
		if !ok || seen[i] {
			return false
		}
		seen[i] = true
	}
	return true
}

func (b *responseBatch) wait(fallback time.Duration) time.Duration {
	if !b.raw {
		return fallback
	}
	// A refused tool may never produce an RPC. Never synthesize one from
	// the announcement or wait indefinitely for a missing event.
	if b.complete {
		return max(fallback, 500*time.Millisecond)
	}
	return max(fallback, 3*time.Second)
}

func (b *responseBatch) order() {
	if len(b.expected) == 0 {
		return
	}
	for _, call := range b.received {
		if _, ok := b.expected[call.RemoteID]; !ok {
			// Partial metadata cannot establish order across an unknown write.
			return
		}
	}
	slices.SortStableFunc(b.received, func(left, right Event) int {
		return cmp.Compare(b.expected[left.RemoteID], b.expected[right.RemoteID])
	})
}
