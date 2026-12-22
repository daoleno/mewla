package friendsvc

import (
	"compress/gzip"
	"net/http"
	"strings"
)

// compressed gzips the JSON answers of reads for clients that take it (Go's
// own client always does). A page of posts is several times the first window
// of a new or rested connection, so on a long route plain JSON costs whole
// round trips more.
func compressed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasPrefix(r.URL.Path, apiPrefix+"/") || !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Add("Vary", "Accept-Encoding")
		out := gzip.NewWriter(w)
		defer out.Close()
		next.ServeHTTP(&gzipWriter{ResponseWriter: w, out: out}, r)
	})
}

type gzipWriter struct {
	http.ResponseWriter
	out *gzip.Writer
}

func (w *gzipWriter) Write(data []byte) (int, error) { return w.out.Write(data) }
