package adminmetrics

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func prometheusTestSettings() PrometheusSettings {
	return PrometheusSettings{BaseURL: "https://metrics.example/prefix", TimeoutSeconds: 10}
}

func TestPrometheusSettingsValid(t *testing.T) {
	for _, base := range []string{"http://localhost:9090", "https://metrics.example/", "https://metrics.example/prefix", "http://127.0.0.1:1", "https://[::1]:65535/prometheus"} {
		for _, seconds := range []int64{1, 10, 300} {
			s := prometheusTestSettings()
			s.BaseURL, s.TimeoutSeconds = base, seconds
			for _, auth := range []string{"none", "bearer", "basic"} {
				s.BearerTokenFile, s.BasicUsernameFile, s.BasicPasswordFile = "", "", ""
				if auth == "bearer" {
					s.BearerTokenFile = "metrics/token"
				} else if auth == "basic" {
					s.BasicUsernameFile, s.BasicPasswordFile = "metrics/user", "metrics/password"
				}
				b, _ := json.Marshal(s)
				got, err := ReadPrometheusSettings(bytes.NewReader(b))
				if err != nil || got != s || got.Timeout() != time.Duration(seconds)*time.Second {
					t.Fatalf("valid %s/%s/%d refused", base, auth, seconds)
				}
			}
		}
	}
}

func TestPrometheusSettingsRefuseUnsafeValues(t *testing.T) {
	for _, base := range []string{"", "/relative", "//metrics.example", "file:///metrics", "ftp://metrics.example", "https:///path", "https://user:fixture-private@metrics.example", "https://metrics.example?token=fixture-private", "https://metrics.example?", "https://metrics.example#fixture-private", "https://metrics.example#", "https://metrics.example:0", "https://metrics.example:65536", "https://metrics.example:", "https://metrics.example:abc", "https://bad host", "https://bad_host", "https://-bad.example", "https://bad..example", "https://[bad]", "https://[metrics.example]", "https://[127.0.0.1]", "https://::1:80", "https://::1", "https://[fe80::1%25eth0]", "https://metrics.example/%zz", "https://metrics.example/%0a", "https://metrics.example/\\evil", "https://metrics.example/%5cevil", " https://metrics.example", "https://metrics.example/ trailing", strings.Repeat("x", 4097)} {
		t.Run(base, func(t *testing.T) {
			s := prometheusTestSettings()
			s.BaseURL = base
			assertPrometheusSettingsRefused(t, s)
		})
	}
	for _, seconds := range []int64{-1, 0, 301, 1<<63 - 1} {
		s := prometheusTestSettings()
		s.TimeoutSeconds = seconds
		assertPrometheusSettingsRefused(t, s)
	}
	for _, ref := range []string{".", "..", "../token", "/token", "a/../token", "a//token", "a/./token", "a/", `a\token`, "C:token", " token", "token\n", "token\x00", strings.Repeat("x", 256)} {
		s := prometheusTestSettings()
		s.BearerTokenFile = ref
		assertPrometheusSettingsRefused(t, s)
		s.BearerTokenFile, s.BasicUsernameFile, s.BasicPasswordFile = "", ref, "password"
		assertPrometheusSettingsRefused(t, s)
	}
	for _, fields := range [][3]string{{"token", "user", "password"}, {"", "user", ""}, {"", "", "password"}} {
		s := prometheusTestSettings()
		s.BearerTokenFile, s.BasicUsernameFile, s.BasicPasswordFile = fields[0], fields[1], fields[2]
		assertPrometheusSettingsRefused(t, s)
	}
}

func assertPrometheusSettingsRefused(t *testing.T, s PrometheusSettings) {
	t.Helper()
	if s.Validate() == nil || s.Timeout() != 0 {
		t.Fatal("invalid snapshot accepted")
	}
	b, _ := json.Marshal(s)
	got, err := ReadPrometheusSettings(bytes.NewReader(b))
	if err == nil || err.Error() != "invalid Prometheus settings" || got != (PrometheusSettings{}) {
		t.Fatal("invalid settings retained input or lacked safe error")
	}
	_, err = ResolvePrometheusCredentials(s, func(string) ([]byte, error) {
		t.Fatal("invalid settings reached provider")
		return nil, nil
	})
	if err == nil {
		t.Fatal("invalid settings resolved")
	}
}

func TestPrometheusSettingsStrictJSONAndBounds(t *testing.T) {
	valid := `{"base_url":"https://metrics.example","request_timeout_seconds":10}`
	for _, raw := range []string{"", "null", "[]", "{}", valid + `{}`, valid + "garbage", strings.TrimSuffix(valid, "}"), strings.Replace(valid, "10", "1.5", 1), strings.Replace(valid, "10", "null", 1), strings.Replace(valid, "10", `"10"`, 1), strings.Replace(valid, "base_url", "Base_URL", 1), strings.TrimSuffix(valid, "}") + `,"base_url":"https://second.example"}`, strings.TrimSuffix(valid, "}") + `,"bearer_token":"fixture-private"}`, strings.TrimSuffix(valid, "}") + `,"password":"fixture-private"}`, strings.TrimSuffix(valid, "}") + `,"headers":{"Authorization":"fixture-private"}}`, strings.TrimSuffix(valid, "}") + `,"source":"prometheus"}`, valid + strings.Repeat(" ", maxPrometheusSettings)} {
		s, err := ReadPrometheusSettings(strings.NewReader(raw))
		if err == nil || err.Error() != "invalid Prometheus settings" || s != (PrometheusSettings{}) {
			t.Fatal("malformed or unsupported JSON accepted or reflected")
		}
	}
	// Include whitespace in the byte bound, and never read past limit+1.
	r := strings.NewReader(valid + strings.Repeat(" ", maxPrometheusSettings-len(valid)))
	if _, err := ReadPrometheusSettings(r); err != nil {
		t.Fatal("exact size limit refused")
	}
	r = strings.NewReader(strings.Repeat(" ", maxPrometheusSettings+100))
	ReadPrometheusSettings(r)
	if r.Len() != 99 {
		t.Fatal("reader was not bounded")
	}
	s, err := ReadPrometheusSettings(prometheusErrorReader{})
	if err == nil || err.Error() != "invalid Prometheus settings" || s != (PrometheusSettings{}) {
		t.Fatal("reader error leaked")
	}
}

