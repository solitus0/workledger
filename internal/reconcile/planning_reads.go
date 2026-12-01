package reconcile

import "context"

const planningReadLimit = 4

var planningReads = make(chan struct{}, planningReadLimit)

// Each slot covers a sequence of synchronous adapter calls. Their HTTP
// timeouts bound active calls, and waiting for a slot follows the plan context.
func reservePlanningRead(ctx context.Context) (func(), error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case planningReads <- struct{}{}:
	}
	release := func() { <-planningReads }
	if err := ctx.Err(); err != nil {
		release()
		return nil, err
	}
	return release, nil
}
