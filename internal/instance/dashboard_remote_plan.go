package instance

import (
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

var (
	ErrRemotePlanInvalid = errors.New("dashboard remote plan: invalid configuration or private route choice")
	ErrRemotePlanStale   = errors.New("dashboard remote plan: configuration or plan changed; inspect a new plan")
)

// RemoteDashboardChoice is non-secret intent, not evidence that a route is
// private or reachable. Device identifies where URL will be opened; an SSH
// localhost URL belongs to that computer, never to the instance machine.
// DNS names are owner-declared private routes: this helper does no DNS lookup
// and cannot distinguish a private proxy from public sharing at the same name.
type RemoteDashboardChoice struct {
	Route  string `json:"route"`
	Device string `json:"device"`
	URL    string `json:"url"`
}

const (
	RemoteRouteSSH           = "ssh-forward"
	RemoteRouteVPN           = "private-vpn"
	RemoteRouteHTTPS         = "internal-https"
	RemoteDeviceComputer     = "computer"
	RemoteDevicePhone        = "phone"
	RemotePlanUnverified     = "unverified"
	RemoteActionSSH          = "owner-configure-ssh-forward"
	RemoteActionPrivateRoute = "owner-configure-private-route"
)

// RemoteDashboardPlan describes the owner's next action only. It contains no
// source configuration or bearer link. Status is always explicitly unverified;
// neither its fingerprint nor ValidateRemoteDashboardPlan grants access,
// verifies listener policy, or authorizes applying network changes. Persistence,
// owner/member authorization and listener verification belong to integration.
type RemoteDashboardPlan struct {
	Choice      RemoteDashboardChoice `json:"choice"`
	BaseVersion string                `json:"base_version"`
	Version     string                `json:"version"`
	Status      string                `json:"status"`
	NextAction  string                `json:"next_action"`
}

// PlanRemoteDashboard is pure: data is supplied by the caller, never read from
// a file. It does not start a forward/proxy, mutate config, resolve a name,
// probe a listener or mint credentials. Missing listeners may be planned, but
// only a separate current-policy verifier can establish network readiness.
func PlanRemoteDashboard(data []byte, choice RemoteDashboardChoice) (RemoteDashboardPlan, error) {
	if _, _, err := setupObject(data); err != nil {
		return RemoteDashboardPlan{}, ErrRemotePlanInvalid
	}
	if _, err := ParseConfig(data); err != nil || !remoteDashboardChoiceValid(choice) {
		return RemoteDashboardPlan{}, ErrRemotePlanInvalid
	}
	action := RemoteActionPrivateRoute
	if choice.Route == RemoteRouteSSH {
		action = RemoteActionSSH
	}
	base := setupSum(data)
	identity, _ := json.Marshal(struct {
		Base   string
		Choice RemoteDashboardChoice
	}{base, choice})
	return RemoteDashboardPlan{
		Choice: choice, BaseVersion: base,
		Version: setupSum(append([]byte("remote-dashboard-v1\x00"), identity...)),
		Status:  RemotePlanUnverified, NextAction: action,
	}, nil
}

// ValidateRemoteDashboardPlan checks exact intent and source freshness only.
// A round-tripped plan must still be unverified. Callers must not treat this
// check as an approval or a readiness check.
func ValidateRemoteDashboardPlan(data []byte, plan RemoteDashboardPlan) error {
	current, err := PlanRemoteDashboard(data, plan.Choice)
	if err != nil {
		return err
	}
	if current != plan {
		return ErrRemotePlanStale
	}
	return nil
}

func remoteDashboardChoiceValid(choice RemoteDashboardChoice) bool {
	if choice.Device != RemoteDeviceComputer && choice.Device != RemoteDevicePhone {
		return false
	}
	// Accept only a dashboard origin, never a sign-in path, query, fragment,
	// userinfo, escaped host or alternate spelling that hides such material.
	u, err := url.Parse(choice.URL)
	if err != nil || u.User != nil || u.Opaque != "" || u.Host == "" ||
		(u.Path != "" && u.Path != "/") || u.RawPath != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		strings.ContainsAny(choice.URL, "#%\\") || u.String() != choice.URL {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return false
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return false
	}
	host := u.Hostname()
	ip, ipErr := netip.ParseAddr(host)
	if strings.HasPrefix(u.Host, "[") && (ipErr != nil || !ip.Is6()) {
		return false
	}
	if ipErr == nil {
		if ip.Zone() != "" {
			return false
		}
		ip = ip.Unmap()
	}
	loopback := host == "localhost" || ipErr == nil && ip.IsLoopback()
	switch choice.Route {
	case RemoteRouteSSH:
		return choice.Device == RemoteDeviceComputer && u.Scheme == "http" && loopback
	case RemoteRouteVPN, RemoteRouteHTTPS:
		// The localhost namespace always names the opening device, even
		// when a subdomain looks like the name of a private dashboard.
		lowerHost := strings.ToLower(host)
		if u.Scheme != "https" || loopback || lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") {
			return false
		}
		if ipErr == nil {
			// Include shared-address space used by private mesh VPNs. Public,
			// wildcard, link-local and multicast literals are never fallbacks.
			return ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip)
		}
		return remoteDashboardDNSName(host)
	default:
		return false
	}
}

func remoteDashboardDNSName(host string) bool {
	// Require a conventional ASCII DNS name, without resolving it. Reject
	// numeric aliases for IPs; DNS privacy must be established separately.
	if len(host) > 253 || !strings.Contains(host, ".") || strings.Trim(host, "0123456789.") == "" {
		return false
	}
	// Browsers treat a final decimal/hexadecimal component as an IPv4
	// address, including mixed aliases such as 0x8.8.8.8. Do not let these
	// reach the DNS intent branch when netip rejects their spelling.
	last := host[strings.LastIndexByte(host, '.')+1:]
	if strings.Trim(last, "0123456789") == "" || strings.HasPrefix(strings.ToLower(last), "0x") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}