type prometheusErrorReader struct{}

func (prometheusErrorReader) Read([]byte) (int, error) { return 0, errors.New("fixture-private") }

func TestPrometheusCredentialsResolveAndRedact(t *testing.T) {
	s := prometheusTestSettings()
	calls := 0
	read := func(ref string) ([]byte, error) {
		calls++
		switch ref {
		case "token":
			return []byte(" fixture-bearer-private\n"), nil
		case "user":
			return []byte("fixture-user-private"), nil
		case "password":
			return []byte("fixture-password-private:with:colons"), nil
		default:
			t.Fatal("unexpected reference")
			return nil, nil
		}
	}
	c, err := ResolvePrometheusCredentials(s, read)
	if err != nil || calls != 0 || c.values != nil {
		t.Fatal("anonymous settings accessed secrets")
	}
	for _, basic := range []bool{false, true} {
		s.BearerTokenFile, s.BasicUsernameFile, s.BasicPasswordFile = "token", "", ""
		if basic {
			s.BearerTokenFile, s.BasicUsernameFile, s.BasicPasswordFile = "", "user", "password"
		}
		before, _ := json.Marshal(s)
		c, err = ResolvePrometheusCredentials(s, read)
		if err != nil {
			t.Fatal("fake secret refused")
		}
		u, p := c.BasicAuth()
		if basic && (u != "fixture-user-private" || p != "fixture-password-private:with:colons" || c.BearerToken() != "") || !basic && (c.BearerToken() != "fixture-bearer-private" || u != "" || p != "") {
			t.Fatal("wrong in-memory credential")
		}
		after, _ := json.Marshal(s)
		if !bytes.Equal(before, after) {
			t.Fatal("resolver mutated stored settings")
		}
		var output bytes.Buffer
		log.New(&output, "", 0).Printf("%v %+v %#v %s %q %x %v", c, c, c, c, c, c, &c)
		wrapper := struct{ credentials PrometheusCredentials }{c}
		log.New(&output, "", 0).Printf("%v %+v %#v %v %+v %#v", wrapper, wrapper, wrapper, &wrapper, &wrapper, &wrapper)
		for _, verb := range []string{"s", "q", "x", "d", "p"} {
			fmt.Fprintf(&output, "%"+verb, c)
			fmt.Fprintf(&output, "%"+verb, wrapper)
			fmt.Fprintf(&output, "%"+verb, &wrapper)
		}
		slog.New(slog.NewTextHandler(&output, nil)).Info("credential wrapper", "value", wrapper)
		json.NewEncoder(&output).Encode(struct{ Auth PrometheusCredentials }{c})
		text, _ := c.MarshalText()
		output.Write(text)
		output.Write(after)
		for _, private := range []string{"fixture-bearer-private", "fixture-user-private", "fixture-password-private"} {
			if strings.Contains(output.String(), private) {
				t.Fatal("secret leaked through formatting, logging or persisted JSON")
			}
		}
	}
	// Rotation is read afresh; no settings or global credential cache.
	s.BearerTokenFile, s.BasicUsernameFile, s.BasicPasswordFile = "token", "", ""
	for _, token := range []string{"rotated-one", "rotated-two"} {
		c, err := ResolvePrometheusCredentials(s, func(string) ([]byte, error) { return []byte(token), nil })
		if err != nil || c.BearerToken() != token {
			t.Fatal("stale credential")
		}
	}
}

func TestPrometheusCredentialsSafeRefusals(t *testing.T) {
	s := prometheusTestSettings()
	s.BearerTokenFile = "token"
	for _, read := range []func(string) ([]byte, error){nil, func(string) ([]byte, error) { return nil, errors.New("fixture-private") }, func(string) ([]byte, error) { return []byte("fixture-private"), io.ErrUnexpectedEOF }} {
		c, err := ResolvePrometheusCredentials(s, read)
		assertPrometheusCredentialsRefused(t, c, err)
	}
	for _, value := range []string{"", " \n", "bad\nvalue", "bad\x00value", "bad value", strings.Repeat("x", maxPrometheusSecret+1)} {
		c, err := ResolvePrometheusCredentials(s, func(string) ([]byte, error) { return []byte(value), nil })
		assertPrometheusCredentialsRefused(t, c, err)
	}
	s.BearerTokenFile, s.BasicUsernameFile, s.BasicPasswordFile = "", "user", "password"
	for _, username := range []string{"fixture-private", "bad:user"} {
		c, err := ResolvePrometheusCredentials(s, func(ref string) ([]byte, error) {
			if ref == "user" {
				return []byte(username), nil
			}
			if username == "bad:user" {
				return []byte("fixture-password-private"), nil
			}
			return nil, errors.New("fixture-password-private")
		})
		assertPrometheusCredentialsRefused(t, c, err)
	}
}

func assertPrometheusCredentialsRefused(t *testing.T, c PrometheusCredentials, err error) {
	t.Helper()
	if c.values != nil || err == nil || err.Error() != "Prometheus credentials unavailable" || errors.Unwrap(err) != nil || strings.Contains(fmt.Sprint(err), "private") {
		t.Fatal("credential refusal retained partial secrets or exposed provider error")
	}
}
