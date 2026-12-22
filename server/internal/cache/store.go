// Package cache provides optional, best-effort storage for shared reads.
package cache

import "context"

// Store keys include workspace, project, revision and every query dimension.
// Get decodes into a pointer. Errors are misses; Set is best effort.
type Store interface {
	Get(context.Context, string, any) bool
	Set(context.Context, string, any)
}
