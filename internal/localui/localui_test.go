package localui_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rshade/tsipam/internal/localui"
)

const (
	anyPort  = "127.0.0.1:0"
	pageBody = "registry data"
	waitFor  = 5 * time.Second
	// keyLength is 32 random bytes as unpadded base64.
	keyLength = 43
	// nameLength is the random bytes of a run's host name.
	nameLength = 16
	// shutdownBound is longer than a shutdown may take, and
	// longerThanTheLockWait longer than the registry lock is waited for.
	shutdownBound         = 20 * time.Second
	longerThanTheLockWait = 6 * time.Second
	// largeResponse overflows the buffers of a connection nobody reads.
	largeResponse = 64 << 20
	// settle lets the server read what a client has sent.
	settle = 200 * time.Millisecond
)

func TestParseListenAcceptsTheTwoLoopbackAddresses(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]string{
		"127.0.0.1:0":          "127.0.0.1:0",
		"127.0.0.1:8080":       "127.0.0.1:8080",
		"[::1]:0":              "[::1]:0",
		"[::ffff:127.0.0.1]:0": "127.0.0.1:0",
	} {
		t.Run(value, func(t *testing.T) {
			t.Parallel()
			addr, err := localui.ParseListen(value)
			if err != nil || addr.String() != want {
				t.Errorf("ParseListen(%q) = %v, %v; want %s", value, addr, err, want)
			}
		})
	}
}

// A browser reaches a name under localhost at 127.0.0.1 or ::1 and nowhere else,
// so a listener on another loopback address could not be opened.
func TestParseListenRefusesEverythingElse(t *testing.T) {
	t.Parallel()
	for _, value := range []string{
		"", ":0", "127.0.0.1", "8080", "localhost:0", "example.com:80", "0.0.0.0:8080", "[::]:0",
		"192.168.1.10:80", "100.100.100.8:80", "[fe80::1]:0", "[::1%lo]:0", "[::ffff:192.168.1.10]:0",
		"127.0.0.2:0", "127.5.0.9:8080", "[::ffff:127.0.0.2]:0",
	} {
		t.Run(value, func(t *testing.T) {
			t.Parallel()
			if addr, err := localui.ParseListen(value); err == nil {
				t.Errorf("ParseListen(%q) = %v, want an error", value, addr)
			}
		})
	}
}

// recorder keeps every log line, attributes included.
type recorder struct {
	mu    sync.Mutex
	lines []string
}

func (r *recorder) Debug(msg string, args ...any) { r.add(msg, args) }
func (r *recorder) Warn(msg string, args ...any)  { r.add(msg, args) }

func (r *recorder) add(msg string, args []any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, fmt.Sprint(append([]any{msg}, args...)...))
}

func (r *recorder) text() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.lines, "\n")
}

// running is a server that serves until the test ends or stop is called.
type running struct {
	address *url.URL
	key     string
	log     *recorder
	stop    context.CancelFunc
	done    chan error
}

func listen(t *testing.T, address string) (*localui.Server, *recorder) {
	t.Helper()
	log := &recorder{}
	server, err := localui.Listen(t.Context(), netip.MustParseAddrPort(address), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return server, log
}

func serve(t *testing.T, handler http.Handler) *running {
	t.Helper()
	server, log := listen(t, anyPort)
	return start(t, server, log, handler)
}

func start(t *testing.T, server *localui.Server, log *recorder, handler http.Handler) *running {
	t.Helper()
	address, err := url.Parse(server.URL())
	if err != nil {
		t.Fatal(err)
	}
	key := address.Query().Get("key")
	if len(key) != keyLength {
		t.Fatalf("the address holds a key of %d characters, want %d", len(key), keyLength)
	}
	ctx, stop := context.WithCancel(t.Context())
	r := &running{address: address, key: key, log: log, stop: stop, done: make(chan error, 1)}
	go func() { r.done <- server.Serve(ctx, handler) }()
	t.Cleanup(stop)
	return r
}

func pages() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, pageBody)
	})
}

func (r *running) cookieName() string { return "tsipam-ui-" + r.address.Port() }

// The system resolver need not know the run's host name, so a test dials a
// loopback address and sends the name as the Host header.
func (r *running) ipv4() string { return net.JoinHostPort("127.0.0.1", r.address.Port()) }
func (r *running) ipv6() string { return net.JoinHostPort("::1", r.address.Port()) }

