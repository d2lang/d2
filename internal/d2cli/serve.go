package d2cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	stdlog "log"
	"math"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/d2lang/util-go/cmdlog"
	"github.com/d2lang/util-go/go2"
	"github.com/d2lang/util-go/xhttp"
	"github.com/d2lang/util-go/xmain"
	"github.com/d2lang/util-go/xos"

	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/d2renderers/d2fonts"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/d2themes/d2themescatalog"
	"github.com/d2lang/d2/internal/d2layoutfeatures"
	"github.com/d2lang/d2/internal/imageasset"
	"github.com/d2lang/d2/internal/netpolicy"
	"github.com/d2lang/d2/internal/urlenc"
	"github.com/d2lang/d2/lib/localfile"
)

const (
	maxServeScriptBytes    int64 = 16 << 20
	maxServeOutputBytes    int   = 64 << 20
	maxServeASCIICells     int   = 1 << 20
	maxServeTimeoutSeconds int64 = 600
	serveWriteTimeoutGrace       = 15 * time.Second
)

var errServeOutputTooLarge = errors.New("rendered output exceeds server size limit")

type serveModeKey struct{}

type serveModeState struct {
	allowSystemFonts bool
}

func withServeMode(ctx context.Context, allowSystemFonts bool) context.Context {
	return context.WithValue(ctx, serveModeKey{}, serveModeState{allowSystemFonts: allowSystemFonts})
}

func isServeMode(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	_, ok := ctx.Value(serveModeKey{}).(serveModeState)
	return ok
}

func serveAllowSystemFonts(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	st, ok := ctx.Value(serveModeKey{}).(serveModeState)
	return ok && st.allowSystemFonts
}

type serveOpts struct {
	host            string
	port            string
	layout          *string
	renderOpts      d2svg.RenderOpts
	animateInterval *int64
	animateDuration *int64
	bundle          bool
	forceAppendix   *bool
	fontFamily      *d2fonts.FontFamily
	monoFontFamily  *d2fonts.FontFamily
	asciiMode       string
	target          string
	requestTimeout  time.Duration
	allowLocalFiles bool
}

type diagramServer struct {
	ctx             context.Context
	ms              *xmain.State
	localFiles      localfile.Policy
	layout          *string
	renderOpts      d2svg.RenderOpts
	animateInterval *int64
	animateDuration *int64
	bundle          bool
	forceAppendix   *bool
	fontFamily      *d2fonts.FontFamily
	monoFontFamily  *d2fonts.FontFamily
	asciiMode       string
	target          string
	requestTimeout  time.Duration
	allowLocalFiles bool
	maxOutputBytes  int
	semOnce         sync.Once
	sem             chan struct{}
}

