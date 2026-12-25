package d2cli

import (
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

// The files of the watch page are answered as http.FileServer answered them,
// except that they come without the headers for ranges and revalidation: a
// request for a part of a file gets all of it.
func TestWatchStaticFilesMatchFileServer(t *testing.T) {
	t.Parallel()

	embedded, err := fs.Sub(staticFS, "static")
	if err != nil {
		t.Fatal(err)
	}
	for name, mode := range map[string]struct {
		files fs.FS
		want  http.Handler
	}{
		"embedded": {staticFS, http.FileServer(http.FS(embedded))},
		"dev":      {os.DirFS("."), http.FileServer(http.Dir("static"))},
	} {
		w := &watcher{staticFiles: mode.files}
		got, want := http.NewServeMux(), http.NewServeMux()
		got.HandleFunc("/static/", w.handleStatic)
		want.Handle("/static/", http.StripPrefix("/static", mode.want))
		for path, status := range map[string]int{
			"/static/favicon.ico":        http.StatusOK,
			"/static/favicon-err.ico":    http.StatusOK,
			"/static/watch.css":          http.StatusOK,
			"/static/watch.js?v=1":       http.StatusOK,
			"/static/missing":            http.StatusNotFound,
			"/static/static/watch.js":    http.StatusNotFound,
			"/static/%2e%2e%2fwatch.go":  http.StatusNotFound,
			"/static/..%5cwatch.go":      http.StatusNotFound,
			"/static/../watch.go":        http.StatusTemporaryRedirect,
			"/static/%2e%2e/watch.go":    http.StatusNotFound,
			"/static//watch.js":          http.StatusTemporaryRedirect,
			"/static/../static/watch.js": http.StatusTemporaryRedirect,
		} {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				r := httptest.NewRequest(method, "http://localhost"+path, nil)
				a, b := httptest.NewRecorder(), httptest.NewRecorder()
				want.ServeHTTP(b, r)
				r.Header.Set("Range", "bytes=1-2")
				got.ServeHTTP(a, r)
				b.Header().Del("Accept-Ranges")
				b.Header().Del("Last-Modified") // sent in dev mode only
				if x, y := fmt.Sprint(a.Code, a.Header()), fmt.Sprint(b.Code, b.Header()); x != y || a.Code != status || a.Body.String() != b.Body.String() {
					t.Errorf("%s: %s %s: %s and %d bytes, want %s and %d bytes", name, method, path, x, a.Body.Len(), y, b.Body.Len())
				}
			}
		}
	}
}