// get requests target from the IPv4 address without following redirects. An
// empty host keeps the run's own.
func (r *running) get(t *testing.T, target, host string, cookies ...*http.Cookie) (*http.Response, string) {
	t.Helper()
	return r.getFrom(t, r.ipv4(), target, host, cookies...)
}

func (r *running) getFrom(
	t *testing.T, address, target, host string, cookies ...*http.Cookie,
) (*http.Response, string) {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+address+target, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Host = r.address.Host
	if host != "" {
		request.Host = host
	}
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response, string(body)
}

func needIPv6(t *testing.T) {
	t.Helper()
	probe, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("no IPv6 loopback here: %v", err)
	}
	_ = probe.Close()
}

func assertNotListening(t *testing.T, address string) {
	t.Helper()
	if conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", address); err == nil {
		_ = conn.Close()
		t.Errorf("%s is still open", address)
	}
}

func (r *running) session() *http.Cookie {
	return &http.Cookie{Name: r.cookieName(), Value: r.key}
}

func assertRefused(t *testing.T, response *http.Response, body string) {
	t.Helper()
	if response.StatusCode != http.StatusForbidden || strings.Contains(body, pageBody) {
		t.Errorf("status = %d, body = %q; want a 403 without page content", response.StatusCode, body)
	}
	if len(response.Cookies()) != 0 {
		t.Errorf("a refusal set cookies: %v", response.Cookies())
	}
	assertGuardHeaders(t, response)
}

// assertTellsNothing checks that a response holds neither the run's host name
// nor its secret.
func (r *running) assertTellsNothing(t *testing.T, response *http.Response, body string) {
	t.Helper()
	reply := strings.ToLower(fmt.Sprint(response.Header) + body)
	for _, secret := range []string{r.address.Hostname(), r.key} {
		if strings.Contains(reply, strings.ToLower(secret)) {
			t.Errorf("a refusal holds %q: %v %q", secret, response.Header, body)
		}
	}
}

func assertGuardHeaders(t *testing.T, response *http.Response) {
	t.Helper()
	for header, want := range map[string]string{
		"Cache-Control":           "no-store",
		"Referrer-Policy":         "no-referrer",
		"X-Content-Type-Options":  "nosniff",
		"X-Frame-Options":         "DENY",
		"Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'",
	} {
		if got := response.Header.Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
}

func TestURLNamesAFreshHostAndSecret(t *testing.T) {
	t.Parallel()
	first, _ := listen(t, anyPort)
	second, _ := listen(t, anyPort)
	name := regexp.MustCompile(`^tsipam-[0-9a-f]{32}\.localhost$`)
	keys, names := make([]string, 2), make([]string, 2)
	for i, server := range []*localui.Server{first, second} {
		address, err := url.Parse(server.URL())
		if err != nil {
			t.Fatal(err)
		}
		if address.Scheme != "http" || !name.MatchString(address.Hostname()) || address.Port() == "0" ||
			address.Path != "/" {
			t.Errorf("URL = %s", server.URL())
		}
		names[i], keys[i] = address.Hostname(), address.Query().Get("key")
		if len(keys[i]) != keyLength {
			t.Errorf("the key has %d characters, want %d", len(keys[i]), keyLength)
		}
	}
	if keys[0] == keys[1] {
		t.Error("two runs share a key")
	}
	if names[0] == names[1] {
		t.Error("two runs share a host name")
	}
}

func TestNoSecretNoPages(t *testing.T) {
	t.Parallel()
	r := serve(t, pages())
	for name, target := range map[string]string{
		"overview":          "/",
		"a page":            "/ui/corp/reservations",
		"an empty key":      "/?key=",
		"a wrong key":       "/?key=" + strings.Repeat("a", keyLength),
		"a key on a page":   "/ui/corp/reservations?key=" + r.key,
		"a truncated key":   "/?key=" + r.key[:keyLength-1],
		"a lengthened key":  "/?key=" + r.key + "a",
		"the options probe": "*",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if target == "*" {
				assertOptionsRefused(t, r)
				return
			}
			response, body := r.get(t, target, "")
			assertRefused(t, response, body)
		})
	}
}

