//go:build smoke

package smoke_test

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

const uiTimeout = 30 * time.Second

// TestWebUI covers the README's ui example: it prints one address, serves the
// registry there, and ends successfully when interrupted.
func TestWebUI(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("a test cannot send a process an interrupt on windows")
	}
	reg := newRegistry(t)
	expect(t, run(t, nil, reg.args("site-id", "reserve", "1", "hq-vpc")...), exitOK)

	cmd := exec.CommandContext(t.Context(), binary(), reg.args("ui")...)
	cmd.Env = scrubbedEnv(nil)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	reader := bufio.NewReader(stdout)
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("reading the address: %v; stderr: %s", err, stderr.String())
	}
	printed := regexp.MustCompile(
		`^serving the registry at (http://tsipam-[0-9a-f]{32}\.localhost:\d+/\?key=[\w-]{43}); press Ctrl-C to stop\n$`,
	).FindStringSubmatch(line)
	if printed == nil {
		t.Fatalf("stdout = %q", line)
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	// A browser reaches a name under localhost at a loopback address itself; the
	// system resolver need not know it.
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			_, port, splitErr := net.SplitHostPort(address)
			if splitErr != nil {
				return nil, splitErr
			}
			return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
		},
	}
	t.Cleanup(transport.CloseIdleConnections)
	browser := &http.Client{Jar: jar, Timeout: uiTimeout, Transport: transport}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, printed[1], nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := browser.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	page, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || !strings.Contains(string(page), defaultAlias) {
		t.Errorf("overview: status = %d, body:\n%s", response.StatusCode, page)
	}

	if err = cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		rest, readErr := io.ReadAll(reader)
		if readErr == nil && len(rest) != 0 {
			t.Errorf("stdout holds more than the address: %q", rest)
		}
		done <- cmd.Wait()
	}()
	select {
	case err = <-done:
	case <-time.After(uiTimeout):
		t.Fatalf("ui outlived the interrupt; stderr: %s", stderr.String())
	}
	if err != nil || stderr.Len() != 0 {
		t.Errorf("exit = %v, stderr = %q; want success", err, stderr.String())
	}
}
