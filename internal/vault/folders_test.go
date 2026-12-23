package vault

import (
	"slices"
	"strings"
	"testing"
)

func (e *env) folderNames(fs []Folder) []string {
	e.t.Helper()
	var out []string
	for _, f := range fs {
		out = append(out, f.Name)
	}
	slices.Sort(out)
	return out
}

func TestNestedFolders(t *testing.T) {
	e := newEnv(t)
	mk := func(name string) Folder {
		t.Helper()
		f, err := e.v.CreateFolder(e.ctx, e.bob, "console", name)
		if err != nil {
			t.Fatalf("%q: %v", name, err)
		}
		return f
	}
	work := mk("Work")
	clients := mk(" Work / Clients ")
	acme := mk("Work/Clients/Acme")
	workshop := mk("Workshop")
	mk("Home")
	if clients.Name != "Work/Clients" || acme.Name != "Work/Clients/Acme" {
		t.Fatalf("names are tidied: %q %q", clients.Name, acme.Name)
	}
	for _, bad := range []string{"Work//Clients", "/Work", "Work/", " / ", strings.Repeat("a/", 10) + "a", strings.Repeat("x", 101), "Work/" + strings.Repeat("x", 101)} {
		if _, err := e.v.CreateFolder(e.ctx, e.bob, "console", bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := e.v.CreateFolder(e.ctx, e.bob, "console", strings.Repeat("a/", 9)+"a"); err != nil {
		t.Errorf("ten levels: %v", err)
	}
	it := e.login(e.bob, "Acme portal")
	if _, err := e.v.UpdateItem(e.ctx, e.bob, "console", it.ID, ItemInput{FolderID: &acme.ID}); err != nil {
		t.Fatal(err)
	}
	// alice's folder of the same name is hers alone
	alices, err := e.v.CreateFolder(e.ctx, e.alice, "console", "Work")
	if err != nil {
		t.Fatal(err)
	}

	// Renaming a folder renames those inside it, and only those.
	if f, err := e.v.RenameFolder(e.ctx, e.bob, "console", work.ID, "Job"); err != nil || f.Name != "Job" {
		t.Fatalf("rename: %+v %v", f, err)
	}
	fs, _ := e.v.Folders(e.bob)
	if got := strings.Join(e.folderNames(fs), ","); !strings.HasPrefix(got, "Home,Job,Job/Clients,Job/Clients/Acme,Workshop") {
		t.Fatalf("after renaming Work: %s", got)
	}
	if mine, _ := e.v.Folders(e.alice); len(mine) != 1 || mine[0].Name != "Work" || mine[0].ID != alices.ID {
		t.Fatalf("alice's folders: %+v", mine)
	}
	// moving a folder elsewhere takes what is inside it along; its items stay filed
	if _, err := e.v.RenameFolder(e.ctx, e.bob, "console", clients.ID, "Archive / Clients"); err != nil {
		t.Fatal(err)
	}
	fs, _ = e.v.Folders(e.bob)
	for _, f := range fs {
		switch f.ID {
		case acme.ID:
			if f.Name != "Archive/Clients/Acme" || f.Items != 1 {
				t.Errorf("Acme: %+v", f)
			}
		case workshop.ID:
			if f.Name != "Workshop" {
				t.Errorf("Workshop moved: %+v", f)
			}
		}
	}
	if got, _ := e.v.Get(e.bob, it.ID); got.FolderID != acme.ID {
		t.Errorf("the item left its folder: %+v", got)
	}
	if a := e.actions(acme.ID); len(a) != 3 || !hasAction(a[:1], "vault.folder.rename") || !hasAction(a[1:2], "vault.folder.rename") || hasAction(a, "Acme") {
		t.Errorf("the nested folder's records: %v", a)
	}
	// a rename that would nest a folder too deep changes nothing
	_, err = e.v.RenameFolder(e.ctx, e.bob, "console", clients.ID, strings.Repeat("d/", 9)+"Clients")
	want(t, err, ErrInput, "a rename nesting Acme eleven deep")
	if fs, _ := e.v.Folders(e.bob); !slices.ContainsFunc(fs, func(f Folder) bool { return f.Name == "Archive/Clients" }) {
		t.Errorf("the refused rename changed something: %v", e.folderNames(fs))
	}
	// Deleting a folder leaves those inside it, under their whole names.
	if err := e.v.DeleteFolder(e.ctx, e.bob, "console", clients.ID); err != nil {
		t.Fatal(err)
	}
	fs, _ = e.v.Folders(e.bob)
	if !slices.ContainsFunc(fs, func(f Folder) bool { return f.ID == acme.ID && f.Name == "Archive/Clients/Acme" }) {
		t.Errorf("Acme went with its parent: %v", e.folderNames(fs))
	}

	// An import makes nested folders by name.
	csv := "folder,favorite,type,name,login_uri,login_username,login_password\nTravel / Air,,login,Airline,https://air.example.com,bob,pw-air-1\n"
	if _, err := e.v.Import(e.ctx, e.bob, "console", ImportInput{Format: FormatBitwardenCSV, Content: csv}, false); err != nil {
		t.Fatal(err)
	}
	if fs, _ := e.v.Folders(e.bob); !slices.ContainsFunc(fs, func(f Folder) bool { return f.Name == "Travel/Air" && f.Items == 1 }) {
		t.Errorf("imported: %v", e.folderNames(fs))
	}
}
