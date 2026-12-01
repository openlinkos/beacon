package web

import (
	"io/fs"
	"net/http"
	"path"
)

const workspaceRoot = "static/workspace/"

// The release build copies the independent frontend bundle into the embed FS
// before compiling Beacon. Development Go builds can run without that bundle.
func registerWorkspaceFiles(mux *http.ServeMux, files fs.FS) {
	index, err := fs.ReadFile(files, workspaceRoot+"index.html")
	if err != nil {
		return
	}
	entry := func(w http.ResponseWriter, _ *http.Request) {
		headers(w)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	}
	// Every address in the console is the console's: a page that is not there says so, with the sidebar
	// and a way back, rather than a bare 404 with no way on.
	mux.HandleFunc("GET /workspace/", entry)
	// A Send's link opens outside the console (the vault area's public page); its key stays in the
	// fragment, which never reaches Beacon.
	mux.HandleFunc("GET /send/{id}", entry)
	mux.HandleFunc("GET /workspace/assets/{file}", func(w http.ResponseWriter, _ *http.Request) { notFound(w) })
	assets, _ := fs.ReadDir(files, workspaceRoot+"assets")
	for _, asset := range assets {
		if asset.IsDir() {
			continue
		}
		var contentType string
		switch path.Ext(asset.Name()) {
		case ".js":
			contentType = "text/javascript; charset=utf-8"
		case ".css":
			contentType = "text/css; charset=utf-8"
		default:
			continue
		}
		// Only the files discovered in the embedded build have serving routes.
		filename := asset.Name()
		mux.HandleFunc("GET /workspace/assets/"+filename, func(w http.ResponseWriter, _ *http.Request) {
			data, err := fs.ReadFile(files, workspaceRoot+"assets/"+filename)
			if err != nil {
				notFound(w)
				return
			}
			headers(w)
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			_, _ = w.Write(data)
		})
	}
}
