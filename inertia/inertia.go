package inertia

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"maps"
	"net/http"
	"strings"
	"sync"
)

// Inertia manages Inertia.js page rendering, asset versioning, shared props
// and template helpers, protocol middleware, and optional SSR.
type Inertia struct {
	url          string
	rootTemplate string
	fs           fs.FS

	mu             sync.RWMutex
	version        string
	encryptHistory bool
	sharedProps    Props
	sharedViewData map[string]any
	sharedFuncMap  template.FuncMap
	ssrURL         string
	ssrClient      *http.Client
}

// New creates an Inertia manager configured with base url, rootTemplate path,
// asset version, and an optional fs.FS (such as embed.FS) for loading templates.
func New(url, rootTemplate, version string, files ...fs.FS) *Inertia {
	var fsys fs.FS
	if len(files) > 0 && files[0] != nil {
		fsys = files[0]
	}

	return &Inertia{
		url:            strings.TrimRight(url, "/"),
		rootTemplate:   rootTemplate,
		fs:             fsys,
		version:        version,
		sharedProps:    make(Props),
		sharedViewData: make(map[string]any),
		sharedFuncMap:  make(template.FuncMap),
	}
}

// ShareProp registers a property globally across all rendered pages.
func (i *Inertia) ShareProp(key string, val any) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.sharedProps[key] = val
}

// ShareViewData registers a global variable available to the root HTML template.
func (i *Inertia) ShareViewData(key string, val any) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.sharedViewData[key] = val
}

// ShareFunc registers a custom template function for the root HTML template.
func (i *Inertia) ShareFunc(key string, fn any) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.sharedFuncMap[key] = fn
}

// EnableSSR enables Server-Side Rendering against url using an optional
// *http.Client (defaulting to a 30s timeout client).
func (i *Inertia) EnableSSR(url string, clients ...*http.Client) {
	client := &http.Client{Timeout: DefaultSSRTimeout}
	if len(clients) > 0 && clients[0] != nil {
		client = clients[0]
	}

	i.mu.Lock()
	defer i.mu.Unlock()
	i.ssrURL = url
	i.ssrClient = client
}

// EnableSSRWithDefault enables Server-Side Rendering using DefaultSSRURL and
// an optional *http.Client.
func (i *Inertia) EnableSSRWithDefault(clients ...*http.Client) {
	i.EnableSSR(DefaultSSRURL, clients...)
}

// SetEncryptHistory sets the manager-wide default for encrypting browser history.
func (i *Inertia) SetEncryptHistory(encrypt bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.encryptHistory = encrypt
}

// SetVersion updates the asset version string checked by Middleware and sent in pages.
func (i *Inertia) SetVersion(version string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.version = version
}

// Version returns the current asset version string.
func (i *Inertia) Version() string {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.version
}

// WithProp attaches a request-scoped prop to ctx.
func (i *Inertia) WithProp(ctx context.Context, key string, val any) context.Context {
	return setContextMap(ctx, ctxPropsKey, key, val)
}

// WithViewData attaches a request-scoped variable for the root HTML template.
func (i *Inertia) WithViewData(ctx context.Context, key string, val any) context.Context {
	return setContextMap(ctx, ctxViewDataKey, key, val)
}

// WithOptionalProp attaches an optional prop to ctx.
func (i *Inertia) WithOptionalProp(ctx context.Context, key string, val any) context.Context {
	return setContextMap[any](ctx, ctxPropsKey, key, Optional(val))
}

// WithAlwaysProp attaches an always-included prop to ctx.
func (i *Inertia) WithAlwaysProp(ctx context.Context, key string, val any) context.Context {
	return setContextMap[any](ctx, ctxPropsKey, key, Always(val))
}

// WithDeferredProp attaches a deferred prop to ctx under group (default "default").
func (i *Inertia) WithDeferredProp(ctx context.Context, key string, val any, group ...string) context.Context {
	return setContextMap[any](ctx, ctxPropsKey, key, Defer(val, group...))
}

