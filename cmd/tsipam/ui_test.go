package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rshade/tsacl/pkg/policycore/sanitize"
)

const (
	uiTimeout     = 10 * time.Second
	retryInterval = 20 * time.Millisecond
	uiRegistry    = `{"siteIDs":{"1":{"site":"hq-site","owner":"netops"}},
		"subnetPools":{"10.20.0.0/16":"hq-site"}}`
)

// outputStream collects a run's stream while the run is still writing it, and
// reports its first complete line.
type outputStream struct {
	mu      sync.Mutex
	content bytes.Buffer
	line    chan struct{}
	once    sync.Once
}

func newOutputStream() *outputStream { return &outputStream{line: make(chan struct{})} }

func (s *outputStream) Write(data []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	written, err := s.content.Write(data)
	if bytes.ContainsRune(s.content.Bytes(), '\n') {
		s.once.Do(func() { close(s.line) })
	}
	return written, err
}

func (s *outputStream) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.content.String()
}

// uiRun is a ui command that has printed its address and is serving.
type uiRun struct {
	t              *testing.T
	stdout, stderr *outputStream
	stop           context.CancelFunc
	done           chan int
	address        *url.URL
	browser        *http.Client
}

// startUI runs ui with args and returns once it has printed its address.
func startUI(t *testing.T, env map[string]string, args ...string) *uiRun {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	t.Cleanup(stop)
	run := &uiRun{t: t, stdout: newOutputStream(), stderr: newOutputStream(), stop: stop, done: make(chan int, 1)}
	go func() {
		run.done <- runCLI(ctx, append([]string{"ui"}, args...), devicesEnv(env), run.stdout, run.stderr, nil)
	}()
	select {
	case <-run.stdout.line:
	case code := <-run.done:
		t.Fatalf("ui ended with %d before printing: %s", code, run.stderr)
	case <-time.After(uiTimeout):
		t.Fatalf("ui printed nothing; stderr: %s", run.stderr)
	}
	run.address = addressIn(t, run.stdout.String())
	run.browser = newBrowser(t)
	return run
}

// addressIn finds the one address a run printed, in either output mode.
func addressIn(t *testing.T, stdout string) *url.URL {
	t.Helper()
	start := strings.Index(stdout, "http://")
	if start < 0 {
		t.Fatalf("stdout holds no address: %q", stdout)
	}
	raw := stdout[start:]
	if end := strings.IndexAny(raw, " \"\n;,"); end >= 0 {
		raw = raw[:end]
	}
	address, err := url.Parse(raw)
	if err != nil || address.Query().Get("key") == "" {
		t.Fatalf("address %q: %v", raw, err)
	}
	return address
}

// newBrowser keeps cookies as a browser does and, like one, reaches a name under
// localhost at a loopback address itself: the system resolver need not know it.
func newBrowser(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if host, port, splitErr := net.SplitHostPort(address); splitErr == nil &&
				strings.HasSuffix(host, ".localhost") {
				address = net.JoinHostPort("127.0.0.1", port)
			}
			return (&net.Dialer{}).DialContext(ctx, network, address)
		},
	}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Jar: jar, Timeout: uiTimeout, Transport: transport}
}

// loopbacks are the two addresses a run's port is reached at.
func loopbacks(address *url.URL) []string {
	return []string{net.JoinHostPort("127.0.0.1", address.Port()), net.JoinHostPort("::1", address.Port())}
}

// open fetches a page as the browser that opened the printed address would. An
// empty path opens that address.
func (r *uiRun) open(path string) (int, string) {
	r.t.Helper()
	target := r.address.String()
	if path != "" {
		if _, seen := r.sessionStarted(); !seen {
			r.open("")
		}
		target = "http://" + r.address.Host + path
	}
	request, err := http.NewRequestWithContext(r.t.Context(), http.MethodGet, target, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	response, err := r.browser.Do(request)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		r.t.Fatal(err)
	}
	return response.StatusCode, string(body)
}

