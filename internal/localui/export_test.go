package localui

import (
	"context"
	"net"
	"net/netip"
)

// Addressed reports whether a server named name on port accepts a request
// addressed to host. A test cannot bind port 80, whose Host headers differ.
func Addressed(name string, port uint16, host string) bool {
	return (&Server{name: name, port: port}).addressed(host)
}

// ListenUsing is Listen over a listen function a test controls, for the failures
// a host's own sockets cannot be made to give.
func ListenUsing(
	ctx context.Context, addr netip.AddrPort,
	listen func(ctx context.Context, network, address string) (net.Listener, error),
) (*Server, error) {
	return listenWith(ctx, addr, nil, listen)
}

// CloseListener makes one of the server's listeners fail.
func (s *Server) CloseListener(index int) error { return s.listeners[index].Close() }

// ListenerAddresses are the addresses the server holds.
func (s *Server) ListenerAddresses() []string {
	addresses := make([]string, len(s.listeners))
	for i, listener := range s.listeners {
		addresses[i] = listener.Addr().String()
	}
	return addresses
}
