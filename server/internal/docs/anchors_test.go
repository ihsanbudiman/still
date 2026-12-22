package docs_test

import (
	"reflect"
	"testing"

	"still/internal/api"
	"still/internal/richtext"
)

func (s *site) anchors(t *testing.T, path string) map[string]api.CommentAnchor {
	t.Helper()
	page := decode[api.CommentPage](t, s.get(path+"/comments?kind=inline"), 200)
	out := make(map[string]api.CommentAnchor)
	for _, item := range page.Items {
		if item.Anchor == nil {
			t.Fatal("inline comment is missing its selector")
		}
		out[item.Id] = *item.Anchor
	}
	return out
}

func placed(t *testing.T, a api.CommentAnchor, start, end int) {
	t.Helper()
	if a.CurrentStart == nil || a.CurrentEnd == nil || *a.CurrentStart != start || *a.CurrentEnd != end {
		t.Fatalf("expected placement [%d,%d), got %+v", start, end, a)
	}
}

func TestViewerSelectorsAndDirtyEditorInBothOrders(t *testing.T) {
	s := setup(t)
	body := api.RichText{"type": "doc", "content": []any{
		map[string]any{"type": "paragraph", "content": []any{
			map[string]any{"type": "text", "text": "🙂c"},
			map[string]any{"type": "text", "text": "at", "marks": []any{map[string]any{"type": "bold"}}},
		}},
		map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "猫"}}},
	}}
	d := s.create(t, "Unicode", nil, body)
	path := "/docs/" + d.Id
	before := decode[api.DocDetail](t, s.get(path), 200)
	// Remove formatting, shift both offsets and repeat the quote. Only the
	// original occurrence has the full persisted prefix and suffix.
	draft := api.SaveDocInput{ExpectedVersion: d.Version, Title: "Edited", Body: richtext.Plain("🐈🙂cat\n猫 cat")}
	in := api.InlineCommentInput{SourceVersion: d.Version, Start: 1, End: 4, Quote: "cat", Prefix: "🙂", Suffix: "\n", Body: richtext.Plain("Please check")}
	comment := func(actor, key string, input any) response {
		return s.send(actor, "POST", path+"/inline-comments", key, input)
	}
	// Reject a replacement document, a forged quote or context, and ranges
	// in UTF-16 units. Nothing inserted before the selector check may survive.
	bad := map[string]any{"sourceVersion": 1, "start": 1, "end": 4, "quote": "cat", "prefix": "🙂", "suffix": "", "body": in.Body, "document": draft.Body}
	expect(t, comment(s.viewer, "extra", bad), 400)
	for _, modify := range []func(*api.InlineCommentInput){
		func(x *api.InlineCommentInput) { x.Quote = "dog" },
		func(x *api.InlineCommentInput) { x.Start, x.End = 2, 5 },
		func(x *api.InlineCommentInput) { x.Start = -1 },
		func(x *api.InlineCommentInput) { x.End = 999999 },
		func(x *api.InlineCommentInput) { x.Prefix = "!" },
		func(x *api.InlineCommentInput) { x.Suffix = "!" },
	} {
		x := in
		modify(&x)
		expect(t, comment(s.viewer, "forged", x), 400)
	}
	expect(t, s.send(s.viewer, "PUT", path, "overwrite", draft), 403)
	firstReply := comment(s.viewer, "first", in)
	first := decode[api.IssueComment](t, firstReply, 201)
	if first.Anchor == nil || first.Anchor.PlacementVersion != 1 || first.Anchor.Suffix != "\n猫" || first.Anchor.Prefix != "🙂" {
		t.Fatal("context was not derived from the saved text")
	}
	placed(t, *first.Anchor, 1, 4)
	overlap := in
	overlap.Start, overlap.End, overlap.Quote, overlap.Prefix, overlap.Suffix = 2, 6, "at\n猫", "", ""
	second := decode[api.IssueComment](t, comment(s.other, "overlap", overlap), 201)
	if all := s.anchors(t, path); len(all) != 2 || !reflect.DeepEqual(all[first.Id], *first.Anchor) {
		t.Fatal("another viewer moved an existing selector")
	}
	if after := decode[api.DocDetail](t, s.get(path), 200); !reflect.DeepEqual(before, after) {
		t.Fatal("viewer changed page content or editor metadata")
	}
	// Comment first: the dirty save is still valid. Save first: a subsequent
	// selector must fail even if its original quote still occurs in the body.
	expect(t, s.send(s.editor, "PUT", path, "save", draft), 200)
	expect(t, comment(s.viewer, "late", in), 409)
	if comment(s.viewer, "first", in) != firstReply {
		t.Fatal("retry was not the original creation receipt")
	}
	all := s.anchors(t, path)
	placed(t, all[first.Id], 2, 5)
	placed(t, all[second.Id], 3, 7)
	if all[first.Id].Start != 1 || all[first.Id].SourceVersion != 1 || all[first.Id].PlacementVersion != 2 || len(all) != 2 {
		t.Fatal("selector was rewritten or stale comment survived")
	}
	if count := decode[api.CommentPage](t, s.get(path+"/comments"), 200).Total; count != 2 {
		t.Fatal("rejected selector left a root comment")
	}
	if after := decode[api.DocDetail](t, s.get(path), 200); after.Page.Version != 2 || !reflect.DeepEqual(after.Body, draft.Body) {
		t.Fatal("dirty editor content lost")
	}
	s.exec(t, `DELETE FROM project_access WHERE project_id=$1 AND user_id=$2`, s.project, s.viewer)
	expect(t, comment(s.viewer, "first", in), 404)
	expect(t, s.get(path+"/comments"), 404)
}