// WithRescuedDeferredProp attaches a deferred prop to ctx that rescues
// evaluation errors into rescuedProps during partial reloads.
func (i *Inertia) WithRescuedDeferredProp(ctx context.Context, key string, val any, group ...string) context.Context {
	return setContextMap[any](ctx, ctxPropsKey, key, RescuedDefer(val, group...))
}

// WithMergeProp attaches an append-merged prop to ctx.
func (i *Inertia) WithMergeProp(ctx context.Context, key string, val any, opts ...MergeOption) context.Context {
	return setContextMap[any](ctx, ctxPropsKey, key, Merge(val, opts...))
}

// WithDeepMergeProp attaches a deeply merged prop to ctx.
func (i *Inertia) WithDeepMergeProp(ctx context.Context, key string, val any, opts ...MergeOption) context.Context {
	return setContextMap[any](ctx, ctxPropsKey, key, DeepMerge(val, opts...))
}

// WithPrependProp attaches a prepend-merged prop to ctx.
func (i *Inertia) WithPrependProp(ctx context.Context, key string, val any, opts ...MergeOption) context.Context {
	return setContextMap[any](ctx, ctxPropsKey, key, Prepend(val, opts...))
}

// WithScrollProp attaches scroll metadata to the prop at key in ctx.
func (i *Inertia) WithScrollProp(ctx context.Context, key string, meta ScrollMetadata) context.Context {
	return setContextMap(ctx, ctxScrollKey, key, meta)
}

// WithOnceProp attaches a once-cached prop to ctx.
func (i *Inertia) WithOnceProp(ctx context.Context, key string, val any, opts ...OnceOption) context.Context {
	return setContextMap[any](ctx, ctxPropsKey, key, Once(val, opts...))
}

// WithOnce marks the prop at key (shared, context, or inline) as a once prop.
func (i *Inertia) WithOnce(ctx context.Context, key string, opts ...OnceOption) context.Context {
	return setContextMap(ctx, ctxOnceKey, key, buildOnceConfig(opts...))
}

// WithErrorProp attaches a validation error entry to ctx under the "errors"
// prop (scoped by X-Inertia-Error-Bag if present).
func (i *Inertia) WithErrorProp(ctx context.Context, key string, val any) context.Context {
	return setContextMap(ctx, ctxErrorsKey, key, val)
}

// WithFlash attaches transient flash data to ctx.
func (i *Inertia) WithFlash(ctx context.Context, key string, val any) context.Context {
	return setContextMap(ctx, ctxFlashKey, key, val)
}

// WithClearHistory requests that the client clear its history state on render.
func (i *Inertia) WithClearHistory(ctx context.Context, clear bool) context.Context {
	return context.WithValue(ctx, ctxClearHistoryKey, clear)
}

// WithEncryptHistory overrides history encryption for this request.
func (i *Inertia) WithEncryptHistory(ctx context.Context, encrypt bool) context.Context {
	return context.WithValue(ctx, ctxEncryptHistoryKey, encrypt)
}

// WithPreserveFragment instructs the client to preserve the URL fragment.
func (i *Inertia) WithPreserveFragment(ctx context.Context, preserve bool) context.Context {
	return context.WithValue(ctx, ctxPreserveFragmentKey, preserve)
}

// WithRootTemplate overrides the root HTML template path for this request.
func (i *Inertia) WithRootTemplate(ctx context.Context, rootTemplate string) context.Context {
	return context.WithValue(ctx, ctxRootTemplateKey, rootTemplate)
}

// Middleware handles Inertia protocol version conflicts (returning 409 Conflict
// with X-Inertia-Location on GET version mismatches), maps 302 redirects to 303
// See Other for PUT/PATCH/DELETE Inertia requests, and falls back to Back on
// empty responses.
func (i *Inertia) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !IsInertiaRequest(r) {
			next.ServeHTTP(w, r)
			return
		}

		if r.Method == http.MethodGet && r.Header.Get(HeaderVersion) != i.Version() {
			addVaryHeader(w.Header(), HeaderInertia)
			w.Header().Set(HeaderLocation, i.locationURL(r.URL.RequestURI()))
			w.WriteHeader(http.StatusConflict)
			return
		}

		mw := &middlewareWriter{
			ResponseWriter: w,
			method:         r.Method,
		}

		next.ServeHTTP(mw, r)

		if !mw.wroteHeader {
			i.Back(w, r)
		}
	})
}

