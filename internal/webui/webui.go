// Package webui serves read-only HTML pages of the registry. Pages read
// through the API's own list methods and the drift holder, never the Tailscale
// API, and use no JavaScript.
package webui

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"html/template"
	"io/fs"
	"net/http"
	"strings"

	"github.com/rshade/tsipam/internal/diagnostics"
	"github.com/rshade/tsipam/internal/redact"
)

// Config is what the pages read.
type Config struct {
	// API answers every list method for the caller of the request.
	API API
	// Tailnets lists the registry aliases the server holds.
	Tailnets func(context.Context) ([]string, error)
	// Drift is nil when the server has no drift targets.
	Drift DriftSource
	// Local is true for a host that serves the person who started it, such as
	// tsipam ui. It has no grants, scheduled comparison, or operator, so pages
	// that fall short suggest what that person can do.
	Local bool
	// Redact replaces identities when the server is sanitized.
	Redact *redact.Set
	// BlockSizes are the prefix lengths free blocks are counted at.
	BlockSizes []int
	// Logger receives identity-free diagnostics. nil is quiet.
	Logger diagnostics.Logger
}

//go:embed templates static
var assets embed.FS

const contentSecurityPolicy = "default-src 'none'; script-src 'none'; style-src 'self'; img-src 'self'; " +
	"base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

var errConfig = errors.New("webui: API, Tailnets, and Redact are required")

type server struct {
	cfg   Config
	pages map[string]*template.Template
}

// New returns the handler for / and below.
func New(cfg Config) (http.Handler, error) {
	if cfg.API == nil || cfg.Tailnets == nil || cfg.Redact == nil {
		return nil, errConfig
	}
	pages, err := parsePages()
	if err != nil {
		return nil, err
	}
	s := &server{cfg: cfg, pages: pages}
	static, err := fs.Sub(assets, "static")
	if err != nil {
		return nil, err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.overview)
	mux.HandleFunc("GET /ui/{tailnet}/spaces", s.withRegistry(s.spaces))
	mux.HandleFunc("GET /ui/{tailnet}/reservations", s.withRegistry(s.reservations))
	mux.HandleFunc("GET /ui/{tailnet}/pools", s.withRegistry(s.pools))
	mux.HandleFunc("GET /ui/{tailnet}/drift", s.withRegistry(s.drift))
	mux.HandleFunc("GET /ui/{tailnet}/history", s.withRegistry(s.history))
	mux.HandleFunc("GET /static/{file}", s.staticFile(static))
	mux.HandleFunc("GET /", func(w http.ResponseWriter, _ *http.Request) {
		s.fail(w, http.StatusNotFound)
	})
	return secure(mux), nil
}

// staticFile serves only the regular files of files. A decoded path value such
// as "./" or "." names the directory itself, which is never listed.
func (s *server) staticFile(files fs.FS) http.HandlerFunc {
	serve := http.StripPrefix("/static/", http.FileServerFS(files))
	return func(w http.ResponseWriter, r *http.Request) {
		if info, err := fs.Stat(files, r.PathValue("file")); err != nil || !info.Mode().IsRegular() {
			s.fail(w, http.StatusNotFound)
			return
		}
		serve.ServeHTTP(w, r)
	}
}

// secure sets the headers every response carries, including the mux's own 404
// and 405 answers, and refuses every method but GET and HEAD.
func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Content-Security-Policy", contentSecurityPolicy)
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Referrer-Policy", "no-referrer")
		header.Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			header.Set("Allow", "GET, HEAD")
			http.Error(w, "Pages are read-only.", http.StatusMethodNotAllowed)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func parsePages() (map[string]*template.Template, error) {
	names, err := fs.Glob(assets, "templates/page-*.html")
	if err != nil {
		return nil, err
	}
	pages := make(map[string]*template.Template, len(names))
	for _, name := range names {
		page, parseErr := template.New("layout.html").Funcs(funcs).ParseFS(assets, "templates/layout.html", name)
		if parseErr != nil {
			return nil, parseErr
		}
		pages[strings.TrimSuffix(strings.TrimPrefix(name, "templates/page-"), ".html")] = page
	}
	return pages, nil
}

func (s *server) render(w http.ResponseWriter, status int, page string, data any) {
	var body bytes.Buffer
	if err := s.pages[page].Execute(&body, data); err != nil {
		diagnostics.Warn(s.cfg.Logger, "web page failed to render", "page", page)
		http.Error(w, "The page could not be rendered.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = body.WriteTo(w)
}

// failure is the page for a refusal or an error. It says nothing about what
// exists, so a refusal reads the same for a page that does not.
type failure struct {
	Nav

	Title   string
	Message string
	Status  int
}

func (s *server) fail(w http.ResponseWriter, status int) {
	s.render(w, status, "failure", s.failurePage(status, ""))
}

// failurePage describes a refusal or an error. read names the page whose read
// failed.
func (s *server) failurePage(status int, read string) failure {
	page := failure{Status: status}
	switch status {
	case http.StatusForbidden:
		page.Title = "No access"
		page.Message = "Your grant does not cover this page, or it does not exist. " +
			"Run tsipam whoami to see the grants the server found for you."
	case http.StatusNotFound:
		page.Title = "No such page"
		page.Message = "Start from the overview."
	default:
		page.Title = "The registry could not be read"
		page.Message = "Try again later. If it keeps failing, ask the server's operator."
	}
	switch {
	case !s.cfg.Local:
	case status == http.StatusForbidden:
		page.Message = "This run shows one registry, and it has no such page or tenant. Start from the overview."
	case status == http.StatusInternalServerError:
		page.Message = "Try again. To see why, run " + listCommand(read) + " with the same registry flags."
	}
	return page
}

// listCommand is the command that reads what a page reads, and prints why it
// cannot.
func listCommand(page string) string {
	if page == "history" {
		return "tsipam registry history"
	}
	return "tsipam subnet list"
}

// readFailed answers a list error: a refusal as 403, anything else as 500.
func (s *server) readFailed(w http.ResponseWriter, page string, err error) {
	if isForbidden(err) {
		s.fail(w, http.StatusForbidden)
		return
	}
	diagnostics.Warn(s.cfg.Logger, "web page could not read the registry", "page", page)
	s.render(w, http.StatusInternalServerError, "failure", s.failurePage(http.StatusInternalServerError, page))
}