func (s *diagramServer) acquireSlot(ctx context.Context) (func(), error) {
	s.semOnce.Do(func() {
		if s.sem == nil {
			s.sem = make(chan struct{}, max(2, runtime.GOMAXPROCS(0)))
		}
	})
	select {
	case s.sem <- struct{}{}:
		return func() { <-s.sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type serveRequest struct {
	script          string
	ext             exportExtension
	layout          *string
	renderOpts      d2svg.RenderOpts
	animateInterval *int64
	animateDuration *int64
	bundle          bool
	forceAppendix   *bool
	asciiMode       string
	boardPath       []string
	noChildren      bool
}

type memWriteCloser struct {
	buf      *bytes.Buffer
	maxBytes int
}

func (m *memWriteCloser) Write(p []byte) (int, error) {
	if m.maxBytes > 0 && m.buf.Len()+len(p) > m.maxBytes {
		return 0, errServeOutputTooLarge
	}
	return m.buf.Write(p)
}

func (m *memWriteCloser) Close() error {
	return nil
}

type httpStatusError struct {
	status int
	err    error
}

func (e *httpStatusError) Error() string {
	return e.err.Error()
}

func (e *httpStatusError) Unwrap() error {
	return e.err
}

func badRequestError(msg string, args ...any) error {
	return &httpStatusError{
		status: http.StatusBadRequest,
		err:    fmt.Errorf(msg, args...),
	}
}

func serveCmd(ctx context.Context, ms *xmain.State, opts serveOpts) error {
	if len(ms.Opts.Flags.Args()) > 1 {
		return xmain.UsageErrorf("serve subcommand accepts no arguments")
	}

	localFiles := localfile.Policy{}
	if opts.allowLocalFiles {
		localFiles = localFilesFromContext(ctx)
	}

	l, err := net.Listen("tcp", net.JoinHostPort(opts.host, opts.port))
	if err != nil {
		return err
	}
	ms.Log.Success.Printf("listening on http://%s", l.Addr())

	timeout := opts.requestTimeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	srv := &diagramServer{
		ctx:             ctx,
		ms:              ms,
		localFiles:      localFiles,
		layout:          opts.layout,
		renderOpts:      opts.renderOpts,
		animateInterval: opts.animateInterval,
		animateDuration: opts.animateDuration,
		bundle:          opts.bundle,
		forceAppendix:   opts.forceAppendix,
		fontFamily:      opts.fontFamily,
		monoFontFamily:  opts.monoFontFamily,
		asciiMode:       opts.asciiMode,
		target:          opts.target,
		requestTimeout:  timeout,
		allowLocalFiles: opts.allowLocalFiles,
		maxOutputBytes:  maxServeOutputBytes,
	}

	s := newServeHTTPServer(ms.Log, srv.loggingMiddleware(srv.handler()), timeout)
	return xhttp.Serve(ctx, 30*time.Second, s, l)
}

func newServeHTTPServer(logger *cmdlog.Logger, h http.Handler, requestTimeout time.Duration) *http.Server {
	if requestTimeout <= 0 {
		requestTimeout = 2 * time.Minute
	}
	var errWriter io.Writer = io.Discard
	if logger != nil && logger.Warn != nil {
		errWriter = logger.Warn.Writer()
	}
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      requestTimeout + serveWriteTimeoutGrace,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
		ErrorLog:          stdlog.New(errWriter, "", 0),
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status  int
	written bool
}

func (r *statusRecorder) WriteHeader(code int) {
	if !r.written {
		r.status = code
		r.written = true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	if !r.written {
		r.status = http.StatusOK
		r.written = true
	}
	return r.ResponseWriter.Write(p)
}

func (s *diagramServer) loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			if pv := recover(); pv != nil {
				if !rec.written {
					http.Error(rec, "internal server error", http.StatusInternalServerError)
				}
				if s.ms != nil && s.ms.Log != nil {
					s.ms.Log.Error.Printf("panic serving %s %s: %v", r.Method, r.URL.Path, pv)
				}
				return
			}
			if s.ms != nil && s.ms.Log != nil && rec.written {
				// Log Path only (not RawQuery) so ?script=... payloads are never dumped to logs.
				s.ms.Log.Info.Printf("%s %s %d %s", r.Method, r.URL.Path, rec.status, time.Since(start).Round(time.Millisecond))
			}
		}()
		next.ServeHTTP(rec, r)
	})
}

func (s *diagramServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("/render/", s.handleRender)
	return mux
}

