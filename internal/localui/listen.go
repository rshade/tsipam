package localui

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"syscall"
)

// portAttempts bounds the search for a port the system picks that is free on
// both loopback addresses.
const portAttempts = 10

// Windows reports a missing address or family under its own numbers.
const (
	errWindowsNoProtocol = syscall.Errno(10043)
	errWindowsNoFamily   = syscall.Errno(10047)
	errWindowsNoAddress  = syscall.Errno(10049)
)

var (
	errNotLoopback = errors.New(
		"the listen address must be 127.0.0.1 or [::1] with a port, such as 127.0.0.1:0",
	)
	errOtherAddress = errors.New("listening for the web UI on the other loopback address")
)

type listenFunc func(ctx context.Context, network, address string) (net.Listener, error)

// ParseListen reads a listen address: 127.0.0.1 or ::1 with a port. Host names
// and every other address are refused.
func ParseListen(value string) (netip.AddrPort, error) {
	parsed, err := netip.ParseAddrPort(value)
	if err != nil {
		return netip.AddrPort{}, errNotLoopback
	}
	return loopback(parsed)
}

// loopback accepts the two addresses a browser uses for a name under localhost.
func loopback(addr netip.AddrPort) (netip.AddrPort, error) {
	ip := addr.Addr().Unmap()
	if ip != ipv4Loopback() && ip != netip.IPv6Loopback() {
		return netip.AddrPort{}, errNotLoopback
	}
	return netip.AddrPortFrom(ip, addr.Port()), nil
}

func ipv4Loopback() netip.Addr { return netip.AddrFrom4([4]byte{127, 0, 0, 1}) }

// bind takes one port on both loopback addresses. A browser may use either for
// the run's host name, so an address left free would let another program answer
// for it and receive the secret. wanted is bound first and gives the port.
func bind(ctx context.Context, wanted netip.AddrPort, listen listenFunc) ([]net.Listener, uint16, error) {
	for attempt := 1; ; attempt++ {
		listeners, port, err := bindBoth(ctx, wanted, listen)
		// A port the system picked can be held on the other address.
		if wanted.Port() == 0 && attempt < portAttempts && errors.Is(err, errOtherAddress) {
			continue
		}
		return listeners, port, err
	}
}

func bindBoth(ctx context.Context, wanted netip.AddrPort, listen listenFunc) ([]net.Listener, uint16, error) {
	first, err := listenOn(ctx, wanted, listen)
	if err != nil {
		return nil, 0, fmt.Errorf("listening for the web UI: %w", err)
	}
	bound, err := netip.ParseAddrPort(first.Addr().String())
	if err != nil {
		return nil, 0, errors.Join(fmt.Errorf("reading the web UI address: %w", err), first.Close())
	}
	other := netip.IPv6Loopback()
	if wanted.Addr() == other {
		other = ipv4Loopback()
	}
	second, err := listenOn(ctx, netip.AddrPortFrom(other, bound.Port()), listen)
	switch {
	case err == nil:
		return []net.Listener{first, second}, bound.Port(), nil
	case absent(err):
		return []net.Listener{first}, bound.Port(), nil
	default:
		return nil, 0, errors.Join(fmt.Errorf("%w: %w", errOtherAddress, err), first.Close())
	}
}

func listenOn(ctx context.Context, addr netip.AddrPort, listen listenFunc) (net.Listener, error) {
	network := "tcp4"
	if addr.Addr().Is6() {
		network = "tcp6"
	}
	return listen(ctx, network, addr.String())
}

// absent reports that the host has no such loopback address, so no other
// program can hold it either. Every other failure may mean one does.
func absent(err error) bool {
	return slices.ContainsFunc([]error{
		syscall.EADDRNOTAVAIL, syscall.EAFNOSUPPORT, syscall.EPROTONOSUPPORT,
		errWindowsNoAddress, errWindowsNoFamily, errWindowsNoProtocol,
	}, func(target error) bool { return errors.Is(err, target) })
}