func TestResolutionSurvivesDeletedRootUntilLastReplyIsRemoved(t *testing.T) {
	s := setup(t)
	d := s.create(t, "Selection", nil, richtext.Plain("cat"))
	path := "/docs/" + d.Id
	in := api.InlineCommentInput{SourceVersion: d.Version, End: 3, Quote: "cat", Body: richtext.Plain("Question")}
	root := decode[api.IssueComment](t, s.send(s.viewer, "POST", path+"/inline-comments", "root", in), 201)
	answer := api.CreateCommentInput{ParentId: &root.Id, Body: richtext.Plain("Answer")}
	reply := decode[api.IssueComment](t, s.send(s.other, "POST", path+"/comments", "reply", answer), 201)
	remove := func(actor string, c api.IssueComment) response {
		return s.send(actor, "DELETE", "/comments/"+c.Id, "remove-"+c.Id, api.DeleteCommentInput{ExpectedVersion: c.Version})
	}
	resolve := func(actor, key string, state bool) response {
		return s.send(actor, "PUT", "/comments/"+root.Id+"/resolution", key, api.ResolutionInput{Expected: !state, Resolved: state})
	}
	expect(t, remove(s.viewer, root), 200)
	expect(t, resolve(s.other, "reply-author", true), 403)
	expect(t, resolve(s.viewer, "resolve", true), 200)
	if a := s.anchors(t, path)[root.Id]; !a.Resolved || a.ResolvedBy == nil || a.ResolvedBy.Id != s.viewer {
		t.Fatal("root author could not resolve the surviving thread")
	}
	expect(t, resolve(s.editor, "reopen", false), 200)
	if a, ok := s.anchors(t, path)[root.Id]; !ok || a.Resolved || a.ResolvedBy != nil {
		t.Fatal("editor did not reopen the surviving thread")
	}
	s.exec(t, `DELETE FROM project_access WHERE project_id=$1 AND user_id=$2`, s.project, s.viewer)
	expect(t, resolve(s.viewer, "resolve", true), 404)
	expect(t, remove(s.other, reply), 200)
	expect(t, resolve(s.editor, "empty", true), 404)
	expect(t, resolve(s.editor, "reopen", false), 404)
	expect(t, s.send(s.editor, "GET", path+"/comments?kind=inline&around="+root.Id, "", nil), 404)
}

func TestAmbiguousAndMissingAnchorsResolveIndependently(t *testing.T) {
	s := setup(t)
	d := s.create(t, "Selection", nil, richtext.Plain("aa"))
	path := "/docs/" + d.Id
	in := api.InlineCommentInput{SourceVersion: 1, End: 2, Quote: "aa", Body: richtext.Plain("Why?")}
	c := decode[api.IssueComment](t, s.send(s.viewer, "POST", path+"/inline-comments", "add", in), 201)
	save := func(version int64, text string) {
		t.Helper()
		expect(t, s.send(s.editor, "PUT", path, text, api.SaveDocInput{ExpectedVersion: version, Title: d.Title, Body: richtext.Plain(text)}), 200)
	}
	save(1, "aaa") // two overlapping exact quotes, including the old offset
	if a := s.anchors(t, path)[c.Id]; a.CurrentStart != nil || a.CurrentEnd != nil || a.Quote != "aa" || a.Resolved {
		t.Fatal("ambiguous quote guessed a placement")
	}
	resolve := func(actor, key string, state bool) response {
		return s.send(actor, "PUT", "/comments/"+c.Id+"/resolution", key, api.ResolutionInput{Expected: !state, Resolved: state})
	}
	expect(t, resolve(s.other, "forbidden", true), 403)
	expect(t, resolve(s.viewer, "resolve", true), 200)
	expect(t, resolve(s.viewer, "resolve", true), 200)
	expect(t, resolve(s.editor, "stale", true), 409)
	save(2, "missing")
	if a := s.anchors(t, path)[c.Id]; !a.Resolved || a.ResolvedBy == nil || a.ResolvedBy.Id != s.viewer || a.CurrentStart != nil || a.Quote != "aa" {
		t.Fatal("resolution and placement should be independent")
	}
	expect(t, resolve(s.editor, "reopen", false), 200)
	expect(t, s.send(s.editor, "POST", path+"/restore", "restore", api.RestoreDocInput{SourceVersion: 1, ExpectedVersion: 3}), 200)
	a := s.anchors(t, path)[c.Id]
	placed(t, a, 0, 2)
	if a.Resolved || a.ResolvedBy != nil || a.SourceVersion != 1 {
		t.Fatal("restoring content mutated resolution or selector")
	}
	s.exec(t, `UPDATE memberships SET role='viewer' WHERE user_id=$1`, s.editor)
	expect(t, resolve(s.editor, "reopen", false), 403)
	s.exec(t, `UPDATE memberships SET role='member' WHERE user_id=$1`, s.editor)
	expect(t, s.send(s.editor, "DELETE", path, "delete", api.ExpectedVersion{ExpectedVersion: 4}), 200)
	expect(t, resolve(s.viewer, "resolve", true), 404)
	expect(t, s.send(s.viewer, "POST", path+"/inline-comments", "add", in), 404)
}
