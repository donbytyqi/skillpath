// Package web serves the HTML interface.
package web

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/donbytyqi/skillpath/internal/learning"
)

//go:embed templates static
var assets embed.FS

const maxFormBytes = 1 << 20

// Store is the persistence the handlers need.
type Store interface {
	Catalog(ctx context.Context) (*learning.Catalog, error)
	EnsureSkill(ctx context.Context, name string, origin learning.Origin) (learning.Skill, error)

	Users(ctx context.Context) ([]learning.User, error)
	CreateUser(ctx context.Context, name string) (learning.User, error)
	User(ctx context.Context, id int64) (learning.User, error)
	SetBackground(ctx context.Context, userID int64, background string) error

	Profile(ctx context.Context, userID int64) ([]learning.ProfileSkill, error)
	SetProfileSkill(ctx context.Context, userID, skillID int64, level learning.Level, years float64) error
	SetLevel(ctx context.Context, userID, skillID int64, level learning.Level) error
	RemoveProfileSkill(ctx context.Context, userID, skillID int64) error

	ActivePlan(ctx context.Context, userID int64) (learning.Plan, error)
	DraftPlan(ctx context.Context, userID int64) (learning.Plan, error)
	SaveDraft(ctx context.Context, userID int64, draft learning.Draft, newSkillOrigin learning.Origin) error
	SetDraftRequirements(ctx context.Context, userID int64, reqs []learning.Requirement) error
	AcceptDraft(ctx context.Context, userID int64) error
	DiscardDraft(ctx context.Context, userID int64) error
}

// Server holds the handlers and what they depend on.
type Server struct {
	store   Store
	advisor learning.Advisor
	log     *slog.Logger
	pages   map[string]*template.Template
	static  http.Handler
}

// NewServer parses the embedded templates and returns a ready server.
func NewServer(store Store, advisor learning.Advisor, log *slog.Logger) (*Server, error) {
	pages := make(map[string]*template.Template)
	for _, name := range []string{"users", "profile", "goal", "draft", "path"} {
		t, err := template.New("layout.html").Funcs(templateFuncs).ParseFS(assets, "templates/layout.html", "templates/"+name+".html")
		if err != nil {
			return nil, fmt.Errorf("parsing %s template: %w", name, err)
		}
		pages[name] = t
	}
	static, err := fs.Sub(assets, "static")
	if err != nil {
		return nil, fmt.Errorf("locating static files: %w", err)
	}
	return &Server{
		store:   store,
		advisor: advisor,
		log:     log,
		pages:   pages,
		static:  http.StripPrefix("/static/", http.FileServerFS(static)),
	}, nil
}

// Routes returns the handler for every route the server answers.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /static/", s.static)

	mux.Handle("GET /{$}", s.handle(s.listUsers))
	mux.Handle("POST /users", s.handle(s.createUser))

	mux.Handle("GET /users/{id}", s.forUser(s.showProfile))
	mux.Handle("POST /users/{id}/background", s.forUser(s.saveBackground))
	mux.Handle("POST /users/{id}/skills", s.forUser(s.saveProfileSkill))
	mux.Handle("POST /users/{id}/skills/{skill}/remove", s.forUser(s.removeProfileSkill))

	mux.Handle("GET /users/{id}/goal", s.forUser(s.showGoal))
	mux.Handle("POST /users/{id}/goal", s.forUser(s.submitGoal))

	mux.Handle("GET /users/{id}/draft", s.forUser(s.showDraft))
	mux.Handle("POST /users/{id}/draft", s.forUser(s.updateDraft))
	mux.Handle("POST /users/{id}/draft/edit", s.forUser(s.editActivePlan))

	mux.Handle("GET /users/{id}/path", s.forUser(s.showPath))
	mux.Handle("POST /users/{id}/path/{skill}/reach", s.forUser(s.reachMilestone))

	// Forms are only accepted from the app's own pages, so another site open
	// in the same browser cannot change data or spend AI requests.
	return securityHeaders(http.NewCrossOriginProtection().Handler(mux))
}