func (r *uiRun) sessionStarted() ([]*http.Cookie, bool) {
	cookies := r.browser.Jar.Cookies(&url.URL{Scheme: "http", Host: r.address.Host, Path: "/"})
	return cookies, len(cookies) > 0
}

// assertClosed waits until nothing accepts connections on the run's port. A
// child process of a parallel test holds a copy of a listener between its fork
// and its exec, so the port can outlive the listener by a moment.
func assertClosed(t *testing.T, address *url.URL) {
	t.Helper()
	deadline := time.Now().Add(uiTimeout)
	for _, loopback := range loopbacks(address) {
		for {
			conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", loopback)
			if err != nil {
				break
			}
			_ = conn.Close()
			if time.Now().After(deadline) {
				t.Errorf("%s is still open after the run ended", loopback)
				break
			}
			time.Sleep(retryInterval)
		}
	}
}

// end interrupts the run and returns its exit code once its port is closed.
func (r *uiRun) end() int {
	r.t.Helper()
	r.stop()
	select {
	case code := <-r.done:
		assertClosed(r.t, r.address)
		return code
	case <-time.After(uiTimeout):
		r.t.Fatalf("ui outlived the interrupt; stderr: %s", r.stderr)
		return exitUsage
	}
}

// secrets are the parts of the address that keep other programs out: the key,
// and the host name that keeps the session's cookie to this run.
func (r *uiRun) secrets() []string {
	return []string{r.address.Query().Get("key"), r.address.Hostname()}
}

func (r *uiRun) assertSecretOnlyOnStdout() {
	r.t.Helper()
	stderr := r.stderr.String()
	for _, secret := range append(r.secrets(), "http://") {
		if strings.Contains(stderr, secret) {
			r.t.Errorf("stderr holds %q of the address:\n%s", secret, stderr)
		}
	}
}

func uiDirectory(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeAggregateRegistry(t, dir, localTailnet, uiRegistry)
	return dir
}

func TestUIServesTheRegistryUntilInterrupted(t *testing.T) {
	t.Parallel()
	dir := uiDirectory(t)
	before := directoryFiles(t, dir)
	run := startUI(t, nil, "--registry-dir", dir)

	var result struct {
		Command string `json:"command"`
		Status  string `json:"status"`
		Tailnet string `json:"tailnet"`
		URL     string `json:"url"`
	}
	if err := decodeData([]byte(run.stdout.String()), &result); err != nil {
		t.Fatal(err)
	}
	if result.Command != "ui" || result.Tailnet != localTailnet || result.URL != run.address.String() {
		t.Errorf("result = %+v", result)
	}
	if !strings.HasSuffix(run.address.Hostname(), ".localhost") {
		t.Errorf("address = %s, want a name under localhost", run.address.Host)
	}
	for path, want := range map[string]string{
		"":                       localTailnet,
		"/ui/local/reservations": "hq-site",
		"/ui/local/pools":        "10.20.0.0",
		"/ui/local/spaces":       "tailnet",
	} {
		if status, body := run.open(path); status != http.StatusOK || !strings.Contains(body, want) {
			t.Errorf("%q: status = %d, body lacks %q:\n%s", path, status, want, body)
		}
	}
	if code := run.end(); code != exitOK {
		t.Fatalf("exit = %d: %s", code, run.stderr)
	}
	if got := run.stderr.String(); got != "" {
		t.Errorf("stderr = %q, want empty", got)
	}
	if strings.Count(run.stdout.String(), "\n") != 1 {
		t.Errorf("stdout = %q, want one line", run.stdout)
	}
	if after := directoryFiles(t, dir); len(after) != len(before) {
		t.Errorf("the run left files behind: %v", after)
	}
}

func TestUIHumanOutput(t *testing.T) {
	t.Parallel()
	run := startUI(t, nil, "--registry-dir", uiDirectory(t), "--format", formatHuman)
	want := "serving the registry at " + run.address.String() + "; press Ctrl-C to stop\n"
	if got := run.stdout.String(); got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	run.end()
}

