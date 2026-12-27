package bridge

import (
	"context"
	"time"
)

// CallBackNow makes the calls that are due, and those that wait for their next try, and waits for them.
func (b *Bridge) CallBackNow() {
	b.activity.mu.Lock()
	for _, s := range b.activity.of {
		s.next = time.Time{}
	}
	b.activity.mu.Unlock()
	b.callBack(context.Background())
	b.activity.wg.Wait()
}

// WaitCalls waits for every call still made to an agent. A test's environment does so at its end, before the store is
// closed: a call that outlived its test would read what the next one sets, such as the wait between two tries.
func (b *Bridge) WaitCalls() {
	b.hooks.wg.Wait()
	b.activity.wg.Wait()
}

// NextCallIn is how long the next call to the agent waits.
func (b *Bridge) NextCallIn(agent string) time.Duration {
	b.activity.mu.Lock()
	defer b.activity.mu.Unlock()
	return b.activity.of[agent].next.Sub(b.now())
}

// ActivityGap is the least time between two calls that went well.
const ActivityGap = activityGap
