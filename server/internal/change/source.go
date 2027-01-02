package change

import "context"

// Origin says which client made a change. The zero value is the web app or a
// direct API call.
type Origin string

const (
	MCP       Origin = "mcp"
	Assistant Origin = "assistant"
	GitHub    Origin = "github"
	Agent     Origin = "agent"
)

type originKey struct{}

// WithOrigin labels every change made with this context. Only Go code can set
// it: no request field or header reaches it.
func WithOrigin(ctx context.Context, origin Origin) context.Context {
	return context.WithValue(ctx, originKey{}, origin)
}

// OriginFrom returns the client origin stored in ctx, or the zero value.
func OriginFrom(ctx context.Context) Origin {
	origin, _ := ctx.Value(originKey{}).(Origin)
	return origin
}

// Source is the value stored in history, sprint events and the audit log. An
// ordinary "api" change becomes "mcp"; other kinds keep theirs, as in
// "mcp.bulk". Without an origin the kind is stored unchanged.
func Source(ctx context.Context, kind string) string {
	origin, _ := ctx.Value(originKey{}).(Origin)
	switch {
	case origin == "":
		return kind
	case kind == "api":
		return string(origin)
	}
	return string(origin) + "." + kind
}