func TestUIServesNoAPI(t *testing.T) {
	t.Parallel()
	run := startUI(t, nil, "--registry-dir", uiDirectory(t))
	if status, body := run.open("/tailnet/local/ipam/site-ids"); status != http.StatusNotFound ||
		strings.Contains(body, "hq-site") {
		t.Errorf("status = %d, body = %s", status, body)
	}
	run.end()
}

func TestUIRefusesABrowserWithoutTheSecret(t *testing.T) {
	t.Parallel()
	run := startUI(t, nil, "--registry-dir", uiDirectory(t))
	stranger := &uiRun{t: t, address: &url.URL{Scheme: "http", Host: run.address.Host, Path: "/"}}
	stranger.browser = newBrowser(t)
	if status, body := stranger.open(""); status != http.StatusForbidden || strings.Contains(body, localTailnet) {
		t.Errorf("status = %d, body = %s", status, body)
	}
	run.end()
}

func TestUIShowsOnlyTheSelectedRegistry(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeAggregateRegistry(t, dir, "staging", `{"siteIDs":{"1":"staging-site"}}`)
	writeAggregateRegistry(t, dir, localTailnet, `{"siteIDs":{"1":"local-site"}}`)
	run := startUI(t, nil, "--registry-dir", dir, "--tailnet", "staging")
	if _, body := run.open("/"); !strings.Contains(body, "staging") || strings.Contains(body, "/ui/local/") {
		t.Errorf("overview = %s", body)
	}
	if _, body := run.open("/ui/staging/reservations"); !strings.Contains(body, "staging-site") {
		t.Errorf("reservations = %s", body)
	}
	if status, body := run.open("/ui/local/reservations"); status != http.StatusForbidden ||
		strings.Contains(body, "local-site") || strings.Contains(body, "whoami") {
		t.Errorf("another tailnet: status = %d, body = %s", status, body)
	}
	run.end()
}

func TestUIServesASQLiteRegistry(t *testing.T) {
	t.Parallel()
	registryURL := "sqlite://" + filepath.Join(t.TempDir(), "tsipam.db")
	if code, _, stderr := runWith(t, nil, commandSiteID, "reserve", "7", "sql-site",
		"--registry", registryURL); code != exitOK {
		t.Fatalf("seeding: %s", stderr)
	}
	run := startUI(t, map[string]string{registryEnv: registryURL})
	if _, body := run.open("/ui/local/reservations"); !strings.Contains(body, "sql-site") {
		t.Errorf("reservations = %s", body)
	}
	if status, body := run.open("/ui/local/history"); status != http.StatusOK || !strings.Contains(body, "reserve") {
		t.Errorf("history: status = %d, body = %s", status, body)
	}
	run.end()
}

// A broken part of a registry is for the pages to report, not a reason to
// refuse to serve the rest.
func TestUIServesARegistryWithABrokenMap(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeAggregateRegistry(t, dir, localTailnet,
		`{"siteIDs":{"1":"hq-site"},"serviceAddresses":{"not-an-address":"svc:web"}}`)
	run := startUI(t, nil, "--registry-dir", dir)
	status, body := run.open("/ui/local/reservations")
	if status != http.StatusOK || !strings.Contains(body, "hq-site") || !strings.Contains(body, "Unreadable") {
		t.Errorf("status = %d, body = %s", status, body)
	}
	run.end()
}

func TestUIReportsLiveViewsAsUnavailable(t *testing.T) {
	t.Parallel()
	run := startUI(t, nil, "--registry-dir", uiDirectory(t))
	_, drift := run.open("/ui/local/drift")
	if !strings.Contains(drift, "No scheduled comparison runs here") || strings.Contains(drift, "0 rows") ||
		strings.Contains(drift, "drift-tailnet") {
		t.Errorf("drift page = %s", drift)
	}
	_, pools := run.open("/ui/local/pools")
	if !strings.Contains(pools, "no comparison with the live tailnet runs here") ||
		strings.Contains(pools, "drift run") {
		t.Errorf("pools page = %s", pools)
	}
	run.end()
}

