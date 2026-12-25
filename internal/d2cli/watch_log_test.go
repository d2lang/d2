package d2cli

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"golang.org/x/text/message"

	"github.com/d2lang/util-go/cmdlog"
	"github.com/d2lang/util-go/xhttp"
	"github.com/d2lang/util-go/xos"
)

// The watch server logs and answers exactly as it did through xhttp.Log.
func TestLogWatchRequestsMatchesXhttp(t *testing.T) {
	t.Parallel()

	english := message.NewPrinter(message.MatchLanguage("en"))
	for _, n := range []int{0, 7, 999, 1000, 1001, 99999, 123456, 1000000, 1234567890} {
		if got, want := groupThousands(n), english.Sprint(n); got != want {
			t.Errorf("groupThousands(%d) = %q, want %q", n, got, want)
		}
	}

	durations := regexp.MustCompile(` [0-9.]+(ns|µs|ms|s)\b`)
	stacks := regexp.MustCompile(`(?s)goroutine .*`)
	run := func(path string, wrap func(*cmdlog.Logger, http.Handler) http.Handler) string {
		var logs bytes.Buffer
		clog := cmdlog.New(xos.NewEnv(nil), &logs)
		m := http.NewServeMux()
		m.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) { w.Write(make([]byte, 1234567)) })
		m.HandleFunc("/status/", func(w http.ResponseWriter, r *http.Request) {
			var status int
			fmt.Sscanf(r.URL.Path, "/status/%d", &status)
			w.WriteHeader(status)
			io.WriteString(w, "body")
		})
		m.HandleFunc("/none", func(w http.ResponseWriter, r *http.Request) {})
		m.HandleFunc("/panic", func(w http.ResponseWriter, r *http.Request) { panic("boom") })
		m.HandleFunc("/hijack", func(w http.ResponseWriter, r *http.Request) {
			c, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer c.Close()
			io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok")
		})
		m.Handle("/error", xhttp.HandlerFuncAdapter{Log: clog, Func: func(w http.ResponseWriter, r *http.Request) error {
			return xhttp.Errorf(http.StatusServiceUnavailable, "down", "shutting down")
		}})
		m.Handle("/late-error", xhttp.HandlerFuncAdapter{Log: clog, Func: func(w http.ResponseWriter, r *http.Request) error {
			io.WriteString(w, "written")
			return xhttp.Errorf(http.StatusBadRequest, "bad", "too late")
		}})

		logged, done := wrap(clog, m), make(chan struct{}, 1)
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			logged.ServeHTTP(w, r)
			done <- struct{}{}
		}))
		defer s.Close()
		resp, err := s.Client().Get(s.URL + path)
		if err != nil {
			t.Fatal(path, err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(path, err)
		}
		<-done
		resp.Header.Del("Date")
		text := stacks.ReplaceAllString(durations.ReplaceAllString(logs.String(), " DUR"), "STACK")
		return fmt.Sprintf("%s %v %d bytes %.80q\n%s", resp.Status, resp.Header, len(body), body, text)
	}
	for _, path := range []string{"/ok?a=b", "/status/204", "/status/302", "/status/404", "/status/503", "/missing", "/none", "/panic", "/hijack", "/error", "/late-error"} {
		got, want := run(path, logWatchRequests), run(path, xhttp.Log)
		if got != want {
			t.Errorf("%s:\n%s\nwant\n%s", path, got, want)
		}
	}
}
