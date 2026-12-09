package vault

import (
	"archive/zip"
	"bytes"
	"errors"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Bitwarden's export with attachments: a zip of data.json, its unencrypted JSON export, and under
// attachments/ a folder of each item's files. Bitwarden names an item's folder after the item, with
// each of / \ > < : " | ? * made "_" and runs of "_" made one; a later item of the same name has
// "_1", "_2"… after it, counting only the items that have attachments. Older exports named the folder
// by the item's id. Each file becomes an attachment of its item, sealed as an upload is and within
// the limits an upload has (importAs).

// importFile is an attachment an import adds to its item.
type importFile struct {
	path string // in the zip, to name it in a problem
	name string
	data []byte
	// Written before the import's transaction, as an upload is (writeImportFiles):
	id   string
	key  []byte // sealed under the vault's key
	part string // the file being written, until the transaction names it
}

func parseBitwardenImport(content, password string) ([]importRecord, []ImportProblem, error) {
	zr, isZip, err := openZip(content)
	if err != nil {
		return nil, nil, err
	}
	if !isZip {
		return parseBitwardenJSON([]byte(content), password)
	}
	// data.json is at the top of the zip; one a level down (unpacked and zipped again) is read too.
	var data *zip.File
	for _, f := range zr.File {
		if path.Base(f.Name) == "data.json" && !f.FileInfo().IsDir() && (data == nil || strings.Count(f.Name, "/") < strings.Count(data.Name, "/")) {
			data = f
		}
	}
	if data == nil {
		return nil, nil, inputErr("the zip file is not Bitwarden's export with attachments: it holds no data.json")
	}
	raw, err := readZipped(data, MaxImport)
	if err != nil {
		return nil, nil, err
	}
	recs, problems, err := parseBitwardenJSON(raw, password)
	if err != nil {
		return nil, nil, err
	}
	root := strings.TrimSuffix(data.Name, "data.json") + "attachments/"
	var files []*zip.File
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, root) && !f.FileInfo().IsDir() {
			files = append(files, f)
		}
	}
	problems = append(problems, attachZipped(recs, root, files, len(raw))...)
	return recs, problems, nil
}

// bwFolderName is the name Bitwarden's export gives an item's folder of attachments.
func bwFolderName(name string) string {
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\><:"|?*`, r) {
			return '_'
		}
		return r
	}, name)
	for strings.Contains(name, "__") {
		name = strings.ReplaceAll(name, "__", "_")
	}
	return name
}