// assertOptionsRefused sends "OPTIONS *", which net/http otherwise answers
// without calling the handler.
func assertOptionsRefused(t *testing.T, r *running) {
	t.Helper()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", r.ipv4())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	const probe = "OPTIONS * HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n"
	if _, err = fmt.Fprintf(conn, probe, r.address.Host); err != nil {
		t.Fatal(err)
	}
	reply, err := io.ReadAll(conn)
	if err != nil || !strings.HasPrefix(string(reply), "HTTP/1.1 403 ") {
		t.Errorf("reply = %q, %v; want 403", reply, err)
	}
}

func TestPrintedAddressStartsASession(t *testing.T) {
	t.Parallel()
	r := serve(t, pages())
	// The address works again after the browser is closed.
	for range 2 {
		response, body := r.get(t, "/?key="+r.key, "")
		if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != "/" {
			t.Fatalf("status = %d, Location = %q", response.StatusCode, response.Header.Get("Location"))
		}
		if strings.Contains(body, r.key) {
			t.Errorf("the redirect body holds the key: %q", body)
		}
		assertGuardHeaders(t, response)
		cookies := response.Cookies()
		if len(cookies) != 1 {
			t.Fatalf("cookies = %v", cookies)
		}
		cookie := cookies[0]
		if cookie.Name != r.cookieName() || cookie.Value != r.key || !cookie.HttpOnly || cookie.Secure ||
			cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" || cookie.MaxAge != 0 ||
			// A Domain would send the cookie to names beyond this run's.
			cookie.Domain != "" {
			t.Errorf("cookie = %+v", cookie)
		}
	}
}

func TestSessionOpensEveryPage(t *testing.T) {
	t.Parallel()
	r := serve(t, pages())
	for _, target := range []string{"/", "/ui/corp/reservations?owner=alice", "/static/style.css"} {
		response, body := r.get(t, target, "", r.session())
		if response.StatusCode != http.StatusOK || body != pageBody {
			t.Errorf("%s: status = %d, body = %q", target, response.StatusCode, body)
		}
	}
}

// A page on another port can set a cookie of the same name, which must not lock
// the session out.
func TestSessionSurvivesAShadowingCookie(t *testing.T) {
	t.Parallel()
	r := serve(t, pages())
	other := &http.Cookie{Name: r.cookieName(), Value: "from-another-port"}
	response, _ := r.get(t, "/", "", other, r.session())
	if response.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", response.StatusCode)
	}
}

func TestOnlyTheRunsCookieOpensPages(t *testing.T) {
	t.Parallel()
	r := serve(t, pages())
	for what, cookie := range map[string]*http.Cookie{
		"empty":        {Name: r.cookieName()},
		"its start":    {Name: r.cookieName(), Value: r.key[:1]},
		"truncated":    {Name: r.cookieName(), Value: r.key[:keyLength-1]},
		"lengthened":   {Name: r.cookieName(), Value: r.key + "a"},
		"another name": {Name: "session", Value: r.key},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			response, body := r.get(t, "/", "", cookie)
			assertRefused(t, response, body)
			r.assertTellsNothing(t, response, body)
		})
	}
}

// The host name keeps the cookie to this run, so all of it is random, and it
// gives away nothing of the secret.
func TestTheNameIsRandomAndNotTheSecret(t *testing.T) {
	t.Parallel()
	const runs = 8
	seen := make([]map[byte]bool, nameLength)
	for range runs {
		server, _ := listen(t, anyPort)
		address, err := url.Parse(server.URL())
		if err != nil {
			t.Fatal(err)
		}
		encoded := strings.TrimSuffix(strings.TrimPrefix(address.Hostname(), "tsipam-"), ".localhost")
		name, err := hex.DecodeString(encoded)
		if err != nil || len(name) != nameLength {
			t.Fatalf("name = %q: %v", address.Hostname(), err)
		}
		secret, err := base64.RawURLEncoding.DecodeString(address.Query().Get("key"))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(secret, name) {
			t.Error("the name is part of the secret")
		}
		for i, value := range name {
			if seen[i] == nil {
				seen[i] = map[byte]bool{}
			}
			seen[i][value] = true
		}
	}
	// A random byte is the same in all of eight runs once in 2^56 tries.
	for i, values := range seen {
		if len(values) == 1 {
			t.Errorf("byte %d of the name is the same in %d runs", i, runs)
		}
	}
}