func TestUIPrintsItsAddressUnderStrict(t *testing.T) {
	t.Parallel()
	// startUI returns only once the address is on stdout, with the run alive.
	run := startUI(t, nil, "--registry-dir", uiDirectory(t), "--strict")
	if status, _ := run.open(""); status != http.StatusOK {
		t.Errorf("status = %d", status)
	}
	if code := run.end(); code != exitOK {
		t.Errorf("exit = %d: %s", code, run.stderr)
	}
}

func TestUIAcceptsYes(t *testing.T) {
	t.Parallel()
	run := startUI(t, nil, "--registry-dir", uiDirectory(t), "--yes")
	if code := run.end(); code != exitOK {
		t.Errorf("exit = %d: %s", code, run.stderr)
	}
}

func TestUISanitizedPagesAndAWorkingAddress(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		env   map[string]string
		extra []string
	}{
		"identity flag": {extra: []string{"--sanitize", "identity"}},
		"strict flag":   {extra: []string{"--sanitize", "strict"}},
		"environment":   {env: map[string]string{sanitize.LevelEnv: "strict"}},
		"human output":  {extra: []string{"--sanitize", "strict", "--format", formatHuman}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := uiDirectory(t)
			run := startUI(t, test.env, append([]string{"--registry-dir", dir}, test.extra...)...)
			status, overview := run.open("")
			if status != http.StatusOK {
				t.Fatalf("the printed address gave %d: %s", status, overview)
			}
			// A sanitized page links the registry by its placeholder.
			_, after, found := strings.Cut(overview, `href="/ui/`)
			placeholder, _, _ := strings.Cut(after, "/")
			if !found || placeholder == localTailnet {
				t.Fatalf("overview link = %q", placeholder)
			}
			status, body := run.open("/ui/" + placeholder + "/reservations")
			if status != http.StatusOK || strings.Contains(body, "hq-site") || strings.Contains(body, "netops") {
				t.Errorf("status = %d, body = %s", status, body)
			}
			if strings.Contains(run.stdout.String(), dir) {
				t.Errorf("stdout names the registry directory: %s", run.stdout)
			}
			run.end()
			if strings.Contains(run.stderr.String(), run.address.Query().Get("key")) {
				t.Errorf("stderr holds the secret: %s", run.stderr)
			}
		})
	}
}

// fileRegistryToRehearse returns a directory and the URL of the registry in it.
func fileRegistryToRehearse(t *testing.T) (string, string) {
	t.Helper()
	dir := uiDirectory(t)
	return dir, "file://" + dir
}

func sqliteRegistryToRehearse(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	registryURL := "sqlite://" + filepath.Join(dir, "tsipam.db")
	if code, _, stderr := runWith(t, nil, commandSiteID, "reserve", "7", "sql-site",
		"--registry", registryURL); code != exitOK {
		t.Fatalf("seeding: %s", stderr)
	}
	return dir, registryURL
}

func TestUIDryRunChangesNothing(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(*testing.T) (string, string){
		"file": fileRegistryToRehearse, "sqlite": sqliteRegistryToRehearse,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, registryURL := prepare(t)
			before := directoryFiles(t, dir)
			run := startUI(t, nil, "--registry", registryURL, "--dry-run")
			run.open("/ui/local/reservations")
			if code := run.end(); code != exitOK {
				t.Fatalf("exit = %d: %s", code, run.stderr)
			}
			document, err := decodeDocument([]byte(run.stdout.String()))
			if err != nil || document.Meta["dry_run"] != true {
				t.Errorf("stdout = %s, %v", run.stdout, err)
			}
			if !strings.Contains(run.stdout.String(), "dry run: would change nothing: serving the registry at ") {
				t.Errorf("stdout does not say it is a rehearsal: %s", run.stdout)
			}
			if after := directoryFiles(t, dir); !maps.Equal(before, after) {
				t.Errorf("the directory changed: %d files before, %d after", len(before), len(after))
			}
		})
	}
}