// attachZipped gives each record the files of its folder under root; read is how much of the zip has
// been read already. A file that matches no item, or more than one, is a problem, and so is one
// beyond what an import reads.
func attachZipped(recs []importRecord, root string, files []*zip.File, read int) []ImportProblem {
	var problems []ImportProblem
	dirs := map[string][]*zip.File{}
	for _, f := range files {
		dir, name, ok := strings.Cut(strings.TrimPrefix(f.Name, root), "/")
		if !ok || dir == "" || name == "" || strings.Contains(name, "/") {
			problems = append(problems, ImportProblem{Name: f.Name, Message: "an attachment was left out: it is not in an item's folder"})
			continue
		}
		dirs[dir] = append(dirs[dir], f)
	}
	byID, byName := map[string]int{}, map[string][]int{}
	for i, r := range recs {
		if r.source != "" {
			byID[r.source] = i
		}
		n := bwFolderName(str(r.in.Name))
		byName[n] = append(byName[n], i)
	}
	owner := map[string]int{}
	for dir := range dirs {
		if i, ok := byID[dir]; ok {
			owner[dir] = i
		}
	}
	for _, base := range slices.Sorted(maps.Keys(byName)) {
		items := byName[base]
		// Items of one name have their folders numbered in the file's order, counting only those with
		// attachments: which folder is whose is known when each of them has one.
		names := []string{base}
		for j := 1; j < len(items); j++ {
			names = append(names, base+"_"+strconv.Itoa(j))
		}
		known := true
		for _, n := range names {
			if _, ok := dirs[n]; !ok {
				known = false
			} else if _, taken := owner[n]; taken {
				known = false
			}
		}
		if known {
			for j, n := range names {
				owner[n] = items[j]
			}
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(dirs)) {
		i, ok := owner[dir]
		if !ok {
			msg := "the attachments in this folder were left out: no item in data.json has its name"
			base := dir
			if i := strings.LastIndex(dir, "_"); i > 0 && len(byName[dir]) == 0 {
				if _, err := strconv.Atoi(dir[i+1:]); err == nil {
					base = dir[:i]
				}
			}
			if len(byName[base]) > 1 {
				msg = "the attachments in this folder were left out: several items have its name, and which one it is cannot be told"
			}
			problems = append(problems, ImportProblem{Name: root + dir + "/", Message: msg})
			continue
		}
		r := &recs[i]
		for _, f := range dirs[dir] {
			name, err := attachmentName(path.Base(f.Name))
			switch {
			case err != nil:
				problems = append(problems, ImportProblem{Name: f.Name, Message: "an attachment was left out: its name is longer than 255 characters"})
				continue
			case len(r.files) >= maxAttachments:
				problems = append(problems, ImportProblem{Name: f.Name, Message: "an attachment was left out: an item has at most 100 attachments"})
				continue
			}
			// What is unpacked stays within what an import reads, however many files the zip holds.
			var b []byte
			err = errZipTooBig
			if limit := min(MaxImport, 2*MaxImport-read); limit > 0 {
				if b, err = readZipped(f, limit); errors.Is(err, errZipTooBig) {
					read += limit // what was unpacked of it counts
				}
			}
			if err != nil {
				problems = append(problems, ImportProblem{Name: f.Name, Message: "an attachment was left out: " + err.Error()})
				continue
			}
			read += len(b)
			r.files = append(r.files, importFile{path: f.Name, name: name, data: b})
		}
	}
	return problems
}

// fitFiles leaves out the attachments larger than one may be.
func (s *Service) fitFiles(recs []importRecord) []ImportProblem {
	limit, _ := s.AttachmentLimits()
	var problems []ImportProblem
	for i := range recs {
		recs[i].files = slices.DeleteFunc(recs[i].files, func(f importFile) bool {
			if int64(len(f.data)) <= limit {
				return false
			}
			problems = append(problems, ImportProblem{Name: f.path, Message: "an attachment was left out: it is larger than an attachment may be"})
			return true
		})
	}
	return problems
}

// fitVault leaves out the attachments beyond what the vault of owner (a person's, or "" for the
// collections) may hold, as an upload's limit would.
func (st *state) fitVault(owner string, recs []importRecord) []ImportProblem {
	_, limit := st.s.AttachmentLimits()
	if limit <= 0 {
		return nil
	}
	used := st.usage(owner)
	var problems []ImportProblem
	for i := range recs {
		recs[i].files = slices.DeleteFunc(recs[i].files, func(f importFile) bool {
			if used+int64(len(f.data)) <= limit {
				used += int64(len(f.data))
				return false
			}
			problems = append(problems, ImportProblem{Name: f.path, Message: "an attachment was left out: the vault's attachments would hold more than they may"})
			return true
		})
	}
	return problems
}

// writeImportFiles encrypts each record's attachments into files beside the others, as an upload does,
// under the item's id it chooses for the record; it returns the files' paths, written or begun.
func (s *Service) writeImportFiles(recs []importRecord) ([]string, error) {
	var written []string
	for i := range recs {
		r := &recs[i]
		if len(r.files) == 0 {
			continue
		}
		r.id = newID()
		if err := os.MkdirAll(s.itemDir(r.id), 0o700); err != nil {
			s.d.Log.Error("cannot make the attachments directory", "err", err)
			return written, ErrState
		}
		for j := range r.files {
			f := &r.files[j]
			f.id = newID()
			final := s.filePath(r.id, f.id)
			f.part = final + partSuffix
			written = append(written, final)
			_, key, err := s.writeFile(f.part, r.id, f.id, bytes.NewReader(f.data))
			if err != nil {
				return written, err
			}
			f.key = key
		}
	}
	return written, nil
}

// nameImportFiles gives the files of the attachments the import keeps their names, within its
// transaction.
func (s *Service) nameImportFiles(recs []importRecord) error {
	for _, r := range recs {
		for _, f := range r.files {
			if err := os.Rename(f.part, s.filePath(r.id, f.id)); err != nil {
				s.d.Log.Error("cannot keep an attachment's file", "err", err)
				return ErrState
			}
		}
	}
	return nil
}

// dropImportFiles removes the files an import wrote and did not name, and with all the ones it named
// too: it did not commit.
func dropImportFiles(written []string, all bool) {
	dirs := map[string]bool{}
	for _, final := range written {
		_ = os.Remove(final + partSuffix)
		if all {
			_ = os.Remove(final)
		}
		dirs[filepath.Dir(final)] = true
	}
	for dir := range dirs {
		if all {
			_ = os.Remove(dir) // only when empty
		} else {
			syncDir(dir)
		}
	}
}