type middlewareWriter struct {
	http.ResponseWriter
	method      string
	wroteHeader bool
}

func (mw *middlewareWriter) WriteHeader(code int) {
	if !mw.wroteHeader {
		mw.wroteHeader = true
		if code == http.StatusFound && isSeeOtherMethod(mw.method) {
			code = http.StatusSeeOther
		}
	}
	mw.ResponseWriter.WriteHeader(code)
}

func (mw *middlewareWriter) Write(b []byte) (int, error) {
	if !mw.wroteHeader {
		mw.wroteHeader = true
	}
	return mw.ResponseWriter.Write(b)
}

// Unwrap exposes the underlying ResponseWriter for http.ResponseController.
func (mw *middlewareWriter) Unwrap() http.ResponseWriter {
	return mw.ResponseWriter
}

// Render writes an Inertia response (JSON for Inertia XHR requests or rendered
// HTML root template for initial visits) with HTTP 200 OK.
func (i *Inertia) Render(w http.ResponseWriter, r *http.Request, component string, props Props) error {
	return i.RenderWithStatus(w, r, http.StatusOK, component, props)
}

// RenderWithStatus writes an Inertia response with the specified HTTP status code.
func (i *Inertia) RenderWithStatus(w http.ResponseWriter, r *http.Request, status int, component string, props Props) error {
	page, err := i.buildPage(r, component, props)
	if err != nil {
		return err
	}

	addVaryHeader(w.Header(), HeaderInertia)

	if IsInertiaRequest(r) {
		payload, err := json.Marshal(page)
		if err != nil {
			return fmt.Errorf("inertia: marshal page: %w", err)
		}

		w.Header().Set(HeaderInertia, "true")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, err = w.Write(payload)
		return err
	}

	i.mu.RLock()
	rootTemplate := i.rootTemplate
	if override, ok := r.Context().Value(ctxRootTemplateKey).(string); ok && override != "" {
		rootTemplate = override
	}
	viewData := maps.Clone(i.sharedViewData)
	funcMap := maps.Clone(i.sharedFuncMap)
	ssrURL := i.ssrURL
	ssrClient := i.ssrClient
	i.mu.RUnlock()

	var ssrResp *SSR
	if ssrURL != "" && ssrClient != nil {
		ssrResp, err = renderSSR(r.Context(), ssrURL, ssrClient, page)
		if err != nil {
			return err
		}
	}

	maps.Copy(viewData, getContextMap[any](r.Context(), ctxViewDataKey))
	viewData["page"] = page
	viewData["ssr"] = ssrResp

	funcs := template.FuncMap{
		"marshal": marshalTemplateValue,
		"raw":     rawTemplateValue,
	}
	maps.Copy(funcs, funcMap)

	tmpl, err := i.parseTemplate(rootTemplate, funcs)
	if err != nil {
		return err
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, viewData); err != nil {
		return fmt.Errorf("inertia: execute template: %w", err)
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, err = w.Write(buf.Bytes())
	return err
}

func (i *Inertia) parseTemplate(name string, funcs template.FuncMap) (*template.Template, error) {
	base := template.New(templateName(name)).Funcs(funcs)
	if i.fs != nil {
		tmpl, err := base.ParseFS(i.fs, name)
		if err != nil {
			return nil, fmt.Errorf("inertia: parse template %q: %w", name, err)
		}
		return tmpl, nil
	}

	tmpl, err := base.ParseFiles(name)
	if err != nil {
		return nil, fmt.Errorf("inertia: parse template %q: %w", name, err)
	}
	return tmpl, nil
}

func templateName(name string) string {
	if idx := strings.LastIndex(name, "/"); idx >= 0 {
		return name[idx+1:]
	}
	return name
}

// Location performs a client-side redirect. For Inertia requests it responds
// with 409 Conflict and X-Inertia-Location; otherwise it writes a 302 Found
// redirect.
func (i *Inertia) Location(w http.ResponseWriter, r *http.Request, url string) {
	if IsInertiaRequest(r) {
		addVaryHeader(w.Header(), HeaderInertia)
		w.Header().Set(HeaderLocation, url)
		w.WriteHeader(http.StatusConflict)
		return
	}

	http.Redirect(w, r, url, http.StatusFound)
}

// Back redirects to the request's Referer header if present, otherwise to the
// first non-empty fallback URL or "/". Uses 303 See Other for PUT/PATCH/DELETE
// and 302 Found otherwise.
func (i *Inertia) Back(w http.ResponseWriter, r *http.Request, fallback ...string) {
	target := r.Referer()
	if target == "" {
		if len(fallback) > 0 && fallback[0] != "" {
			target = fallback[0]
		} else {
			target = "/"
		}
	}

	status := http.StatusFound
	if isSeeOtherMethod(r.Method) {
		status = http.StatusSeeOther
	}

	http.Redirect(w, r, target, status)
}

// Response returns a Responder rendering component with optional props, suitable
// for typed go-web Router handlers.
func (i *Inertia) Response(component string, props ...Props) *Response {
	var p Props
	if len(props) > 0 {
		p = props[0]
	}
	return &Response{
		inertia:   i,
		component: component,
		props:     p,
		status:    http.StatusOK,
	}
}

// LocationResponse returns a Responder that invokes Location(w, r, url).
func (i *Inertia) LocationResponse(url string) *LocationResponse {
	return &LocationResponse{
		inertia: i,
		url:     url,
	}
}

// BackResponse returns a Responder that invokes Back(w, r, fallback...).
func (i *Inertia) BackResponse(fallback ...string) *BackResponse {
	return &BackResponse{
		inertia:  i,
		fallback: fallback,
	}
}

// Response implements web.Responder for Inertia page renders.
type Response struct {
	inertia   *Inertia
	component string
	props     Props
	status    int
	headers   http.Header
}

// WithStatus sets the HTTP status code for the rendered response.
func (res *Response) WithStatus(status int) *Response {
	res.status = status
	return res
}

// WithHeader sets a response header to be written before rendering.
func (res *Response) WithHeader(key, value string) *Response {
	if res.headers == nil {
		res.headers = make(http.Header)
	}
	res.headers.Set(key, value)
	return res
}

// Respond writes the configured Inertia page response to w.
func (res *Response) Respond(w http.ResponseWriter, r *http.Request) error {
	for k, vals := range res.headers {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	status := res.status
	if status == 0 {
		status = http.StatusOK
	}
	return res.inertia.RenderWithStatus(w, r, status, res.component, res.props)
}

// LocationResponse implements web.Responder for external Inertia location redirects.
type LocationResponse struct {
	inertia *Inertia
	url     string
}

// Respond writes the location response to w.
func (lr *LocationResponse) Respond(w http.ResponseWriter, r *http.Request) error {
	lr.inertia.Location(w, r, lr.url)
	return nil
}

// BackResponse implements web.Responder for Inertia back redirects.
type BackResponse struct {
	inertia  *Inertia
	fallback []string
}

// Respond writes the back redirect response to w.
func (br *BackResponse) Respond(w http.ResponseWriter, r *http.Request) error {
	br.inertia.Back(w, r, br.fallback...)
	return nil
}

func (i *Inertia) locationURL(requestURI string) string {
	if i.url == "" {
		return requestURI
	}
	return i.url + requestURI
}

func isSeeOtherMethod(method string) bool {
	return method == http.MethodPut || method == http.MethodPatch || method == http.MethodDelete
}

func addVaryHeader(h http.Header, value string) {
	for _, existing := range h.Values("Vary") {
		for part := range strings.SplitSeq(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(part), value) {
				return
			}
		}
	}
	h.Add("Vary", value)
}

func marshalTemplateValue(v any) (template.JS, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return template.JS(b), nil
}

func rawTemplateValue(v any) template.HTML {
	switch val := v.(type) {
	case nil:
		return ""
	case template.HTML:
		return val
	case string:
		return template.HTML(val)
	case []string:
		return template.HTML(strings.Join(val, "\n"))
	default:
		return template.HTML(fmt.Sprint(val))
	}
}
