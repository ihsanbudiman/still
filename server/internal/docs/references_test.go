package docs_test

import (
	"reflect"
	"testing"

	"still/internal/api"
	"still/internal/richtext"
)

func TestVersionImagesAndLiveIssueLinks(t *testing.T) {
	s := setup(t)
	d := s.create(t, "Linked", nil, richtext.Plain("Blank"))
	path := "/docs/" + d.Id
	image := s.id(t, `INSERT INTO attachments(workspace_id,project_id,doc_id,name,media_type,size,image,digest,object_key,state,cleanup_at,author_id)
		VALUES ($1,$2,$3,'test.png','image/png',1,true,repeat('x',32)::bytea,'synthetic','ready',NULL,$4) RETURNING id`, s.workspace, s.project, d.Id, s.editor)
	issue := s.id(t, `INSERT INTO issues(workspace_id,project_id,number,title,column_id,reporter_id,rank)
		SELECT $1,$2,1,'Example',id,$3,1 FROM columns WHERE project_id=$2 AND category='done' LIMIT 1 RETURNING id`, s.workspace, s.project, s.editor)
	s.exec(t, `INSERT INTO doc_issue_refs(project_id,doc_id,issue_id,origin) VALUES ($1,$2,$3,'manual')`, s.project, d.Id, issue)
	atom := func(kind, id string) any {
		return map[string]any{"type": kind, "attrs": map[string]any{"id": id}}
	}
	body := api.RichText{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{
		atom("privateImage", image), atom("issueChip", issue), atom("issueChip", issue), atom("mention", s.viewer),
	}}}}
	save := func(id, key string, version int64, content api.RichText) response {
		return s.send(s.editor, "PUT", "/docs/"+id, key, api.SaveDocInput{ExpectedVersion: version, Title: d.Title, Body: content})
	}
	unrelated := s.create(t, "Separate", nil, richtext.Plain("Blank"))
	expect(t, save(unrelated.Id, "wrong-target", 1, body), 404)
	expect(t, save(d.Id, "insert", 1, body), 200)
	get := func(id string) api.DocDetail {
		t.Helper()
		return decode[api.DocDetail](t, s.get("/docs/"+id), 200)
	}
	linked := get(d.Id)
	if linked.PlainText != "\uFFFC\uFFFC\uFFFC\uFFFC" || len(linked.Issues) != 1 || !linked.Issues[0].Done || !linked.Issues[0].Manual || !linked.Issues[0].Embedded || linked.Issues[0].Issue.Key != "DC-1" {
		t.Fatal("issue sources were not combined or live status was lost")
	}
	duplicate := func() response {
		return s.send(s.editor, "POST", path+"/duplicate", "copy", api.ExpectedVersion{ExpectedVersion: 2})
	}
	copyPage := decode[api.DocSummary](t, duplicate(), 201)
	if copyPage.Title != "Linked (copy)" || copyPage.Version != 1 || copyPage.Id == d.Id || !reflect.DeepEqual(get(copyPage.Id).Body, body) {
		t.Fatal("duplicate was not an independent snapshot")
	}
	expect(t, save(d.Id, "clear", 2, richtext.Plain("No chips")), 200)
	if links := get(d.Id).Issues; len(links) != 1 || links[0].Embedded || !links[0].Manual {
		t.Fatal("clearing the body must not remove manual links")
	}
	s.exec(t, `UPDATE issues SET title='Renamed issue' WHERE id=$1`, issue)
	preview := func(version string) []api.IssueRef {
		return decode[api.DocRevision](t, s.get(path+"/version?version="+version), 200).Issues
	}
	if refs := preview("2"); len(refs) != 1 || refs[0].Title != "Renamed issue" || refs[0].Id != issue {
		t.Fatalf("version chips: %+v", refs)
	}
	if refs := preview("3"); refs == nil || len(refs) != 0 {
		t.Fatal("manual links should not create chips in past bodies")
	}
	s.exec(t, `UPDATE issues SET column_id=(SELECT id FROM columns WHERE project_id=$1 AND category='todo' LIMIT 1) WHERE id=$2`, s.project, issue)
	expect(t, s.send(s.editor, "POST", path+"/restore", "restore", api.RestoreDocInput{SourceVersion: 2, ExpectedVersion: 3}), 200)
	if links := get(d.Id).Issues; len(links) != 1 || !links[0].Embedded || !links[0].Manual || links[0].Done {
		t.Fatal("restore did not rebuild links with current completion state")
	}
	var count int
	err := s.db.QueryRow(t.Context(), `SELECT count(*) FROM attachment_refs WHERE attachment_id=$1 AND
		((doc_id=$2 AND doc_version IN (2,4)) OR (doc_id=$3 AND doc_version=1))`, image, d.Id, copyPage.Id).Scan(&count)
	if err != nil || count != 3 {
		t.Fatalf("image bindings = %d, err = %v", count, err)
	}
	s.exec(t, `UPDATE issues SET deleted_at=now() WHERE id=$1`, issue)
	if len(get(d.Id).Issues) != 0 {
		t.Fatal("deleted issue leaked into document links")
	}
	if len(preview("2")) != 0 {
		t.Fatal("deleted issue leaked into a version preview")
	}
	loose := s.id(t, `INSERT INTO attachments(workspace_id,project_id,doc_id,name,media_type,size,image,digest,object_key,state,cleanup_at,author_id)
		VALUES ($1,$2,$3,'loose.txt','text/plain',1,false,repeat('y',32)::bytea,'loose','ready',NULL,$4) RETURNING id`, s.workspace, s.project, d.Id, s.editor)
	expect(t, s.send(s.editor, "DELETE", path, "delete", api.ExpectedVersion{ExpectedVersion: 4}), 200)
	if state := s.id(t, `SELECT state FROM attachments WHERE id=$1 AND cleanup_at IS NOT NULL`, loose); state != "deleting" {
		t.Fatalf("unreferenced file state = %s", state)
	}
	if state := s.id(t, `SELECT state FROM attachments WHERE id=$1 AND cleanup_at IS NULL`, image); state != "ready" {
		t.Fatalf("referenced file state = %s", state)
	}
	expect(t, duplicate(), 404)
	// A duplicate keeps its own file binding after the source is deleted;
	// retained chips stay invisible while the issue is deleted.
	expect(t, save(copyPage.Id, "retained", 1, body), 200)
	if len(get(copyPage.Id).Issues) != 0 {
		t.Fatal("save resurrected a hidden issue")
	}
}

