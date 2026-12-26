package store

import "context"

type rehearsalKey struct{}

// Rehearsal is ctx for a change that is worked out and checked as any other and then not made: a call an agent
// asks a person's values for is rehearsed with others in their place, so that nobody fills in one that would be
// refused whatever they gave. What makes a change asks Rehearsing before it stores, tells or sends anything;
// only routes known to do so are rehearsed (api, inputs_check.go).
func Rehearsal(ctx context.Context) context.Context {
	return context.WithValue(ctx, rehearsalKey{}, true)
}

// Rehearsing reports whether the change made with ctx is only rehearsed.
func Rehearsing(ctx context.Context) bool {
	on, _ := ctx.Value(rehearsalKey{}).(bool)
	return on
}
