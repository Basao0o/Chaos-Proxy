package dashboard

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var distFS embed.FS

// NewHandler returns an http.Handler serving the embedded React SPA mounted at prefix (e.g. "/__chaos/ui/").
func NewHandler(prefix string) http.Handler {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		return http.NotFoundHandler()
	}
	fileServer := http.FileServer(http.FS(sub))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		relPath := strings.TrimPrefix(r.URL.Path, prefix)
		relPath = strings.TrimPrefix(relPath, "/")

		if relPath != "" {
			clean := path.Clean(relPath)
			if _, statErr := fs.Stat(sub, clean); statErr != nil {
				// SPA client-side routing fallback to index.html.
				r2 := r.Clone(r.Context())
				r2.URL.Path = "/"
				fileServer.ServeHTTP(w, r2)
				return
			}
		}

		r2 := r.Clone(r.Context())
		r2.URL.Path = "/" + relPath
		fileServer.ServeHTTP(w, r2)
	})
}
