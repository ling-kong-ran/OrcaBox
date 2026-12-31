package schema

import "context"

type commitKey struct{}

// WithCommitGate lets an interactive task serialize its last cancellation
// check with the point at which it starts changing live files.
func WithCommitGate(ctx context.Context, enter func() error) context.Context {
	return context.WithValue(ctx, commitKey{}, enter)
}

func BeginCommit(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if enter, ok := ctx.Value(commitKey{}).(func() error); ok {
		return enter()
	}
	return nil
}
