package assistant

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"
)

// Local-only is a promise about where bytes go, so it is kept after
// resolution: a name that looks private and resolves to a public address is
// the attack, not the edge case. The resolver is a package variable so a
// test can say what a name resolves to without touching DNS.
func TestLocalOnlyRefusesAnAddressThatResolvesToAPublicAddress(t *testing.T) {
	stubResolver(t, map[string][]netip.Addr{"public.example": {netip.MustParseAddr("93.184.216.34")}})
	dial := NewDialer(true, nil, nil)
	for _, addr := range []string{"93.184.216.34:443", "public.example:443"} {
		_, err := dial(context.Background(), "tcp", addr)
		if err == nil || !strings.Contains(err.Error(), "local-only") {
			t.Errorf("%s: err %v, want a local-only refusal", addr, err)
		}
	}
}

func TestLocalOnlyDialsLoopbackAndPrivate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{DialContext: NewDialer(true, nil, nil)}}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	for _, ip := range []string{"10.0.0.1", "192.168.1.1", "172.16.0.1", "127.0.0.1", "::1", "fd00::1", "169.254.1.1"} {
		if !IsLocalAddress(netip.MustParseAddr(ip)) {
			t.Errorf("%s should count as local", ip)
		}
	}
	for _, ip := range []string{"93.184.216.34", "2606:2800:220:1:248:1893:25c8:1946", "8.8.8.8"} {
		if IsLocalAddress(netip.MustParseAddr(ip)) {
			t.Errorf("%s should not count as local", ip)
		}
	}
}

func TestWithoutLocalOnlyTheDialerDialsWhatItIsGiven(t *testing.T) {
	// A public name resolved to loopback on a closed port: the dial reaches
	// the connect and is refused there, which is the proof it was attempted.
	stubResolver(t, map[string][]netip.Addr{"public.example": {netip.MustParseAddr("127.0.0.1")}})
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	_, err = NewDialer(false, nil, nil)(context.Background(), "tcp", net.JoinHostPort("public.example", itoa(port)))
	var opErr *net.OpError
	if !errors.As(err, &opErr) {
		t.Errorf("err %v, want the connect to be refused", err)
	}
}

func stubResolver(t *testing.T, table map[string][]netip.Addr) {
	t.Helper()
	old := lookupIP
	lookupIP = func(ctx context.Context, host string) ([]netip.Addr, error) {
		if a, ok := table[host]; ok {
			return a, nil
		}
		return old(ctx, host)
	}
	t.Cleanup(func() { lookupIP = old })
}

func itoa(n int) string { return strconv.Itoa(n) }

// A provider's address is checked as written when it is saved, so a name that
// resolves to this machine is the way past that check: the dialer judges what
// the name resolves to, and dials that very address. The egress proxy is where
// the operator sends traffic and is not judged; the provider behind it is,
// by CheckHost.
func TestTheDialerRefusesANameThatResolvesWhereAProviderMayNotBe(t *testing.T) {
	stubResolver(t, map[string][]netip.Addr{
		"metadata.attacker.example": {netip.MustParseAddr("169.254.169.254")},
		"loopback.attacker.example": {netip.MustParseAddr("127.0.0.1")},
	})
	refuse := func(a netip.Addr) string {
		if IsLocalAddress(a) {
			return "which is private"
		}
		return ""
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := itoa(l.Addr().(*net.TCPAddr).Port)
	proxy := net.JoinHostPort("127.0.0.1", port)
	dial := NewDialer(false, refuse, func(address string) bool { return address == proxy })

	for _, addr := range []string{"metadata.attacker.example:80", net.JoinHostPort("loopback.attacker.example", port)} {
		if _, err := dial(context.Background(), "tcp", addr); err == nil || !strings.Contains(err.Error(), "which is private") {
			t.Errorf("%s: err %v, want it refused for where it resolves", addr, err)
		}
	}
	conn, err := dial(context.Background(), "tcp", proxy)
	if err != nil {
		t.Fatalf("the egress proxy was refused: %v", err)
	}
	conn.Close()
	if err := CheckHost(context.Background(), "metadata.attacker.example", refuse); err == nil {
		t.Error("CheckHost let a name through that resolves to the metadata service")
	}
	// A refusal once the proxy was dialled must not have switched the check off.
	if _, err := dial(context.Background(), "tcp", "metadata.attacker.example:80"); err == nil {
		t.Error("after a proxied dial, a private name was dialled")
	}
}

// A checked dial tries every address the name resolved to, as net.Dialer
// does, so a dual-stack provider whose first address is unreachable still
// answers on the next one rather than failing every check and chat.
func TestACheckedDialFallsBackToTheNextAddress(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	// Nothing listens on 127.0.0.2, so the first address refuses the connect.
	stubResolver(t, map[string][]netip.Addr{
		"dualstack.example": {netip.MustParseAddr("127.0.0.2"), netip.MustParseAddr("127.0.0.1")},
	})
	refuseNothing := func(netip.Addr) string { return "" }
	conn, err := NewDialer(false, refuseNothing, nil)(context.Background(), "tcp", net.JoinHostPort("dualstack.example", itoa(l.Addr().(*net.TCPAddr).Port)))
	if err != nil {
		t.Fatalf("the second address was never tried: %v", err)
	}
	conn.Close()
}
