package gowa

import (
	"net/http"
	"strings"
)

// media serves captured files. Applications can send anything, so a file must never run as a page
// on Wapit's own origin.
func (s *Server) media(w http.ResponseWriter, r *http.Request) {
	header := w.Header()
	header.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	header.Set("X-Content-Type-Options", "nosniff")

	http.ServeFile(&inlineMedia{ResponseWriter: w}, r, s.store.MediaPath(r.PathValue("file")))
}

// inlineMedia offers everything but images, audio and video as a download.
type inlineMedia struct {
	http.ResponseWriter
	started bool
}

func (w *inlineMedia) WriteHeader(status int) {
	if !w.started {
		w.started = true
		kind, _, _ := strings.Cut(w.Header().Get("Content-Type"), "/")
		if kind != "image" && kind != "audio" && kind != "video" && status < 300 {
			w.Header().Set("Content-Disposition", "attachment")
		}
	}
	w.ResponseWriter.WriteHeader(status)
}
