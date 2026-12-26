package d2cli

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"runtime/debug"
	"strconv"
	"time"

	"github.com/d2lang/util-go/cmdlog"
	"github.com/d2lang/util-go/xhttp"
)

// watchResponse records what a handler wrote for the log. The error responses
// of xhttp.HandlerFuncAdapter look at Written and the websocket needs Hijack.
type watchResponse struct {
	statusRecorder
	length int
}

func (w *watchResponse) Write(p []byte) (int, error) {
	w.length += len(p)
	return w.statusRecorder.Write(p)
}

func (w *watchResponse) Written() bool {
	return w.written
}

func (w *watchResponse) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("underlying response writer does not implement http.Hijacker: %T", w.ResponseWriter)
	}
	return hj.Hijack()
}

// logWatchRequests logs like xhttp.Log, which would link the number and plural
// tables of golang.org/x/text to print the response length.
func logWatchRequests(clog *cmdlog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				clog.Error.Printf("caught panic: %#v\n%s", rec, debug.Stack())
				xhttp.JSON(clog, w, http.StatusInternalServerError, map[string]any{
					"error": http.StatusText(http.StatusInternalServerError),
				})
			}
		}()

		rw := &watchResponse{statusRecorder: statusRecorder{ResponseWriter: w}}
		start := time.Now()
		next.ServeHTTP(rw, r)
		dur := time.Since(start)
		if !rw.written {
			if _, err := w.Write(nil); errors.Is(err, http.ErrHijacked) {
				clog.Success.Printf("%s %s %v: hijacked", r.Method, r.URL, dur)
			} else {
				clog.Warn.Printf("%s %s %v: no response written", r.Method, r.URL, dur)
			}
			return
		}

		var logger *log.Logger
		switch rw.status / 100 {
		case 1, 2:
			logger = clog.Success
		case 3:
			logger = clog.Info
		case 4:
			logger = clog.Warn
		default:
			logger = clog.Error
		}
		logger.Printf("%s %s %d %sB %v", r.Method, r.URL, rw.status, groupThousands(rw.length), dur)
	})
}

// groupThousands writes a length with English digit grouping, as in 12,345.
func groupThousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