func TestAnEarlierRunsCookieIsRefused(t *testing.T) {
	t.Parallel()
	earlier := serve(t, pages())
	r := serve(t, pages())
	response, body := r.get(t, "/", "", &http.Cookie{Name: r.cookieName(), Value: earlier.key})
	assertRefused(t, response, body)
}

// A cookie is kept for a host name whatever the port, so a session opened under
// a name other programs share would be sent to their ports too.
func TestHostMustBeTheRunsName(t *testing.T) {
	t.Parallel()
	r := serve(t, pages())
	name, port := r.address.Hostname(), r.address.Port()
	another := "tsipam-" + strings.Repeat("0", 32) + ".localhost"
	for what, test := range map[string]struct {
		host    string
		allowed bool
	}{
		"the run's name":   {host: name + ":" + port, allowed: true},
		"uppercase":        {host: strings.ToUpper(name) + ":" + port, allowed: true},
		"the IPv4 address": {host: "127.0.0.1:" + port},
		"the IPv6 address": {host: "[::1]:" + port},
		"localhost":        {host: "localhost:" + port},
		"another run":      {host: another + ":" + port},
		"a name below":     {host: "x." + name + ":" + port},
		"a rebound name":   {host: "attacker.example"},
		"a rebound port":   {host: "attacker.example:" + port},
		"another port":     {host: name + ":1"},
		"no port":          {host: name},
		"a suffix":         {host: name + ":" + port + ".attacker.example"},
		"a suffixed name":  {host: name + ".attacker.example:" + port},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			response, body := r.get(t, "/", test.host, r.session())
			if !test.allowed {
				assertRefused(t, response, body)
				r.assertTellsNothing(t, response, body)
				response, body = r.get(t, "/?key="+r.key, test.host)
				assertRefused(t, response, body)
				r.assertTellsNothing(t, response, body)
				return
			}
			if response.StatusCode != http.StatusOK {
				t.Errorf("status = %d, want 200", response.StatusCode)
			}
		})
	}
}

// A browser picks either loopback address for the run's name, whichever address
// was asked for.
func TestOneNameServesBothLoopbackAddresses(t *testing.T) {
	t.Parallel()
	needIPv6(t)
	for _, asked := range []string{anyPort, "[::1]:0"} {
		t.Run(asked, func(t *testing.T) {
			t.Parallel()
			server, log := listen(t, asked)
			r := start(t, server, log, pages())
			for _, address := range []string{r.ipv4(), r.ipv6()} {
				response, _ := r.getFrom(t, address, "/?key="+r.key, "")
				if response.StatusCode != http.StatusSeeOther {
					t.Errorf("%s: key exchange status = %d", address, response.StatusCode)
				}
				response, body := r.getFrom(t, address, "/", "", r.session())
				if response.StatusCode != http.StatusOK || body != pageBody {
					t.Errorf("%s: status = %d, body = %q", address, response.StatusCode, body)
				}
			}
			r.stop()
			if err := r.ended(t); err != nil {
				t.Fatal(err)
			}
			assertNotListening(t, r.ipv4())
			assertNotListening(t, r.ipv6())
		})
	}
}

// A program holding either loopback address would answer a browser for the run's
// name, and receive the secret.
func TestListenFailsWhenEitherLoopbackAddressIsTaken(t *testing.T) {
	t.Parallel()
	needIPv6(t)
	for name, test := range map[string]struct{ network, held, asked, free string }{
		"IPv6 held, IPv4 asked": {"tcp6", "[::1]:0", "127.0.0.1", "127.0.0.1"},
		"IPv4 held, IPv6 asked": {"tcp4", anyPort, "::1", "::1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			other, err := (&net.ListenConfig{}).Listen(t.Context(), test.network, test.held)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = other.Close() }()
			port := netip.MustParseAddrPort(other.Addr().String()).Port()
			asked := netip.AddrPortFrom(netip.MustParseAddr(test.asked), port)
			if server, listenErr := localui.Listen(t.Context(), asked, nil); listenErr == nil {
				_ = server.Close()
				t.Fatal("listening beside another program succeeded")
			}
			assertNotListening(t, netip.AddrPortFrom(netip.MustParseAddr(test.free), port).String())
		})
	}
}