// firstSchemaRegistry returns the path of a database at the first SQLite
// schema.
func firstSchemaRegistry(t *testing.T) string {
	t.Helper()
	script, err := os.ReadFile(filepath.Join(
		moduleRoot, "internal", "registry", "sqlitestore", "migrations", "0001_init.sql"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "tsipam.db")
	db := openDatabase(t, path)
	// The application ID is "TSIP", which marks the database as tsipam's.
	if _, err = db.ExecContext(t.Context(), string(script)+`
		PRAGMA application_id = 0x54534950; PRAGMA user_version = 1;
		INSERT INTO tailnets (key, created_at) VALUES ('local', '2026-11-01T00:00:00Z');`); err != nil {
		t.Fatal(err)
	}
	return path
}

func openDatabase(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func schemaVersionOf(t *testing.T, path string) int {
	t.Helper()
	var version int
	if err := openDatabase(t, path).QueryRowContext(t.Context(), "PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	return version
}

// A rehearsal reads as the list commands do, and their read upgrades.
func TestUIDryRunUpgradesAnOlderDatabaseAsListDoes(t *testing.T) {
	t.Parallel()
	listed := firstSchemaRegistry(t)
	if code, _, stderr := runWith(t, nil, commandSiteID, commandList, "--dry-run",
		"--registry", "sqlite://"+listed); code != exitOK {
		t.Fatalf("site-id list: %s", stderr)
	}
	served := firstSchemaRegistry(t)
	run := startUI(t, nil, "--dry-run", "--registry", "sqlite://"+served)
	run.end()
	want := schemaVersionOf(t, listed)
	if got := schemaVersionOf(t, served); want <= 1 || got != want {
		t.Errorf("schema version after ui = %d, after list = %d; want an equal upgrade", got, want)
	}
}

func TestUIVerboseNeverLogsTheSecret(t *testing.T) {
	t.Parallel()
	run := startUI(t, nil, "--registry-dir", uiDirectory(t), "--verbose")
	run.open("")
	run.open("/ui/local/reservations")
	if code := run.end(); code != exitOK {
		t.Fatalf("exit = %d: %s", code, run.stderr)
	}
	if run.stderr.String() == "" {
		t.Fatal("verbose logged nothing, so this test checks nothing")
	}
	run.assertSecretOnlyOnStdout()
}

// TestUISpansHoldNoSecret is not parallel: the runtime's tracer provider is
// process-wide, and another run would replace it.
//
//nolint:paralleltest // see the doc comment
func TestUISpansHoldNoSecret(t *testing.T) {
	run := startUI(t, map[string]string{"AX_OTEL_DEBUG": "1"}, "--registry-dir", uiDirectory(t))
	run.open("")
	run.open("/ui/local/reservations")
	if code := run.end(); code != exitOK {
		t.Fatalf("exit = %d: %s", code, run.stderr)
	}
	if !strings.Contains(run.stderr.String(), `"list_site_ids"`) {
		t.Fatalf("no span of a page read was dumped, so this test checks nothing:\n%s", run.stderr)
	}
	for _, secret := range run.secrets() {
		if strings.Contains(run.stderr.String(), secret) {
			t.Errorf("a span holds %q of the address:\n%s", secret, run.stderr)
		}
	}
}

func needIPv6(t *testing.T) {
	t.Helper()
	probe, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("no IPv6 loopback here: %v", err)
	}
	_ = probe.Close()
}

// Either loopback address may be asked for, and a browser may use either.
func TestUIListensOnBothLoopbackAddresses(t *testing.T) {
	t.Parallel()
	needIPv6(t)
	for _, listen := range []string{"127.0.0.1:0", "[::1]:0"} {
		t.Run(listen, func(t *testing.T) {
			t.Parallel()
			run := startUI(t, nil, "--registry-dir", uiDirectory(t), "--listen", listen)
			for _, loopback := range loopbacks(run.address) {
				conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", loopback)
				if err != nil {
					t.Fatalf("nothing listens on %s: %v", loopback, err)
				}
				_ = conn.Close()
			}
			if status, _ := run.open(""); status != http.StatusOK {
				t.Errorf("status = %d", status)
			}
			run.end()
		})
	}
}

// assertUIRefused runs ui expecting it to end by itself, without a result.
func assertUIRefused(t *testing.T, code string, args ...string) errorObject {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), uiTimeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	exit := runCLI(ctx, append([]string{"ui"}, args...), devicesEnv(nil), &stdout, &stderr, nil)
	if ctx.Err() != nil {
		t.Fatalf("ui served instead of refusing: %s", stdout.String())
	}
	failure := decodeFailure(t, stderr.String())
	if exit != exitUsage || stdout.Len() != 0 || failure.ErrorCode != code {
		t.Errorf("exit = %d, stdout = %q, failure = %+v; want %s", exit, stdout.String(), failure, code)
	}
	return failure
}

func TestUIRefusesOtherListenAddresses(t *testing.T) {
	t.Parallel()
	for name, listen := range map[string]string{
		"every interface": "0.0.0.0:8080",
		"every IPv6":      "[::]:0",
		"a host name":     "localhost:0",
		"a LAN address":   "192.168.1.10:8080",
		"no port":         "127.0.0.1",
		"empty":           "",
		// A browser would not reach it under the run's name.
		"another loopback": "127.0.0.2:0",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := uiDirectory(t)
			before := directoryFiles(t, dir)
			assertUIRefused(t, codeValidationError, "--registry-dir", dir, "--listen="+listen)
			if after := directoryFiles(t, dir); len(after) != len(before) {
				t.Errorf("a refused run left %v", after)
			}
		})
	}
}

