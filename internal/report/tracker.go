package report

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Tracker has no SDK, ambient event context, breadcrumbs or host discovery.
// Transport is replaceable for isolated HTTPS tests; redirects stay disabled.
type Tracker struct {
	endpoint  string
	key       string
	host      string
	identity  string
	Transport http.RoundTripper
}

var trackerKey = regexp.MustCompile(`^[A-Za-z0-9_-]{1,200}$`)
var trackerPath = regexp.MustCompile(`^/(?:[A-Za-z0-9_-]+/)*[0-9]+$`)

// NewTracker returns nil for the default, empty destination. Invalid DSNs are
// never included in errors, since they contain credentials.
func NewTracker(dsn string) (*Tracker, error) {
	if dsn == "" {
		return nil, nil
	}
	bad := errors.New("invalid report destination")
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || len(u.Host) > 260 || u.User == nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" || !trackerPath.MatchString(u.Path) {
		return nil, bad
	}
	key := u.User.Username()
	if _, password := u.User.Password(); password || !trackerKey.MatchString(key) {
		return nil, bad
	}
	i := strings.LastIndex(u.Path, "/")
	u.Path = u.Path[:i] + "/api/" + u.Path[i+1:] + "/store/"
	u.User = nil
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &Tracker{endpoint: u.String(), key: key, host: u.Host, identity: fmt.Sprintf("%x", sha256.Sum256([]byte(dsn))), Transport: transport}, nil
}

func (t *Tracker) Host() string { return t.host }

// Identity binds stored consent to the exact destination, including project/key.
func (t *Tracker) Identity() string { return t.identity }

// TrackerEvent is an exhaustive allowlist. Never serialize a Draft or notice:
// both may contain navigation URLs, and a notice also contains private identity.
type TrackerEvent struct {
	EventID     string       `json:"event_id"`
	Message     string       `json:"message"`
	Tags        trackerTags  `json:"tags"`
	Fingerprint []string     `json:"fingerprint"`
	Extra       trackerExtra `json:"extra"`
}
type trackerTags struct {
	Version      string `json:"hataori_version"`
	OS           string `json:"os"`
	Architecture string `json:"architecture"`
	Adapter      string `json:"adapter"`
	CLIVersion   string `json:"cli_version"`
	Operation    string `json:"operation"`
}
type trackerExtra struct {
	State   string `json:"state"`
	Date    string `json:"date"`
	Summary string `json:"summary"`
}

// Event uses Build metadata and validates the summary against those facts. The
// grouping key is the same hash the private offer uses across instances.
func Event(d Draft, fingerprint string) ([]byte, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, errors.New("report event identity unavailable")
	}
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	e := TrackerEvent{EventID: hex.EncodeToString(id[:]), Message: d.Title + "\n" + d.Reason,
		Tags:        trackerTags{d.Version, d.OS, d.Architecture, d.Adapter, d.CLIVersion, d.Operation},
		Fingerprint: []string{fingerprint}, Extra: trackerExtra{d.State, d.Date, TrackerSummary(d, d.Summary)}}
	return json.Marshal(e)
}

// Send performs exactly one bounded POST. A lost response may already represent
// acceptance, so no status, redirect or network error causes an automatic retry.
// Callers must durably reserve the attempt before calling this method.
func (t *Tracker) Send(ctx context.Context, event []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// A non-rewindable body prevents even transport-level replay.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.endpoint, struct{ *bytes.Buffer }{bytes.NewBuffer(event)})
	if err != nil {
		return errors.New("report request could not be prepared")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Sentry-Auth", "Sentry sentry_version=7, sentry_key="+t.key)
	client := &http.Client{Transport: t.Transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("tracker delivery is unconfirmed; not retried")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("tracker did not confirm delivery; not retried")
	}
	return nil
}