func TestListenFailsOnATakenPort(t *testing.T) {
	t.Parallel()
	taken, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp4", anyPort)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	address := netip.MustParseAddrPort(taken.Addr().String())
	if server, listenErr := localui.Listen(t.Context(), address, nil); listenErr == nil {
		_ = server.Close()
		t.Error("listening on a taken port succeeded")
	}
}

func TestListenRefusesAnyOtherAddress(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"0.0.0.0:0", "127.0.0.2:0"} {
		server, err := localui.Listen(t.Context(), netip.MustParseAddrPort(value), nil)
		if err == nil {
			_ = server.Close()
			t.Errorf("listening on %s succeeded", value)
		}
	}
}

func TestServeFinishesRequestsInProgressThenReturnsNil(t *testing.T) {
	t.Parallel()
	entered, release := make(chan struct{}), make(chan struct{})
	r := serve(t, http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		close(entered)
		<-release
		if request.Context().Err() != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = io.WriteString(w, pageBody)
	}))
	status := make(chan int, 1)
	go func() {
		response, _ := r.get(t, "/", "", r.session())
		status <- response.StatusCode
	}()
	receive(t, entered, "the request")
	r.stop()
	select {
	case err := <-r.done:
		t.Fatalf("Serve returned %v with a request in progress", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if got := receive(t, status, "the response"); got != http.StatusOK {
		t.Errorf("status = %d, want 200", got)
	}
	if err := receive(t, r.done, "Serve"); err != nil {
		t.Errorf("Serve = %v, want nil", err)
	}
	assertNotListening(t, r.ipv4())
}

func TestServeReportsAListenerFailure(t *testing.T) {
	t.Parallel()
	server, _ := listen(t, anyPort)
	for range 2 {
		if err := server.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := server.Serve(t.Context(), pages()); err == nil {
		t.Error("Serve = nil on a closed listener")
	}
}

func TestNoLogLineHoldsTheSecret(t *testing.T) {
	t.Parallel()
	// A panic's value can name anything, the secret included.
	r := serve(t, http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		panic("handler failed: " + request.URL.RawQuery)
	}))
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+r.ipv4()+"/?x="+r.key, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Host = r.address.Host
	request.AddCookie(r.session())
	if response, requestErr := (&http.Client{}).Do(request); requestErr == nil {
		_ = response.Body.Close()
	}
	r.get(t, "/?key="+r.key, "")
	r.get(t, "/?key="+r.key, "attacker.example")
	r.stop()
	if err = receive(t, r.done, "Serve"); err != nil {
		t.Fatal(err)
	}
	logged := r.log.text()
	if !strings.Contains(logged, "the web UI server reported an error") {
		t.Fatalf("the panic was not logged, so this test checks nothing:\n%s", logged)
	}
	if strings.Contains(logged, "handler failed") || strings.Contains(logged, "goroutine") {
		t.Errorf("a server log line was passed through:\n%s", logged)
	}
	if strings.Contains(logged, r.key) || strings.Contains(logged, r.address.Hostname()) ||
		strings.Contains(logged, "key=") || strings.Contains(logged, "x=") {
		t.Errorf("a log line holds the request:\n%s", logged)
	}
}

func TestOnlyAGetExchangesTheKey(t *testing.T) {
	t.Parallel()
	r := serve(t, pages())
	// A followed redirect would hide the cookie the exchange sets.
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	for _, method := range []string{http.MethodHead, http.MethodPost} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()
			request, err := http.NewRequestWithContext(
				t.Context(), method, "http://"+r.ipv4()+"/?key="+r.key, nil)
			if err != nil {
				t.Fatal(err)
			}
			request.Host = r.address.Host
			response, err := client.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = response.Body.Close() }()
			if response.StatusCode != http.StatusForbidden || len(response.Cookies()) != 0 {
				t.Errorf("status = %d, cookies = %v; want a 403 and none", response.StatusCode, response.Cookies())
			}
		})
	}
}

func TestAWrongKeyIsRefusedEvenWithASession(t *testing.T) {
	t.Parallel()
	r := serve(t, pages())
	response, body := r.get(t, "/?key="+strings.Repeat("a", keyLength), "", r.session())
	assertRefused(t, response, body)
}

