package link

import (
	"context"
	"errors"
	"net"
	"net/netip"
)

const (
	ownUser    = 1
	otherUser  = 2
	callerIP   = "100.64.0.2"
	strangerIP = "100.64.0.3"
	taggedIP   = "100.64.0.4"
)

type fakeTailscale struct {
	status    Tailnet
	statusErr error
	callers   map[string]Caller
	hold      chan struct{}
}

func (f *fakeTailscale) Status(context.Context) (Tailnet, error) {
	return f.status, f.statusErr
}

func (f *fakeTailscale) Whois(_ context.Context, address string) (Caller, error) {
	if f.hold != nil {
		<-f.hold
	}
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return Caller{}, err
	}
	who, ok := f.callers[host]
	if !ok {
		return Caller{}, errors.New("peer not found")
	}
	return who, nil
}

func newCaller(id string, user int64, tags ...string) Caller {
	var who Caller
	who.Node.StableID, who.Node.Name, who.Node.Tags, who.UserProfile.ID = id, id, tags, user
	return who
}

func serverTailscale() *fakeTailscale {
	return &fakeTailscale{
		status: Tailnet{Self: Node{ID: "self", UserID: ownUser, TailscaleIPs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}},
		callers: map[string]Caller{
			callerIP:   newCaller("laptop", ownUser),
			strangerIP: newCaller("friend", otherUser),
			taggedIP:   newCaller("server", ownUser, "tag:server"),
		},
	}
}

func clientTailscale(name string) *fakeTailscale {
	loopback := []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	return &fakeTailscale{status: Tailnet{
		Self: Node{ID: "laptop", UserID: ownUser, TailscaleIPs: []netip.Addr{netip.MustParseAddr(callerIP)}},
		Peer: map[string]Node{"key": {ID: "pc-node", HostName: name, DNSName: name + ".example.ts.net.", UserID: ownUser, TailscaleIPs: loopback}},
	}}
}

type remoteAddrListener struct {
	net.Listener
	remoteIP string
}

func (l remoteAddrListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return remoteAddrConn{Conn: conn, remote: &net.TCPAddr{IP: net.ParseIP(l.remoteIP), Port: 41000}}, nil
}

type remoteAddrConn struct {
	net.Conn
	remote net.Addr
}

func (c remoteAddrConn) RemoteAddr() net.Addr { return c.remote }