func TestStoryBlockFollowsItsIssue(t *testing.T) {
	s := setup(t)
	insert := `INSERT INTO issues(workspace_id,project_id,number,title,type,column_id,reporter_id,rank)
		SELECT $1,$2,1,'Release','epic',id,$3,1 FROM columns WHERE project_id=$2 LIMIT 1 RETURNING id`
	epic := s.id(t, insert, s.workspace, s.project, s.editor)
	block := func(id string) api.RichText {
		return api.RichText{"type": "doc", "content": []any{
			map[string]any{"type": "issueChildren", "attrs": map[string]any{"id": id}},
			map[string]any{"type": "paragraph"},
		}}
	}
	d := s.create(t, "Release notes", nil, block(epic))
	path := "/docs/" + d.Id
	refs := func() []api.DocIssue {
		t.Helper()
		return decode[api.DocDetail](t, s.get(path), 200).Issues
	}
	if got := refs(); len(got) != 1 || !got[0].Embedded || got[0].Issue.Id != epic {
		t.Fatalf("story reference: %+v", got)
	}
	preview := decode[api.DocRevision](t, s.get(path+"/version?version=1"), 200)
	if len(preview.Issues) != 1 || preview.Issues[0].Id != epic {
		t.Fatal("version preview lost its story")
	}
	unknown := api.SaveDocInput{ExpectedVersion: 1, Title: d.Title, Body: block("d23ee71b-da6a-4516-9080-b5da352daaff")}
	expect(t, s.send(s.editor, "PUT", path, "unknown", unknown), 404)
	s.exec(t, `UPDATE issues SET deleted_at=now() WHERE id=$1`, epic)
	if len(refs()) != 0 {
		t.Fatal("deleted story is still visible")
	}
	expect(t, s.send(s.editor, "PUT", path, "keep", api.SaveDocInput{ExpectedVersion: 1, Title: "Renamed", Body: block(epic)}), 200)
	s.exec(t, `UPDATE issues SET deleted_at=NULL WHERE id=$1`, epic)
	if len(refs()) != 1 {
		t.Fatal("restored story did not return")
	}
}