func TestUIFailsOnATakenPort(t *testing.T) {
	t.Parallel()
	needIPv6(t)
	for name, test := range map[string]struct{ network, held, asked string }{
		"the address asked for": {"tcp4", "127.0.0.1:0", "127.0.0.1"},
		"the other address":     {"tcp6", "[::1]:0", "127.0.0.1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			taken, err := (&net.ListenConfig{}).Listen(t.Context(), test.network, test.held)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = taken.Close() }()
			_, port, err := net.SplitHostPort(taken.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			assertUIRefused(t, codeCommandFailed,
				"--registry-dir", uiDirectory(t), "--listen", net.JoinHostPort(test.asked, port))
		})
	}
}

func TestUIRefusesAnAbsentOrUnreadableRegistry(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(*testing.T, string) []string{
		"absent file": func(_ *testing.T, dir string) []string { return []string{"--registry-dir", dir} },
		"absent sqlite": func(_ *testing.T, dir string) []string {
			return []string{"--registry", "sqlite://" + filepath.Join(dir, "tsipam.db")}
		},
		"not HuJSON": func(t *testing.T, dir string) []string {
			t.Helper()
			writeAggregateRegistry(t, dir, localTailnet, `{"siteIDs":`)
			return []string{"--registry-dir", dir}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			args := prepare(t, dir)
			before := directoryFiles(t, dir)
			assertUIRefused(t, codeRegistryFailed, args...)
			if after := directoryFiles(t, dir); len(after) != len(before) {
				t.Errorf("a refused run created files: %v", after)
			}
		})
	}
}

func TestUIRefusalsAreSanitized(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "path-private")
	failure := assertUIRefused(t, codeRegistryFailed,
		"--registry-dir", dir, "--tailnet", "tailnet-private", "--sanitize", "identity")
	if text := failure.Message + failure.ActionableFix; strings.Contains(text, "private") {
		t.Errorf("the error names an identity: %s", text)
	}
}

func TestUIRefusesConflictingSelectors(t *testing.T) {
	t.Parallel()
	dir := uiDirectory(t)
	assertUIRefused(t, codeValidationError, "--registry-dir", dir, "--registry", "file://"+dir)
}

// failingStdout refuses every write and keeps what was offered.
type failingStdout struct{ offered bytes.Buffer }

func (s *failingStdout) Write(data []byte) (int, error) {
	s.offered.Write(data)
	return 0, errors.New("stdout is closed")
}

