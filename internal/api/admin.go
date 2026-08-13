package api

import (
	"net/http"

	"fileservice/internal/api/webui"
)

// adminUI serves the embedded React admin console.
//
// The console page itself is public so a browser can load it directly;
// every API call it makes carries the admin token, which keeps all
// management operations authenticated.
func (s *Server) adminUI(w http.ResponseWriter, r *http.Request) {
	fsys := webui.Dist()
	if r.URL.Path == "/admin" || r.URL.Path == "/admin/" || r.URL.Path == "/admin/index.html" {
		http.ServeFileFS(w, r, fsys, "index.html")
		return
	}
	http.StripPrefix("/admin", http.FileServerFS(fsys)).ServeHTTP(w, r)
}