// securityHeaders keeps pages out of other sites' frames and limits them to
// the app's own scripts and styles. Inline styles carry the progress bars.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// LocalOnly refuses requests that were not addressed to this machine by a
// loopback name. A server bound to localhost is still reachable from a web
// page whose domain is re-pointed at 127.0.0.1 (DNS rebinding); such requests
// look same-origin to the browser but carry the other site's Host.
func LocalOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !LoopbackHost(r.Host) {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// LoopbackHost reports whether a host, with or without a port, names this
// machine: localhost or a loopback IP address.
func LoopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// errBadInput marks a request the user can fix. Its message is shown to them.
type errBadInput string

func (e errBadInput) Error() string { return string(e) }

// handle adapts a handler that returns an error. Errors are mapped to a
// status in one place so handlers can return early.
func (s *Server) handle(fn func(w http.ResponseWriter, r *http.Request) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
		if r.Method == http.MethodPost {
			// Parsed here so that an oversized or malformed body is refused
			// instead of reaching a handler as an empty form.
			if err := r.ParseForm(); err != nil {
				status := http.StatusBadRequest
				var tooLarge *http.MaxBytesError
				if errors.As(err, &tooLarge) {
					status = http.StatusRequestEntityTooLarge
				}
				http.Error(w, http.StatusText(status), status)
				return
			}
		}
		err := fn(w, r)
		if err == nil {
			return
		}
		var bad errBadInput
		switch {
		case errors.As(err, &bad):
			s.rejectInput(w, r, bad)
		case errors.Is(err, learning.ErrNotFound):
			http.NotFound(w, r)
		case errors.Is(err, context.Canceled):
			// The client went away; there is nobody to answer.
		default:
			s.log.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "err", err)
			http.Error(w, "Something went wrong.", http.StatusInternalServerError)
		}
	})
}

// rejectInput sends the user back to the page they came from with the
// message shown on it. Only the path of the Referer is used, and only if it
// is a plain absolute path, so the redirect cannot leave the site. Otherwise
// the message is the response. The path is sent escaped: browsers drop a raw
// tab or newline, which would turn "/<tab>/host" into "//host".
func (s *Server) rejectInput(w http.ResponseWriter, r *http.Request, bad errBadInput) {
	from, err := url.Parse(r.Referer())
	// A path starting "//" or "/\" is read by browsers as another host.
	local := err == nil && strings.HasPrefix(from.Path, "/") &&
		!strings.HasPrefix(from.Path, "//") && !strings.HasPrefix(from.Path, `/\`)
	if !local {
		http.Error(w, bad.Error(), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, from.EscapedPath()+"?error="+url.QueryEscape(bad.Error()), http.StatusSeeOther)
}

// forUser is handle for routes under /users/{id}: it loads the user first.
func (s *Server) forUser(fn func(w http.ResponseWriter, r *http.Request, u learning.User) error) http.Handler {
	return s.handle(func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		u, err := s.store.User(r.Context(), id)
		if err != nil {
			return err
		}
		return fn(w, r, u)
	})
}

func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("path value %s=%q: %w", name, r.PathValue(name), learning.ErrNotFound)
	}
	return id, nil
}

// render executes a page into a buffer first, so a template error never
// leaves a half-written response.
func (s *Server) render(w http.ResponseWriter, status int, page string, data any) error {
	var buf bytes.Buffer
	if err := s.pages[page].ExecuteTemplate(&buf, "layout", data); err != nil {
		return fmt.Errorf("rendering %s: %w", page, err)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, err := buf.WriteTo(w)
	return err
}

// userBase is newBase for a user's page, noting whether a draft is waiting.
func (s *Server) userBase(r *http.Request, u learning.User) (base, error) {
	b := newBase(r, &u)
	_, err := s.store.DraftPlan(r.Context(), u.ID)
	switch {
	case err == nil:
		b.HasDraft = true
	case !errors.Is(err, learning.ErrNotFound):
		return base{}, err
	}
	return b, nil
}

func redirect(w http.ResponseWriter, r *http.Request, path string) error {
	http.Redirect(w, r, path, http.StatusSeeOther)
	return nil
}

// redirectWithNotice redirects to path and has the next page show notice.
func redirectWithNotice(w http.ResponseWriter, r *http.Request, path, notice string) error {
	return redirect(w, r, path+"?notice="+url.QueryEscape(notice))
}

func userPath(u learning.User, suffix string) string {
	return fmt.Sprintf("/users/%d%s", u.ID, suffix)
}