func (s *diagramServer) handleRender(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if s.allowLocalFiles {
		w.Header().Set("Cache-Control", "no-store")
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	formatName := strings.TrimPrefix(r.URL.Path, "/render/")
	if formatName == "" || strings.Contains(formatName, "/") {
		http.NotFound(w, r)
		return
	}
	ext, ok := parseServeFormat(formatName)
	if !ok {
		http.NotFound(w, r)
		return
	}

	req, err := s.parseRenderRequest(w, r, ext)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		var statusErr *httpStatusError
		if errors.As(err, &statusErr) {
			http.Error(w, statusErr.Error(), statusErr.status)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	out, err := s.render(r.Context(), req)
	if err != nil {
		if s.ctx != nil && s.ctx.Err() != nil {
			http.Error(w, "server shutting down", http.StatusServiceUnavailable)
			return
		}
		if r.Context().Err() != nil {
			return
		}
		status := classifyServeRenderError(err)
		http.Error(w, err.Error(), status)
		return
	}

	w.Header().Set("Content-Type", contentTypeForExtension(req.ext))
	if req.ext == SVG {
		if req.bundle {
			w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; font-src data:; img-src data:; script-src 'none'")
		} else {
			w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; font-src data:; img-src data: https: http:; script-src 'none'")
		}
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

func parseServeFormat(name string) (exportExtension, bool) {
	switch strings.ToLower(name) {
	case "svg":
		return SVG, true
	case "png":
		return PNG, true
	case "txt", "ascii":
		return TXT, true
	case "gif":
		return GIF, true
	case "apng":
		return APNG, true
	case "pdf":
		return PDF, true
	case "pptx":
		return PPTX, true
	default:
		return "", false
	}
}

func contentTypeForExtension(ext exportExtension) string {
	switch ext {
	case SVG:
		return "image/svg+xml; charset=utf-8"
	case PNG:
		return "image/png"
	case TXT:
		return "text/plain; charset=utf-8"
	case GIF:
		return "image/gif"
	case APNG:
		return "image/apng"
	case PDF:
		return "application/pdf"
	case PPTX:
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	default:
		return "application/octet-stream"
	}
}

func (s *diagramServer) parseRenderRequest(w http.ResponseWriter, r *http.Request, baseExt exportExtension) (serveRequest, error) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return serveRequest{}, badRequestError("invalid query string: %v", err)
	}
	var script string
	if query.Has("script") {
		decoded, err := urlenc.Decode(query.Get("script"))
		if err != nil {
			return serveRequest{}, badRequestError("invalid script parameter: %v", err)
		}
		script = decoded
	} else if r.Method == http.MethodPost {
		limited := http.MaxBytesReader(w, r.Body, maxServeScriptBytes)
		body, err := io.ReadAll(limited)
		if err != nil {
			return serveRequest{}, err
		}
		script = string(body)
	} else {
		return serveRequest{}, badRequestError("missing script query parameter")
	}

	ext := baseExt
	if query.Has("ascii") {
		ascii, err := parseBoolQuery(query, "ascii")
		if err != nil {
			return serveRequest{}, err
		}
		if ascii && ext == SVG {
			ext = TXT
		}
	}

	renderOpts := s.renderOpts

	layout := s.layout
	if query.Has("layout") {
		v := strings.TrimSpace(query.Get("layout"))
		if v == "" {
			layout = nil
		} else {
			if msg := d2layoutfeatures.RemovedMessage(v); msg != "" {
				return serveRequest{}, badRequestError("%s", msg)
			}
			if !isBuiltinLayout(v) {
				return serveRequest{}, badRequestError("unsupported layout engine %q", v)
			}
			layout = go2.Pointer(strings.ToLower(v))
		}
	}

	if query.Has("theme") {
		theme, err := d2themescatalog.Resolve(query.Get("theme"))
		if err != nil {
			return serveRequest{}, badRequestError("invalid theme parameter: %v", err)
		}
		renderOpts.ThemeID = go2.Pointer(theme.ID)
	}

	if query.Has("dark-theme") {
		raw := query.Get("dark-theme")
		if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id == -1 {
			renderOpts.DarkThemeID = nil
		} else {
			theme, err := d2themescatalog.Resolve(raw)
			if err != nil {
				return serveRequest{}, badRequestError("invalid dark-theme parameter: %v", err)
			}
			renderOpts.DarkThemeID = go2.Pointer(theme.ID)
		}
	}
	if !ext.supportsDarkTheme() {
		renderOpts.DarkThemeID = nil
	}

	if query.Has("sketch") {
		v, err := parseBoolQuery(query, "sketch")
		if err != nil {
			return serveRequest{}, err
		}
		renderOpts.Sketch = &v
	}
	if query.Has("pad") {
		v, err := parseInt64Query(query, "pad")
		if err != nil {
			return serveRequest{}, err
		}
		renderOpts.Pad = &v
	}
	if query.Has("center") {
		v, err := parseBoolQuery(query, "center")
		if err != nil {
			return serveRequest{}, err
		}
		renderOpts.Center = &v
	}
	if query.Has("scale") {
		v, err := parseFloat64Query(query, "scale")
		if err != nil {
			return serveRequest{}, err
		}
		renderOpts.Scale = &v
	}
	if query.Has("no-xml-tag") {
		v, err := parseBoolQuery(query, "no-xml-tag")
		if err != nil {
			return serveRequest{}, err
		}
		renderOpts.NoXMLTag = &v
	}
	if query.Has("salt") {
		v := query.Get("salt")
		renderOpts.Salt = &v
	}
	if query.Has("omit-version") {
		v, err := parseBoolQuery(query, "omit-version")
		if err != nil {
			return serveRequest{}, err
		}
		renderOpts.OmitVersion = &v
	}
	if query.Has("title") {
		renderOpts.Title = query.Get("title")
	}
	if query.Has("description") {
		renderOpts.Description = query.Get("description")
	}
	if query.Has("animate-progress") {
		v, err := parseBoolQuery(query, "animate-progress")
		if err != nil {
			return serveRequest{}, err
		}
		renderOpts.AnimateProgress = &v
	}
	if query.Has("animate-progress-color") {
		v := query.Get("animate-progress-color")
		if v != "" {
			if err := d2target.ValidateAnimateProgressColor(v); err != nil {
				return serveRequest{}, badRequestError("invalid animate-progress-color parameter: %v", err)
			}
		}
		renderOpts.AnimateProgressColor = v
	}

	bundle := s.bundle
	if query.Has("bundle") {
		v, err := parseBoolQuery(query, "bundle")
		if err != nil {
			return serveRequest{}, err
		}
		bundle = v
	}

	forceAppendix := s.forceAppendix
	if query.Has("force-appendix") {
		v, err := parseBoolQuery(query, "force-appendix")
		if err != nil {
			return serveRequest{}, err
		}
		forceAppendix = &v
	}

	animateInterval := s.animateInterval
	if query.Has("animate-interval") {
		v, err := parseInt64Query(query, "animate-interval")
		if err != nil {
			return serveRequest{}, err
		}
		animateInterval = &v
	} else if !ext.supportsAnimation() {
		animateInterval = nil
	}
	if animateInterval != nil {
		if err := validateAnimateInterval(*animateInterval, ext); err != nil {
			return serveRequest{}, badRequestError("%v", err)
		}
	}

	animateDuration := s.animateDuration
	if query.Has("animate-duration") {
		v, err := parseInt64Query(query, "animate-duration")
		if err != nil {
			return serveRequest{}, err
		}
		if v < 0 || v > d2target.MaxTweenDurationMS {
			return serveRequest{}, badRequestError("animate-duration must be between 0 and %d milliseconds", d2target.MaxTweenDurationMS)
		}
		animateDuration = &v
	}

	asciiMode := s.asciiMode
	if query.Has("ascii-mode") {
		v := strings.ToLower(query.Get("ascii-mode"))
		if v != "standard" && v != "extended" {
			return serveRequest{}, badRequestError("invalid ascii-mode %q: expected \"standard\" or \"extended\"", v)
		}
		asciiMode = v
	}

	target := s.target
	if query.Has("target") {
		target = query.Get("target")
	}
	boardPath, noChildren, err := parseTarget(target)
	if err != nil {
		return serveRequest{}, badRequestError("%v", err)
	}

	return serveRequest{
		script:          script,
		ext:             ext,
		layout:          layout,
		renderOpts:      renderOpts,
		animateInterval: animateInterval,
		animateDuration: animateDuration,
		bundle:          bundle,
		forceAppendix:   forceAppendix,
		asciiMode:       asciiMode,
		boardPath:       boardPath,
		noChildren:      noChildren,
	}, nil
}

func (s *diagramServer) render(reqCtx context.Context, req serveRequest) ([]byte, error) {
	ctx := reqCtx
	if ctx == nil {
		ctx = s.ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = withServeMode(withNoLSP(withLocalFiles(ctx, s.localFiles)), s.allowLocalFiles)

	timeout := s.requestTimeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	release, err := s.acquireSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	maxOut := s.maxOutputBytes
	if maxOut <= 0 {
		maxOut = maxServeOutputBytes
	}
	var out bytes.Buffer
	baseMS := s.ms
	if baseMS == nil {
		baseMS = &xmain.State{}
	}
	env := baseMS.Env
	if env == nil {
		env = xos.NewEnv(nil)
	}
	logger := baseMS.Log
	if logger == nil {
		logger = cmdlog.New(env, io.Discard)
	}
	opts := baseMS.Opts
	if opts == nil {
		opts = xmain.NewOpts(env, nil)
		populateLayoutOpts(&xmain.State{Opts: opts})
	}
	reqMS := &xmain.State{
		Name:   baseMS.Name,
		Stdin:  strings.NewReader(req.script),
		Stdout: &memWriteCloser{buf: &out, maxBytes: maxOut},
		Stderr: baseMS.Stderr,
		Log:    logger,
		Env:    env,
		Opts:   opts,
		PWD:    baseMS.PWD,
	}

	renderOpts := req.renderOpts
	_, _, err = compile(
		ctx,
		reqMS,
		s.localFiles,
		req.layout,
		&renderOpts,
		s.fontFamily,
		s.monoFontFamily,
		req.animateInterval,
		req.animateDuration,
		videoOptions{},
		"-",
		"-",
		req.boardPath,
		req.noChildren,
		req.bundle,
		req.forceAppendix,
		req.ext,
		req.asciiMode,
		nil,
	)
	if err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func parseBoolQuery(q url.Values, name string) (bool, error) {
	v, err := strconv.ParseBool(q.Get(name))
	if err != nil {
		return false, badRequestError("invalid %s parameter %q", name, q.Get(name))
	}
	return v, nil
}

func parseInt64Query(q url.Values, name string) (int64, error) {
	v, err := strconv.ParseInt(q.Get(name), 10, 64)
	if err != nil {
		return 0, badRequestError("invalid %s parameter %q", name, q.Get(name))
	}
	return v, nil
}

func parseFloat64Query(q url.Values, name string) (float64, error) {
	v, err := strconv.ParseFloat(q.Get(name), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, badRequestError("invalid %s parameter %q", name, q.Get(name))
	}
	return v, nil
}

func classifyServeRenderError(err error) int {
	if errors.Is(err, context.DeadlineExceeded) {
		return http.StatusGatewayTimeout
	}
	if errors.Is(err, errServeOutputTooLarge) {
		return http.StatusRequestEntityTooLarge
	}
	var parseErr *d2parser.ParseError
	if errors.As(err, &parseErr) || errors.Is(err, localfile.ErrDenied) || errors.Is(err, netpolicy.ErrBlockedAddress) {
		return http.StatusBadRequest
	}
	var limitErr *imageasset.LimitError
	if errors.As(err, &limitErr) {
		return http.StatusBadRequest
	}
	var usageErr xmain.UsageError
	if errors.As(err, &usageErr) {
		return http.StatusBadRequest
	}
	msg := err.Error()
	if isDiagramExpansionLimit(msg) {
		return http.StatusBadRequest
	}
	for _, clientHint := range []string{
		"local-file access is disabled",
		"render target",
		"multiboard output cannot be written to stdout",
		"not a supported",
		"is not supported by",
		"animate-interval",
		"text canvas exceeds limit",
		"layout invariant violated: Dimensions w:",
		"produces invalid SVG dimensions",
		"outside the supported range",
		`, but layout engine "`,
		"requires TALA",
		"exceeds safe limit of",
		"d2raster: frame ",
		"d2raster: scanline work ",
		"-pixel dimension limit",
		"frame pixels exceed",
		"exceeds the video export limit",
		"-frame limit",
		"cumulative-pixel limit",
		"duration limit",
		"grid exceeds ",
		"actors in sequence diagrams",
	} {
		if strings.Contains(msg, clientHint) {
			return http.StatusBadRequest
		}
	}
	return http.StatusInternalServerError
}
