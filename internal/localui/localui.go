// Package localui serves web pages to a browser on this machine. It listens on
// the loopback addresses only, answers only requests addressed to a host name
// made for the run, and only to a caller that holds the run's secret. It knows
// nothing about the pages behind the handler.
package localui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/rshade/tsipam/internal/diagnostics"
)

const (
	keyParameter = "key"
	cookiePrefix = "tsipam-ui-"
	secretBytes  = 32
	nameBytes    = 16
	namePrefix   = "tsipam-"
	nameSuffix   = ".localhost"
	httpPort     = 80

	idleTimeout = time.Minute
	// A request may wait 5 seconds for the registry lock. writeTimeout allows
	// that and the response, and shutdownTimeout outlasts both timeouts, so a
	// client that never finishes sending or reading cannot turn the end of a
	// run into a failure.
	readTimeout     = 5 * time.Second
	writeTimeout    = 8 * time.Second
	shutdownTimeout = 10 * time.Second
)

// Server is a listening loopback server, and the host name and secret of its
// run.
type Server struct {
	listeners []net.Listener
	name      string
	port      uint16
	secret    string
	logger    diagnostics.Logger
}

// Listen binds the port of addr, which must be 127.0.0.1 or ::1, on both
// loopback addresses, and creates the run's host name and secret. Nothing is
// answered until Serve. logger receives diagnostics that never hold a request,
// an address, or the secret; nil is quiet.
func Listen(ctx context.Context, addr netip.AddrPort, logger diagnostics.Logger) (*Server, error) {
	return listenWith(ctx, addr, logger, (&net.ListenConfig{}).Listen)
}

func listenWith(
	ctx context.Context, addr netip.AddrPort, logger diagnostics.Logger, listen listenFunc,
) (*Server, error) {
	addr, err := loopback(addr)
	if err != nil {
		return nil, err
	}
	secret, err := random(secretBytes)
	if err != nil {
		return nil, fmt.Errorf("creating the web UI secret: %w", err)
	}
	name, err := random(nameBytes)
	if err != nil {
		return nil, fmt.Errorf("creating the web UI host name: %w", err)
	}
	listeners, port, err := bind(ctx, addr, listen)
	if err != nil {
		return nil, err
	}
	return &Server{
		listeners: listeners, name: namePrefix + hex.EncodeToString(name) + nameSuffix, port: port,
		secret: base64.RawURLEncoding.EncodeToString(secret), logger: logger,
	}, nil
}

func random(size int) ([]byte, error) {
	data := make([]byte, size)
	_, err := rand.Read(data)
	return data, err
}

// URL is the address that opens the pages. It holds the run's secret, so it is
// for the person who started the run and for no log.
func (s *Server) URL() string {
	address := url.URL{
		Scheme: "http", Host: net.JoinHostPort(s.name, strconv.Itoa(int(s.port))), Path: "/",
		RawQuery: url.Values{keyParameter: {s.secret}}.Encode(),
	}
	return address.String()
}

// Close stops listening. A caller that never serves closes the server.
func (s *Server) Close() error {
	var failures []error
	for _, listener := range s.listeners {
		if err := listener.Close(); !errors.Is(err, net.ErrClosed) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// Serve answers requests with handler until ctx ends, then lets the requests in
// progress finish and returns nil. It returns an error when a listener fails or
// those requests outlast the shutdown timeout.
func (s *Server) Serve(ctx context.Context, handler http.Handler) error {
	server := &http.Server{
		Handler:           s.guard(handler),
		ReadHeaderTimeout: readTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		// The server would otherwise answer "OPTIONS *" before the guard.
		DisableGeneralOptionsHandler: true,
		ErrorLog:                     slog.NewLogLogger(slog.NewTextHandler(s.serverErrors(), nil), slog.LevelWarn),
	}
	failed := make(chan error, len(s.listeners))
	for _, listener := range s.listeners {
		go func() { failed <- server.Serve(listener) }()
	}
	select {
	case err := <-failed:
		// Every listener is closed by the time its server returns, so no part of
		// the port outlasts the run.
		failures := []error{fmt.Errorf("serving the web UI: %w", err), server.Close()}
		for range len(s.listeners) - 1 {
			if other := <-failed; !errors.Is(other, http.ErrServerClosed) {
				failures = append(failures, other)
			}
		}
		return errors.Join(failures...)
	case <-ctx.Done():
	}
	diagnostics.Debug(s.logger, "stopping the web UI")
	stopping, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(stopping); err != nil {
		return fmt.Errorf("stopping the web UI: %w", err)
	}
	for range s.listeners {
		if err := <-failed; !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("serving the web UI: %w", err)
		}
	}
	return nil
}

// serverErrors replaces each line net/http would log, which can quote a request
// and so the secret, with a fixed one.
func (s *Server) serverErrors() io.Writer {
	return writerFunc(func(line []byte) (int, error) {
		diagnostics.Warn(s.logger, "the web UI server reported an error")
		return len(line), nil
	})
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(data []byte) (int, error) { return f(data) }

// guard lets a request through when it is addressed to this listener and holds
// the secret. The printed address exchanges the secret for a cookie.
func (s *Server) guard(next http.Handler) http.Handler {
	cookie := cookiePrefix + strconv.Itoa(int(s.port))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The Host check comes first: a name rebound to loopback reaches this
		// listener, and must learn nothing from it.
		if !s.addressed(r.Host) {
			refuse(w)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/" && r.URL.Query().Has(keyParameter) {
			if !s.holds(r.URL.Query().Get(keyParameter)) {
				refuse(w)
				return
			}
			s.start(w, cookie)
			return
		}
		// Another program can set a cookie of this name too.
		if !slices.ContainsFunc(r.CookiesNamed(cookie), func(c *http.Cookie) bool { return s.holds(c.Value) }) {
			refuse(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// addressed accepts the run's host name only. Browsers keep cookies by host
// name and not by port, so a session opened as 127.0.0.1 or localhost would be
// sent to whatever else serves those names.
func (s *Server) addressed(host string) bool {
	// Letters beyond ASCII can fold or lower into the name's own.
	if strings.ContainsFunc(host, func(r rune) bool { return r > unicode.MaxASCII }) {
		return false
	}
	offered := strings.ToLower(host)
	if equal(offered, net.JoinHostPort(s.name, strconv.Itoa(int(s.port)))) {
		return true
	}
	// A browser leaves HTTP's own port out of the header.
	return s.port == httpPort && equal(offered, s.name)
}

func (s *Server) holds(offered string) bool { return equal(offered, s.secret) }

// equal compares what a caller offers with what only this run's user knows.
func equal(offered, secret string) bool {
	return subtle.ConstantTimeCompare([]byte(offered), []byte(secret)) == 1
}

// start stores the secret in a cookie and redirects to the address without it.
// The cookie lasts as long as the browser session, and is not Secure because
// the listener speaks plain HTTP.
func (s *Server) start(w http.ResponseWriter, cookie string) {
	guardHeaders(w.Header())
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // loopback HTTP, so a Secure cookie would never be sent
		Name: cookie, Value: s.secret, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
	w.Header().Set("Location", "/")
	w.WriteHeader(http.StatusSeeOther)
}

func refuse(w http.ResponseWriter) {
	guardHeaders(w.Header())
	http.Error(w, "Open the address that tsipam ui printed.", http.StatusForbidden)
}

// guardHeaders are the headers of the responses this package writes itself.
// The pages set their own.
func guardHeaders(header http.Header) {
	header.Set("Cache-Control", "no-store")
	header.Set("Referrer-Policy", "no-referrer")
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("X-Frame-Options", "DENY")
	header.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
}