// An address nobody saw is useless, so the run ends instead of serving it.
//
// It is not parallel, and holds off the garbage collector, so that the port can
// be tried once: the collector would close a listener the run leaked, and no
// sibling test can be forking a child that holds a copy of it.
//
//nolint:paralleltest // see the doc comment
func TestUIEndsWhenItsAddressCannotBeWritten(t *testing.T) {
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	ctx, cancel := context.WithTimeout(t.Context(), uiTimeout)
	defer cancel()
	var stdout failingStdout
	var stderr bytes.Buffer
	code := runCLI(ctx, []string{"ui", "--registry-dir", uiDirectory(t)}, devicesEnv(nil),
		&stdout, &stderr, nil)
	if ctx.Err() != nil {
		t.Fatal("ui kept serving")
	}
	if failure := decodeFailure(t, stderr.String()); code != exitUsage || failure.ErrorCode != codeOutputFailed {
		t.Errorf("exit = %d, failure = %+v", code, failure)
	}
	offered := addressIn(t, stdout.offered.String())
	for _, secret := range []string{"http://", offered.Hostname(), offered.Query().Get("key")} {
		if strings.Contains(stderr.String(), secret) {
			t.Errorf("the error holds %q of the address: %s", secret, stderr.String())
		}
	}
	// One try each: waiting would let a collector close a listener left open.
	for _, loopback := range loopbacks(offered) {
		if conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", loopback); err == nil {
			_ = conn.Close()
			t.Errorf("%s is still open after the run ended", loopback)
		}
	}
}

func TestUIRunsMatchAfterMasking(t *testing.T) {
	t.Parallel()
	dir := uiDirectory(t)
	for _, format := range []string{formatJSON, formatHuman} {
		first := startUI(t, nil, "--registry-dir", dir, "--format", format)
		second := startUI(t, nil, "--registry-dir", dir, "--format", format)
		a, b := first.stdout.String(), second.stdout.String()
		first.end()
		second.end()
		if a == b {
			t.Errorf("%s: two runs share an address", format)
		}
		// Only the JSON document has fields to mask.
		if format == formatJSON && maskRun(t, a) != maskRun(t, b) {
			t.Errorf("masked runs differ: %s and %s", maskRun(t, a), maskRun(t, b))
		}
	}
}

// A sanitized page and a sanitized list name a site alike when a key is set.
func TestUIUsesTheSanitizeKey(t *testing.T) {
	t.Parallel()
	env := map[string]string{
		sanitize.LevelEnv: "identity",
		sanitize.KeyEnv:   strings.Repeat("0123456789abcdef", 4),
	}
	dir := uiDirectory(t)
	code, stdout, stderr := runWith(t, env, commandSiteID, commandList, "--registry-dir", dir, "--format", formatHuman)
	fields := strings.Fields(stdout)
	if code != exitOK || len(fields) < 2 || fields[1] == "hq-site" {
		t.Fatalf("site-id list = %d, %q, %s", code, stdout, stderr)
	}
	run := startUI(t, env, "--registry-dir", dir)
	_, overview := run.open("")
	_, after, _ := strings.Cut(overview, `href="/ui/`)
	placeholder, _, _ := strings.Cut(after, "/")
	if _, body := run.open("/ui/" + placeholder + "/reservations"); !strings.Contains(body, fields[1]) {
		t.Errorf("the page lacks %q, the list's placeholder:\n%s", fields[1], body)
	}
	run.end()
}

func TestUIIsDescribed(t *testing.T) {
	t.Parallel()
	_, stdout, _ := runWith(t, nil, "-schema")
	var document struct {
		Commands []schemaCommand `json:"commands"`
	}
	if err := json.Unmarshal([]byte(stdout), &document); err != nil {
		t.Fatal(err)
	}
	for _, command := range document.Commands {
		if command.Name != "ui" {
			continue
		}
		var flags []string
		for _, flag := range command.Flags {
			flags = append(flags, flag.Name)
		}
		if got := strings.Join(flags, " "); got != "listen registry registry-dir tailnet" {
			t.Errorf("ui flags = %q", got)
		}
		return
	}
	t.Error("-schema does not list ui")
}
