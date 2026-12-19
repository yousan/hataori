package dashboard

import (
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/yousan/hataori/internal/control"
)

// PrivateURLRoute describes an explicit browser location and route, not an
// access grant or a network plan. Device is "instance", "computer" or "phone".
type PrivateURLRoute struct {
	Way    control.Way
	URL    string
	Device string
	// ForwardTo is the instance-side TCP destination of an explicitly chosen
	// SSH forward. Only a computer using the local listener may name it. The
	// browser URL is then on that computer, not on the instance or a phone.
	// The destination must use the actual numeric bound address: a hostname
	// cannot prove which listener receives the forwarded connection.
	ForwardTo string
	// Proxy is the expected immediate proxy peer IP, or empty for a direct
	// connection. It must match the selected listener's existing policy.
	Proxy string
}

// CheckPrivateURL checks compatibility with this server's currently observed
// browser listener. It performs no network probe, issues no link and grants no
// access. Success does not prove DNS, certificates, VPN privacy, proxy/forward
// availability or client reachability. It is not reusable readiness evidence:
// integration must revalidate readiness and authority when issuing/exchanging
// a link. Native owner access is never a browser route.
func (s *Server) CheckPrivateURL(route PrivateURLRoute) error {
	s.requestMu.Lock()
	defer s.requestMu.Unlock()
	if !s.memberReadyLocked(route.Way) {
		return errors.New("dashboard: selected browser listener is not serving")
	}
	l, err := s.listenerOf(route.Way)
	if err != nil || l == nil || l.native != nil || l.base == nil || l.ln == nil {
		return errors.New("dashboard: selected browser listener is unavailable")
	}
	// The constructors have already enforced TLS and bind policy. Reuse their
	// accepted base and proxy, plus the actual bound address, never a config
	// value or an arbitrary URL's response, as the observation.
	return matchPrivateURL(route, l, l.ln.Addr().String())
}

// matchPrivateURL is a pure comparison against an observed listener policy.
func matchPrivateURL(route PrivateURLRoute, l *listener, bound string) error {
	refuse := func() error { return errors.New("dashboard: private URL does not match the selected listener route") }
	if route.Device != "instance" && route.Device != "computer" && route.Device != "phone" {
		return refuse()
	}
	// Do not return parseBase's error: supplied URLs can contain credentials or
	// link fragments, which must never be copied into diagnostics.
	u, err := parseBase("", route.URL)
	if err != nil || !privateURLPortOK(u) || !l.hostOK(u.Host) || !l.originOK(u.String(), u.Host) {
		return refuse()
	}
	if l.proxy == nil {
		if route.Proxy != "" {
			return refuse()
		}
	} else if ip := net.ParseIP(route.Proxy); ip == nil || !ip.Equal(l.proxy) {
		return refuse()
	}
	switch route.Way {
	case control.WayLocal:
		if route.Device == "phone" || u.Scheme != "http" || route.Proxy != "" {
			return refuse()
		}
		if route.Device == "computer" {
			// A different client-side port is allowed only with an explicit
			// forwarding destination matching the actual instance listener.
			if route.ForwardTo == "" || !privateURLDestination(route.ForwardTo, bound) {
				return refuse()
			}
		} else if route.ForwardTo != "" || !privateURLDestination(privateURLAddress(u), bound) {
			return refuse()
		}
	case control.WayWeb:
		if route.ForwardTo != "" || u.Scheme != "https" {
			return refuse()
		}
		// A loopback web address still belongs to the instance; HTTPS does
		// not turn it into a phone's or another computer's local address.
		if route.Device != "instance" && !privateURLRemoteHost(u.Hostname()) {
			return refuse()
		}
	default:
		return refuse()
	}
	return nil
}

func privateURLPortOK(u *url.URL) bool {
	port := u.Port()
	if port == "" {
		return u.Hostname() != "" && u.Host[len(u.Host)-1] != ':'
	}
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n != 0 && strconv.FormatUint(n, 10) == port
}

func privateURLAddress(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = "80" // Used only for the plain HTTP loopback listener.
	}
	return net.JoinHostPort(u.Hostname(), port)
}

// Match the actual port and numeric loopback address without resolving names.
// Accepting localhost as an HTTP Host does not establish its TCP destination:
// it may resolve to another address/family with a different listener.
func privateURLDestination(destination, bound string) bool {
	host, port, err := net.SplitHostPort(destination)
	if err != nil {
		return false
	}
	ip, boundPort, err := net.SplitHostPort(bound)
	actual, target := net.ParseIP(ip), net.ParseIP(host)
	if err != nil || port != boundPort || actual == nil || !actual.IsLoopback() || target == nil {
		return false
	}
	return target.Equal(actual)
}

// A browser can reinterpret localhost suffixes and noncanonical IPv4 spellings
// as its own machine. Reject ambiguous numeric names rather than implementing
// a second URL parser or resolving them. This only narrows helper acceptance;
// the listener's Host/Origin policy is untouched.
func privateURLRemoteHost(host string) bool {
	// A browser's IDNA conversion can turn Unicode spellings into localhost
	// or a numeric IP. Require the already-ASCII form rather than guessing
	// that conversion (or accepting a Host different from the served policy).
	for _, r := range host {
		if r > 127 {
			return false
		}
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return !ip.IsLoopback() && !ip.IsUnspecified()
	}
	if strings.Contains(host, ":") { // Invalid or zoned IP literal.
		return false
	}
	last := host[strings.LastIndexByte(host, '.')+1:]
	return last != "" && strings.Trim(last, "0123456789") != "" && !strings.HasPrefix(last, "0x")
}