// A browser leaves port 80 out of the Host header, and no other port.
func TestHostWithoutAPort(t *testing.T) {
	t.Parallel()
	const name = "tsipam-example.localhost"
	for what, test := range map[string]struct {
		port    uint16
		host    string
		allowed bool
	}{
		"no port":           {80, name, true},
		"with the port":     {80, name + ":80", true},
		"the IPv4 address":  {80, "127.0.0.1", false},
		"localhost":         {80, "localhost", false},
		"a rebound name":    {80, "attacker.example", false},
		"another port":      {80, name + ":81", false},
		"no port elsewhere": {8080, name, false},
		"empty":             {80, "", false},
		"a trailing dot":    {8080, name + ".:8080", false},
		// U+017F folds to s, and U+0130 lowers to i.
		"a long s":           {8080, "t\u017fipam-example.localhost:8080", false},
		"a dotted capital":   {8080, "ts\u0130pam-example.localhost:8080", false},
		"the port elsewhere": {8080, name + ":8080", true},
	} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			if got := localui.Addressed(name, test.port, test.host); got != test.allowed {
				t.Errorf("port %d accepts %q = %t, want %t", test.port, test.host, got, test.allowed)
			}
		})
	}
}

// ended returns what Serve returned, waiting longer than any shutdown may take.
func (r *running) ended(t *testing.T) error {
	t.Helper()
	select {
	case err := <-r.done:
		return err
	case <-time.After(shutdownBound):
		t.Fatal("Serve never returned")
		return nil
	}
}

// No client, with the secret or without it, may turn the end of a run into a
// failure by leaving a request unfinished.
func TestAStalledClientDoesNotFailTheShutdown(t *testing.T) {
	t.Parallel()
	const body = "Content-Length: 10\r\n\r\n"
	for name, request := range map[string]func(*running) string{
		"a body that never comes, no secret": func(r *running) string {
			return "GET / HTTP/1.1\r\nHost: " + r.address.Host + "\r\n" + body
		},
		"a body that never comes, foreign host": func(*running) string {
			return "GET / HTTP/1.1\r\nHost: attacker.example\r\n" + body
		},
		"headers that never end": func(r *running) string {
			return "GET / HTTP/1.1\r\nHost: " + r.address.Host + "\r\n"
		},
		"a response nobody reads": func(r *running) string {
			return "GET /large HTTP/1.1\r\nHost: " + r.address.Host +
				"\r\nCookie: " + r.session().String() + "\r\n\r\n"
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write(make([]byte, largeResponse))
			}))
			conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", r.ipv4())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			if _, err = io.WriteString(conn, request(r)); err != nil {
				t.Fatal(err)
			}
			time.Sleep(settle)
			r.stop()
			if err = r.ended(t); err != nil {
				t.Errorf("Serve = %v, want nil", err)
			}
		})
	}
}

// A write may wait 5 seconds for the registry lock, and an interrupt must not
// cut it off.
func TestShutdownWaitsForARequestThatOutlastsTheLockWait(t *testing.T) {
	t.Parallel()
	entered := make(chan struct{})
	r := serve(t, http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		close(entered)
		time.Sleep(longerThanTheLockWait)
		if request.Context().Err() != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = io.WriteString(w, pageBody)
	}))
	status := make(chan int, 1)
	go func() {
		response, _ := r.get(t, "/", "", r.session())
		status <- response.StatusCode
	}()
	receive(t, entered, "the request")
	r.stop()
	if err := r.ended(t); err != nil {
		t.Errorf("Serve = %v, want nil", err)
	}
	if got := receive(t, status, "the response"); got != http.StatusOK {
		t.Errorf("status = %d, want 200", got)
	}
}

func TestServeFailsWhenARequestOutlastsTheShutdown(t *testing.T) {
	t.Parallel()
	entered, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(release) })
	r := serve(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(entered)
		<-release
	}))
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+r.ipv4()+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Host = r.address.Host
	request.AddCookie(r.session())
	go func() {
		if response, requestErr := (&http.Client{}).Do(request); requestErr == nil {
			_ = response.Body.Close()
		}
	}()
	receive(t, entered, "the request")
	r.stop()
	if err = r.ended(t); err == nil {
		t.Error("Serve = nil with a request still running")
	}
}

func receive[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(waitFor):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}
