package jobs

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// QuickAction is a one-off request that does a piece of work (publish an
// article, clone an agent, sync an inbox): short, but something a person
// asked for and may want to find again. It shows in Tasks as running while
// the request is served, then completed or failed with the error the page
// showed. Stop cancels the request.
type QuickAction struct {
	Title  string
	Source string
	Type   string
}

// QuickActions records the requests listed in actions, keyed "METHOD
// /pattern" (chi's pattern without the /api/v1 prefix, as in the usage
// route catalog). match returns the route pattern a request will be served
// by, or "". Mount it after the middleware that sets the request's actor
// (usage.HTTPMiddleware): the task belongs to that user. Recording follows
// the tracker's RecordInstant (JOBS_RECORD_INSTANT).
func QuickActions(match func(method, path string) string, actions map[string]QuickAction) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t := std.Load()
			if !t.RecordsQuick() || r.Method == http.MethodGet || r.Method == http.MethodHead {
				next.ServeHTTP(w, r)
				return
			}
			key := r.Method + " " + routeKey(match(r.Method, r.URL.Path))
			qa, ok := actions[key]
			if !ok {
				next.ServeHTTP(w, r)
				return
			}
			typ := qa.Type
			if typ == "" {
				typ = TypeAction
			}
			ctx, _, finish := t.Track(r.Context(), Spec{
				Title:  qa.Title,
				Source: qa.Source,
				Type:   typ,
				Input:  map[string]any{"route": key},
			})
			rec := &quickRecorder{ResponseWriter: w, status: http.StatusOK}
			defer func() {
				if p := recover(); p != nil {
					finish(errors.New("the request failed unexpectedly"), nil)
					panic(p)
				}
			}()
			next.ServeHTTP(rec, r.WithContext(ctx))
			if rec.status >= 400 {
				finish(errors.New(rec.errorText()), nil)
				return
			}
			finish(nil, nil)
		})
	}
}

// routeKey trims the API prefix and a trailing slash off a route pattern.
func routeKey(pattern string) string {
	pattern = strings.TrimPrefix(pattern, "/api/v1")
	if len(pattern) > 1 {
		pattern = strings.TrimSuffix(pattern, "/")
	}
	return pattern
}

// quickRecorder keeps the status and the start of an error body.
type quickRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
	body        bytes.Buffer
}

func (q *quickRecorder) WriteHeader(code int) {
	if !q.wroteHeader {
		q.status, q.wroteHeader = code, true
	}
	q.ResponseWriter.WriteHeader(code)
}

func (q *quickRecorder) Write(b []byte) (int, error) {
	if !q.wroteHeader {
		q.WriteHeader(http.StatusOK)
	}
	if q.status >= 400 && q.body.Len() < 2048 {
		q.body.Write(b[:min(len(b), 2048-q.body.Len())])
	}
	return q.ResponseWriter.Write(b)
}

// Flush keeps streaming responses streaming.
func (q *quickRecorder) Flush() {
	if f, ok := q.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the real writer.
func (q *quickRecorder) Unwrap() http.ResponseWriter { return q.ResponseWriter }

// errorText is the message the page was shown: the JSON "error" field when
// there is one, else the status text.
func (q *quickRecorder) errorText() string {
	var body struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(q.body.Bytes(), &body) == nil {
		if s := strings.TrimSpace(body.Error); s != "" {
			return s
		}
		if s := strings.TrimSpace(body.Message); s != "" {
			return s
		}
	}
	return http.StatusText(q.status)
}
