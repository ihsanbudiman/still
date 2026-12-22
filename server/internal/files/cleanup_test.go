package files

import (
	"context"
	"errors"
	"testing"
)

func (s *site) cleanup(want bool) {
	s.t.Helper()
	worked, err := cleanupOne(s.t.Context(), s.pool, s.store)
	if err != nil || worked != want {
		s.t.Fatalf("cleanup: worked=%v, error=%v", worked, err)
	}
}

// This would time out if the outstanding transfer were holding the project
// lock. Check for leaked read snapshots too, including during GET and DELETE.
func (s *site) duringTransfer() {
	s.t.Helper()
	if s.pool.Stat().AcquiredConns() != 0 {
		s.t.Fatal("storage call held a database connection")
	}
	s.exec(`UPDATE projects SET revision=revision+1`)
}

func TestReauthorizeAfterStorageIO(t *testing.T) {
	s := setup(t)
	data := []byte("text")
	s.store.put = func() error {
		s.duringTransfer()
		s.exec(`UPDATE memberships SET role='viewer' WHERE user_id=(SELECT id FROM users WHERE name='owner')`)
		return nil
	}
	s.upload(s.issue, "transfer", "test.txt", data, 403)
	s.exec(`UPDATE memberships SET role='member' WHERE user_id=(SELECT id FROM users WHERE name='owner')`)
	s.store.put = func() error {
		s.duringTransfer()
		s.exec(`UPDATE issues SET deleted_at=now()`)
		return nil
	}
	s.upload(s.issue, "transfer", "test.txt", data, 404)
	s.exec(`UPDATE issues SET deleted_at=NULL`)
	s.check(`SELECT count(*)=2 AND bool_and(state='staged') AND NOT EXISTS (SELECT FROM idempotency_keys) FROM attachments`)
	s.store.put = nil
	a := s.upload(s.issue, "transfer", "test.txt", data, 201)
	path := "/api/v1/attachments/" + a.Id
	s.store.get = func() error {
		s.duringTransfer()
		s.exec(`UPDATE projects SET visibility='private'`)
		return nil
	}
	s.request("viewer", "GET", path+"/content", "", 404)
	s.exec(`UPDATE projects SET visibility='workspace'`)
	s.store.get = func() error { return errors.New("private failure") }
	s.request("viewer", "GET", path+"/content", "", 503)
	s.request("owner", "DELETE", path, "remove", 200)
	s.store.remove = func() error {
		s.duringTransfer()
		s.request("viewer", "GET", path+"/content", "", 404)
		return nil
	}
	s.cleanup(true)
	s.cleanup(false)
	s.check(`SELECT count(*)=2 FROM attachments WHERE state='staged'`)
}

func TestPutCreatesObjectAfterCleanup(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
	}{
		{"success", 404},
		{"uncertain", 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := setup(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s.store.put = func() error {
				s.duringTransfer()
				if len(s.store.objects) != 0 {
					t.Fatal("object already exists before cleanup")
				}
				s.exec(`UPDATE attachments SET cleanup_at=now()-interval '1 second'`)
				s.cleanup(true)
				s.check(`SELECT NOT EXISTS (SELECT FROM attachments)`)
				if tc.status == 503 {
					cancel() // Compensation must outlive the disconnected client.
					return context.Canceled
				}
				return nil
			}
			data := []byte("private")
			r := multipartRequest(t, s.issue, "note.txt", "", data, false)
			s.send("owner", "upload", r.WithContext(ctx), tc.status)
			if len(s.store.objects) != 1 {
				t.Fatal("missing late object")
			}
			s.check(`SELECT state='staged' AND attempts>0 AND cleanup_at>now()
				AND NOT EXISTS (SELECT FROM idempotency_keys) FROM attachments`)
			s.cleanup(false)

			// Retrying publishes a different stage. Neither replay nor the
			// compensating delete may affect that published object.
			s.store.put = nil
			a := s.upload(s.issue, "upload", "note.txt", data, 201)
			if s.upload(s.issue, "upload", "note.txt", data, 201) != a || s.store.puts != 2 {
				t.Fatal("retry was not replayed")
			}
			s.exec(`UPDATE attachments SET cleanup_at=now()-interval '1 second' WHERE state='staged'`)
			s.cleanup(true)
			s.cleanup(false)
			if len(s.store.objects) != 1 || s.store.deletes != 2 {
				t.Fatal("late object was not cleaned up")
			}
			s.request("viewer", "GET", "/api/v1/attachments/"+a.Id+"/content", "", 200)
			s.check(`SELECT count(*)=1 AND bool_and(state='ready') FROM attachments`)
		})
	}
}

func TestAbandonedStageLeaseRecovery(t *testing.T) {
	s := setup(t)
	// Simulate a suspended uploader resuming after a cleanup worker claimed
	// its expired stage. The lease renewal must not reopen publication.
	var stale lease
	s.store.put = func() error {
		s.exec(`UPDATE attachments SET cleanup_at=now()-interval '1 second'`)
		var err error
		stale, err = claim(t.Context(), s.pool)
		return err
	}
	s.upload(s.doc, "upload", "note.txt", []byte("private"), 404)
	s.check(`SELECT state='staged' AND attempts=2 AND cleanup_at>now() FROM attachments`)
	if err := stale.remove(t.Context(), s.pool, s.store); err != nil || s.store.deletes != 0 {
		t.Fatal("late PUT did not invalidate the lease")
	}
	s.exec(`UPDATE attachments SET cleanup_at=now()-interval '1 second'`)
	s.cleanup(true)
	s.store.deletes = 0

	// PUT can succeed remotely even when the client never gets a response.
	s.store.put = func() error { s.duringTransfer(); return errors.New("private failure") }
	s.upload(s.doc, "upload", "note.txt", []byte("private"), 503)
	s.cleanup(false)
	expire := func() { s.exec(`UPDATE attachments SET cleanup_at=now()-interval '1 second' WHERE state='staged'`) }
	expire()
	first, err := claim(t.Context(), s.pool)
	if err != nil {
		t.Fatal(err)
	}
	s.request("viewer", "GET", "/api/v1/attachments/"+first.id+"/content", "", 404)
	s.cleanup(false)
	expire()
	s.store.remove = func() error { s.duringTransfer(); return errors.New("private failure") }
	s.cleanup(true)
	s.check(`SELECT state='staged' AND attempts=3 AND cleanup_at>now() AND cleanup_at<=now()+interval '1 hour' FROM attachments`)
	s.cleanup(false)
	s.store.remove = nil
	if err := first.remove(t.Context(), s.pool, s.store); err != nil || s.store.deletes != 1 {
		t.Fatal("stale lease deleted storage")
	}
	expire()
	current, err := claim(t.Context(), s.pool)
	if err != nil {
		t.Fatal(err)
	}
	// Defensive recheck even if another writer violated the ready-only rule.
	s.exec(`INSERT INTO attachment_refs(project_id,attachment_id,doc_id,doc_version) SELECT project_id,id,doc_id,1 FROM attachments`)
	if err := current.remove(t.Context(), s.pool, s.store); err != nil || s.store.deletes != 1 {
		t.Fatal("leased deletion ignored a retained reference")
	}
	expire()
	s.cleanup(false)
	s.exec(`DELETE FROM attachment_refs`)
	s.cleanup(true)
	if len(s.store.objects) != 0 || s.store.deletes != 2 {
		t.Fatal("orphaned object")
	}
	s.check(`SELECT NOT EXISTS(SELECT FROM attachments)`)
}
