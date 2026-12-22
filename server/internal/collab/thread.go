package collab

// VisibleThreadRoot is the shared predicate for listing and resolving a thread
// (comments aliased as c). A deleted root survives only while it has live replies.
const VisibleThreadRoot = `c.parent_id IS NULL AND (c.deleted_at IS NULL OR EXISTS (
	SELECT FROM comments r WHERE r.project_id=c.project_id AND r.parent_id=c.id AND r.deleted_at IS NULL))`
