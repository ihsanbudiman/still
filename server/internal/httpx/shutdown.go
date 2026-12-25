package httpx

import "context"

type shutdownKey struct{}

// WithShutdown lets long-lived streams learn that the server is stopping.
// Ordinary requests ignore it, so they still finish during a graceful stop.
func WithShutdown(base, stopping context.Context) context.Context {
	return context.WithValue(base, shutdownKey{}, stopping)
}

// StreamContext ends with the request, or as soon as the server starts to stop.
// Use it for a stream, never for work that must be saved.
func StreamContext(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	stopping, ok := ctx.Value(shutdownKey{}).(context.Context)
	if !ok {
		return ctx, cancel
	}
	stop := context.AfterFunc(stopping, cancel)
	return ctx, func() { stop(); cancel() }
}
