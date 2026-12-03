package kb

import "testing"

func TestProjectOwnerConfirmation(t *testing.T) {
	e := editEngine(t)
	slug, err := e.Apply(KindProject, "archive", Update{Name: "Archive"})
	if err != nil {
		t.Fatal(err)
	}
	stale, _ := e.Store.Project(slug)
	if stale.OwnerManaged {
		t.Fatal("background project appeared in the owner's list")
	}
	id, err := e.ApplyUser(KindProject, slug, UserUpdate{ManageProject: true})
	if err != nil || id != slug {
		t.Fatalf("confirmation: %s, %v", id, err)
	}
	if err := e.Store.PutProject(stale); err != nil {
		t.Fatal(err)
	}
	row := e.List(KindProject, "")[0]
	if !row.OwnerManaged || row.ID != slug {
		t.Fatalf("stale background write lost confirmation: %+v", row)
	}
	if _, err := e.ApplyUser(KindProject, "gone", UserUpdate{ManageProject: true}); err == nil {
		t.Fatal("confirmation recreated missing project")
	}
	manual, err := e.ApplyUser(KindProject, "manual", UserUpdate{Update: Update{Name: "Manual"}, ManageNewProject: true})
	if err != nil {
		t.Fatal(err)
	}
	p, _ := e.Store.Project(manual)
	if !p.OwnerManaged || !protectedProject(p) {
		t.Fatal("new owner project must survive automatic organization")
	}
	if _, err := e.ApplyUser(KindProject, slug, UserUpdate{Update: Update{MergeInto: manual}}); err != nil {
		t.Fatal(err)
	}
	rows := e.List(KindProject, "")
	if len(rows) != 1 || rows[0].ID != manual || len(rows[0].MergedProjectIDs) != 1 || rows[0].MergedProjectIDs[0] != slug {
		t.Fatalf("merged project membership: %+v", rows)
	}
}
