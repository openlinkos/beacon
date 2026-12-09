package vault

import (
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// bitwardenZip is Bitwarden's export with attachments: data.json, and each item's files in a folder
// named after the item (a second of the same name with _1), or by its id in older exports.
func bitwardenZip(t *testing.T) string {
	t.Helper()
	return zipOf(t, map[string]string{
		"data.json":                                                 sample(t, "bitwarden_zip/data.json"),
		"attachments/Example Mail/codes.txt":                        "code-1\ncode-2\n",
		"attachments/Lease_ flat 2/lease.pdf":                       "%PDF-1.4 lease",
		"attachments/Router/backup.cfg":                             "router one",
		"attachments/Router_1/backup.cfg":                           "router two",
		"attachments/3f0c2b8e-6c1d-4f7a-8a55-1c2d3e4f5a07/door.jpg": "JPEG door",
		"attachments/Example Shop/receipt.pdf":                      "%PDF-1.4 receipt", // two items have the name
		"attachments/Nobody/x.txt":                                  "no item",
		"attachments/stray.txt":                                     "in no item's folder",
	})
}

func TestImportBitwardenZip(t *testing.T) {
	in := ImportInput{Format: FormatBitwardenJSON, Content: bitwardenZip(t)}
	recs, problems, err := parseImport(in)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range recs {
		line := str(r.in.Name)
		for _, f := range r.files {
			line += " " + f.name + "=" + string(f.data)
		}
		got = append(got, line)
	}
	want := []string{"Example Mail codes.txt=code-1\ncode-2\n", "Lease: flat 2 lease.pdf=%PDF-1.4 lease", "Router backup.cfg=router one",
		"Router backup.cfg=router two", "Example Shop", "Example Shop", "Office door door.jpg=JPEG door"}
	if !slices.Equal(got, want) {
		t.Fatalf("records:\n%q\nwant\n%q", got, want)
	}
	var said []string
	for _, p := range problems {
		said = append(said, p.Name+": "+p.Message)
	}
	if len(said) != 3 || !strings.Contains(said[0], "attachments/stray.txt: an attachment was left out: it is not in an item's folder") ||
		!strings.Contains(said[1], "attachments/Example Shop/: the attachments in this folder were left out: several items have its name") ||
		!strings.Contains(said[2], "attachments/Nobody/: the attachments in this folder were left out: no item in data.json has its name") {
		t.Fatalf("problems: %q", said)
	}

	e := newEnv(t)
	pre, err := e.v.Import(e.ctx, e.bob, "console", in, true)
	if err != nil || pre.Total != 7 || pre.Attachments != 5 || len(pre.Problems) != 3 {
		t.Fatalf("preview: %+v %v", pre, err)
	}
	if files := attachmentFiles(t, e); len(files) != 0 {
		t.Fatalf("a preview wrote %v", files)
	}

	done, err := e.v.Import(e.ctx, e.bob, "console", in, false)
	if err != nil || done.Imported != 7 || done.Attachments != 5 {
		t.Fatalf("import: %+v %v", done, err)
	}
	items, _ := e.v.List(e.bob, Filter{})
	files := 0
	for _, it := range items {
		atts, err := e.v.Attachments(e.bob, it.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range atts {
			body, err := e.download(e.bob, it.ID, a.ID, "")
			if err != nil {
				t.Fatal(err)
			}
			files++
			switch it.Name + "/" + a.Name {
			case "Example Mail/codes.txt", "Lease: flat 2/lease.pdf", "Office door/door.jpg":
			case "Router/backup.cfg":
				if string(body) != "router one" && string(body) != "router two" || a.Size != int64(len(body)) {
					t.Errorf("router: %q", body)
				}
				continue
			default:
				t.Errorf("an attachment on the wrong item: %s/%s", it.Name, a.Name)
			}
			if a.Size != int64(len(body)) || a.UploadedBy != "bob" {
				t.Errorf("%s: %+v", a.Name, a)
			}
		}
	}
	if files != 5 || len(attachmentFiles(t, e)) != 5 {
		t.Fatalf("%d attachments, files %v", files, attachmentFiles(t, e))
	}
	if !hasAction(e.actions(""), "vault.import bitwarden_json: 7 items, 5 attachments") {
		t.Errorf("audit: %v", e.actions(""))
	}

	// The limits an upload has: a file larger than one may be, and a vault that would hold too much.
	e2 := newEnv(t)
	e2.v.SetAttachmentLimits(12, 25)
	done, err = e2.v.Import(e2.ctx, e2.bob, "console", in, false)
	if err != nil || done.Imported != 7 || done.Attachments != 2 || len(done.Problems) != 6 {
		t.Fatalf("limits: %+v %v", done, err)
	}
	if left := attachmentFiles(t, e2); len(left) != 2 {
		t.Fatalf("files left: %v", left)
	}

	// A plain data.json is read as before, and a zip without one is refused.
	if recs, _, err := parseImport(ImportInput{Format: FormatBitwardenJSON, Content: sample(t, "bitwarden_zip/data.json")}); err != nil || len(recs) != 7 {
		t.Fatal(len(recs), err)
	}
	if _, _, err := parseImport(ImportInput{Format: FormatBitwardenJSON, Content: zipOf(t, map[string]string{"export.data": "{}"})}); err == nil {
		t.Fatal("a zip without data.json was read")
	}
}

// attachmentFiles lists the files under the attachments directory.
func attachmentFiles(t *testing.T, e *env) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(e.v.d.AttachmentDir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, path)
		}
		return nil
	})
	return out
}

// TestImportBitwardenZipUnpacksWithinLimit: however many files a zip holds, no more of it is unpacked
// than an import reads, and the files beyond that are left out as problems.
func TestImportBitwardenZipUnpacksWithinLimit(t *testing.T) {
	big := strings.Repeat("\x00", MaxImport/2+1)
	files := map[string]string{
		"data.json": `{"encrypted":false,"folders":[],"items":[{"id":"b1","type":2,"name":"Big","secureNote":{"type":0}}]}`,
	}
	for _, n := range []string{"1", "2", "3", "4", "5"} {
		files["attachments/Big/"+n+".bin"] = big
	}
	recs, problems, err := parseImport(ImportInput{Format: FormatBitwardenJSON, Content: zipOf(t, files)})
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || len(recs[0].files) != 3 || len(problems) != 2 {
		t.Fatalf("files %d, problems %+v", len(recs[0].files), problems)
	}
	for _, p := range problems {
		if !strings.Contains(p.Message, "holds more than the vault imports at once") {
			t.Fatalf("problem: %+v", p)
		}
	}
}
