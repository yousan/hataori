package chat

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

// The guidance of each branch of dashboardLinkText, in both languages. The
// English is the pre-catalog formatter's text; the Japanese is the catalog's.
var dashboardLinkWording = map[string]map[string]string{
	"en": {
		"intro":   "Your personal dashboard sign-in link. It works once, and only for a short while.\n",
		"unknown": "The instance host name is unavailable. Open this URL on the machine running this hataori instance. ",
		"host":    "Open this URL on the instance host %HOST%, where this hataori instance is running. ",
		"local":   "localhost on another computer or phone refers to that device, not this instance.\n",
		"web":     "This keeps the selected web listener. Its remote reachability is not verified by this command.\n",
	},
	"ja": {
		"intro":   "あなた専用のダッシュボードのサインインリンクです。短時間だけ有効で、一度だけ利用できます。\n",
		"unknown": "インスタンスのホスト名を取得できません。この hataori インスタンスが動いているマシンで URL を開いてください。 ",
		"host":    "この hataori インスタンスが動いているホスト %HOST% 上で URL を開いてください。 ",
		"local":   "別のコンピューターや電話の localhost は、その端末自身を指し、このインスタンスではありません。\n",
		"web":     "選択した web の待受を維持します。このコマンドではリモートからの到達性は検証されません。\n",
	},
}

func wantDashboardLinkText(language, branch, link, host string) string {
	w := dashboardLinkWording[language]
	switch branch {
	case "host":
		return w["intro"] + strings.Replace(w["host"], "%HOST%", host, 1) + w["local"] + link
	case "unknown":
		return w["intro"] + w["unknown"] + w["local"] + link
	case "web":
		return w["intro"] + w["web"] + link
	}
	panic(branch)
}

func TestDashboardLinkTextInLanguage(t *testing.T) {
	const token = "fixture-token-{{.host}}{{.link}}{{.guidance}}"
	links := []struct {
		link  string
		local bool
	}{
		{"http://localhost:7466/signin#t=" + token, true},
		{"http://LocalHost:7466/signin#t=" + token, true},
		{"https://localhost/signin#t=" + token, true},
		{"http://127.0.0.1:7466/signin#t=" + token, true},
		{"http://127.8.9.10/signin#t=" + token, true},
		{"http://[::1]:7466/signin#t=" + token, true},
		{"http://[::ffff:127.0.0.1]:7466/signin#t=" + token, true},
		{"https://dashboard.example.test/signin#t=" + token, false},
		{"http://192.0.2.10:7466/signin#t=" + token, false},
		{"http://[2001:db8::1]:7466/signin#t=" + token, false},
		{"http://localhost.example.test/signin#t=" + token, false},
		{"http://0.0.0.0:7466/signin#t=" + token, false},
	}
	hosts := []struct {
		label string
		valid bool
	}{
		{"fixture-instance", true},
		{"fixture_instance.example.test", true},
		{strings.Repeat("a", 253), true},
		{"", false},
		{"invalid\nhost", false},
		{"{{.link}}", false},
		{"fixture instance", false},
		{strings.Repeat("a", 254), false},
	}
	for _, l := range links {
		for _, h := range hosts {
			branch := "web"
			if l.local && h.valid {
				branch = "host"
			} else if l.local {
				branch = "unknown"
			}
			old, ok := (&FrontEnd{SignInHost: h.label}).dashboardLinkText(l.link)
			if !ok {
				t.Fatalf("%q: the existing formatter refused an accepted link", l.link)
			}
			for _, language := range []string{"en", "ja"} {
				got, err := dashboardLinkTextIn(language, l.link, h.label)
				if err != nil {
					t.Fatalf("%s %q %q: %v", language, l.link, h.label, err)
				}
				if want := wantDashboardLinkText(language, branch, l.link, h.label); got != want {
					t.Errorf("%s %q %q:\n got %q\nwant %q", language, l.link, h.label, got, want)
				}
				if language == "en" && got != old {
					t.Errorf("%q %q: English differs from the existing formatter:\n got %q\nwant %q", l.link, h.label, got, old)
				}
				if strings.Count(got, l.link) != 1 || !strings.HasSuffix(got, "\n"+l.link) {
					t.Errorf("%s %q: the link is not shown exactly once at the end", language, l.link)
				}
				if !h.valid && h.label != "" && strings.Contains(strings.TrimSuffix(got, l.link), h.label) {
					t.Errorf("%s %q: an invalid host label was shown", language, h.label)
				}
			}
		}
	}
}

func TestDashboardLinkTextInRefusesWhatTheExistingFormatterRefuses(t *testing.T) {
	for _, link := range []string{
		"",
		"localhost:7466/signin",
		"//localhost:7466/signin",
		"/signin#t=fixture",
		"ftp://localhost/signin",
		"javascript:alert(1)//localhost",
		"file:///signin",
		"http:///signin#t=fixture",
		"http://:7466/signin",
		"http://user@localhost:7466/signin",
		"https://user:pass@dashboard.example.test/signin",
		"http://%zz/signin",
		"http://localhost:7466/signin#t=%zz",
		"http://[::1/signin",
		" http://localhost:7466/signin",
		"http://local host/signin",
	} {
		if _, ok := (&FrontEnd{SignInHost: "fixture-instance"}).dashboardLinkText(link); ok {
			t.Fatalf("%q: the existing formatter accepts it; fix the case list", link)
		}
		for _, language := range []string{"en", "ja", "fr", ""} {
			got, err := dashboardLinkTextIn(language, link, "fixture-instance")
			if !errors.Is(err, errUnusableDashboardLink) || got != "" {
				t.Errorf("%s %q: got %q, %v; want a refusal", language, link, got, err)
			}
		}
	}
}

func TestDashboardLinkTextInNeedsAnExplicitLanguage(t *testing.T) {
	for _, language := range []string{"", "fr", "EN", "ja-JP", " en"} {
		got, err := dashboardLinkTextIn(language, "http://localhost:7466/signin#t=fixture", "fixture-instance")
		if err == nil || errors.Is(err, errUnusableDashboardLink) || got != "" {
			t.Errorf("%q: got %q, %v; want a language error", language, got, err)
		}
	}
}

// The catalog inventory's example of this message is what the formatter
// produces from the same values.
func TestDashboardLinkTextInMatchesTheCatalogExample(t *testing.T) {
	b, err := os.ReadFile("textcatalog/testdata/dashboard/examples.json")
	if err != nil {
		t.Fatal(err)
	}
	var examples []struct {
		Name  string
		Parts []struct {
			ID     string
			Values map[string]string
		}
		EN, JA string
	}
	if err := json.Unmarshal(b, &examples); err != nil {
		t.Fatal(err)
	}
	for _, ex := range examples {
		if ex.Name != "local-instance-link" {
			continue
		}
		var link, host string
		for _, p := range ex.Parts {
			switch p.ID {
			case "dashboard.link.instance_host":
				host = p.Values["host"]
			case "dashboard.link.compose":
				link = p.Values["link"]
			}
		}
		for language, want := range map[string]string{"en": ex.EN, "ja": ex.JA} {
			if got, err := dashboardLinkTextIn(language, link, host); err != nil || got != want {
				t.Errorf("%s: got %q, %v\nwant %q", language, got, err, want)
			}
		}
		return
	}
	t.Fatal("no local-instance-link example")
}
