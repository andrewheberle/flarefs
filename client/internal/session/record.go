package session

import (
	"context"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
)

// recordKey is the context key of a WithRecord function.
type recordKey struct{}

// WithRecord returns a context for one Call or Send, whose reply record is
// given as it arrives: after everything the server sent before the reply is
// handled, and before anything it sent after is, or the call returns. So
// what record puts in a cache can't overwrite a push newer than the reply,
// as what the caller does once it has the reply can (#611).
//
// record isn't called for a refusal, or a call with no reply. It can be
// called for a call that then fails with ErrConnectionLost, if the
// connection failed just as the reply came. It runs on the goroutine that
// handles every message, so it must not block for long or make calls. A nil
// record undoes an outer one.
func WithRecord(ctx context.Context, record func(*flarefsv1.Reply)) context.Context {
	return context.WithValue(ctx, recordKey{}, record)
}

// Record gives reply to the function WithRecord put in ctx, if there's one.
// It's for what stands in for a Session, such as a test's fake.
func Record(ctx context.Context, reply *flarefsv1.Reply) {
	if record := recordOf(ctx); record != nil {
		record(reply)
	}
}

// recordOf returns the function WithRecord put in ctx, or nil.
func recordOf(ctx context.Context) func(*flarefsv1.Reply) {
	record, _ := ctx.Value(recordKey{}).(func(*flarefsv1.Reply))
	return record
}
