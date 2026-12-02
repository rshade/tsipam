package localui_test

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"sync"
	"syscall"
	"testing"

	"github.com/rshade/tsipam/internal/localui"
)

// sockets listens for real, except that fail decides which binds go wrong.
type sockets struct {
	mu    sync.Mutex
	fail  func(network string, nth int) error
	binds map[string]int
	open  []string
}

func (s *sockets) listen(ctx context.Context, network, address string) (net.Listener, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.binds == nil {
		s.binds = map[string]int{}
	}
	s.binds[network]++
	if err := s.fail(network, s.binds[network]); err != nil {
		return nil, &net.OpError{Op: "listen", Net: network, Err: os.NewSyscallError("bind", err)}
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, network, address)
	if err == nil {
		s.open = append(s.open, listener.Addr().String())
	}
	return listener, err
}

func (s *sockets) assertAllClosed(t *testing.T) {
	t.Helper()
	for _, address := range s.open {
		assertNotListening(t, address)
	}
}

// onIPv6 fails the IPv6 binds that when accepts.
func onIPv6(failure error, when func(nth int) bool) *sockets {
	return &sockets{fail: func(network string, nth int) error {
		if network == "tcp6" && when(nth) {
			return failure
		}
		return nil
	}}
}

func always(int) bool { return true }

func TestAPortHeldOnTheOtherAddressIsReplaced(t *testing.T) {
	t.Parallel()
	needIPv6(t)
	host := onIPv6(syscall.EADDRINUSE, func(nth int) bool { return nth == 1 })
	server, err := localui.ListenUsing(t.Context(), netip.MustParseAddrPort(anyPort), host.listen)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()
	if host.binds["tcp4"] != 2 || host.binds["tcp6"] != 2 {
		t.Errorf("binds = %v, want a second try on both", host.binds)
	}
	assertNotListening(t, host.open[0])
}

func TestAGivenPortIsNotReplaced(t *testing.T) {
	t.Parallel()
	free, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp4", anyPort)
	if err != nil {
		t.Fatal(err)
	}
	address := netip.MustParseAddrPort(free.Addr().String())
	_ = free.Close()
	host := onIPv6(syscall.EADDRINUSE, always)
	server, err := localui.ListenUsing(t.Context(), address, host.listen)
	if err == nil {
		_ = server.Close()
		t.Fatal("listening succeeded without the other address")
	}
	if host.binds["tcp4"] != 1 {
		t.Errorf("binds = %v, want one try of the given port", host.binds)
	}
	host.assertAllClosed(t)
}

// Any failure but a missing address may mean another program holds it.
func TestAFailureOnTheOtherAddressIsFatal(t *testing.T) {
	t.Parallel()
	for name, failure := range map[string]error{
		"in use": syscall.EADDRINUSE, "refused": syscall.EACCES, "out of files": syscall.EMFILE,
		"windows, in use": syscall.Errno(10048), "windows, refused": syscall.Errno(10013),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			host := onIPv6(failure, always)
			server, err := localui.ListenUsing(t.Context(), netip.MustParseAddrPort(anyPort), host.listen)
			if err == nil {
				_ = server.Close()
				t.Fatal("listening succeeded without the other address")
			}
			// The search for a port ends.
			if tries := host.binds["tcp4"]; tries < 2 || tries > 100 {
				t.Errorf("binds = %v", host.binds)
			}
			host.assertAllClosed(t)
		})
	}
}

// Where there is no such address, no other program can hold it.
func TestAHostWithoutTheOtherAddressServesOnOne(t *testing.T) {
	t.Parallel()
	for name, failure := range map[string]error{
		"no address": syscall.EADDRNOTAVAIL, "no family": syscall.EAFNOSUPPORT,
		"no protocol": syscall.EPROTONOSUPPORT, "windows, no address": syscall.Errno(10049),
		"windows, no family": syscall.Errno(10047), "windows, no protocol": syscall.Errno(10043),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			host := onIPv6(failure, always)
			server, err := localui.ListenUsing(t.Context(), netip.MustParseAddrPort(anyPort), host.listen)
			if err != nil {
				t.Fatal(err)
			}
			r := start(t, server, &recorder{}, pages())
			response, body := r.get(t, "/", "", r.session())
			if response.StatusCode != http.StatusOK || body != pageBody || host.binds["tcp4"] != 1 {
				t.Errorf("status = %d, body = %q, binds = %v", response.StatusCode, body, host.binds)
			}
			r.stop()
			if err = r.ended(t); err != nil {
				t.Errorf("Serve = %v, want nil", err)
			}
		})
	}
}

// The address asked for has no fallback.
func TestAHostWithoutTheAskedAddressFails(t *testing.T) {
	t.Parallel()
	host := onIPv6(syscall.EADDRNOTAVAIL, always)
	server, err := localui.ListenUsing(t.Context(), netip.MustParseAddrPort("[::1]:0"), host.listen)
	if err == nil {
		_ = server.Close()
		t.Fatal("listening succeeded without the asked address")
	}
	if host.binds["tcp4"] != 0 {
		t.Errorf("binds = %v", host.binds)
	}
}

// Anything wider would offer the registry to the network.
func TestListensOnTheLoopbackAddressesOnly(t *testing.T) {
	t.Parallel()
	needIPv6(t)
	for _, asked := range []string{anyPort, "[::1]:0"} {
		server, _ := listen(t, asked)
		address, err := url.Parse(server.URL())
		if err != nil {
			t.Fatal(err)
		}
		got := server.ListenerAddresses()
		slices.Sort(got)
		want := []string{net.JoinHostPort("127.0.0.1", address.Port()), net.JoinHostPort("::1", address.Port())}
		if !slices.Equal(got, want) {
			t.Errorf("asked %s, listening on %v, want %v", asked, got, want)
		}
	}
}

// An address the run no longer serves would be free for another program.
func TestOneFailedListenerEndsTheRun(t *testing.T) {
	t.Parallel()
	needIPv6(t)
	for index := range 2 {
		server, log := listen(t, anyPort)
		address, err := url.Parse(server.URL())
		if err != nil {
			t.Fatal(err)
		}
		if err = server.CloseListener(index); err != nil {
			t.Fatal(err)
		}
		r := start(t, server, log, pages())
		if err = r.ended(t); err == nil {
			t.Errorf("listener %d: Serve = nil after it failed", index)
		}
		assertNotListening(t, net.JoinHostPort("127.0.0.1", address.Port()))
		assertNotListening(t, net.JoinHostPort("::1", address.Port()))
	}
}
