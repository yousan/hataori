package desktopmanifest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// parityCases is the corpus shared with desktop/test/update-manifest-parity.test.mjs.
// See testdata/parity/README.md.
type parityCases struct {
	Accepted []struct {
		Input    string          `json:"input"`
		Manifest json.RawMessage `json:"manifest"`
	} `json:"accepted"`
	Rejected []struct {
		Input string `json:"input"`
		Why   string `json:"why"`
	} `json:"rejected"`
}

// record decodes JSON into a generic value with exact number tokens, so the
// comparison does not depend on Manifest's field types or json tags.
func record(t *testing.T, data []byte) any {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var value any
	if err := d.Decode(&value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestParityCorpus(t *testing.T) {
	dir := filepath.Join("testdata", "parity")
	data, err := os.ReadFile(filepath.Join(dir, "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases parityCases
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&cases); err != nil {
		t.Fatal(err)
	}
	if len(cases.Accepted) == 0 || len(cases.Rejected) == 0 {
		t.Fatal("empty parity corpus")
	}

	listed := map[string]bool{}
	list := func(name string) {
		if name == "" || listed[name] {
			t.Fatalf("input %q is empty or listed twice", name)
		}
		listed[name] = true
	}
	for _, c := range cases.Accepted {
		list(c.Input)
	}
	for _, c := range cases.Rejected {
		list(c.Input)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "inputs"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(listed) {
		t.Fatalf("%d input files, %d listed", len(entries), len(listed))
	}
	for _, entry := range entries {
		if !listed[entry.Name()] {
			t.Fatalf("input %s is not listed in cases.json", entry.Name())
		}
	}

	input := func(t *testing.T, name string) []byte {
		data, err := os.ReadFile(filepath.Join(dir, "inputs", name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for _, c := range cases.Accepted {
		t.Run("accept/"+c.Input, func(t *testing.T) {
			got, err := Decode(bytes.NewReader(input(t, c.Input)))
			if err != nil {
				t.Fatalf("rejected: %v", err)
			}
			encoded, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if want, have := record(t, c.Manifest), record(t, encoded); !reflect.DeepEqual(have, want) {
				t.Fatalf("decoded\n%s\nwant\n%s", encoded, c.Manifest)
			}
		})
	}
	for _, c := range cases.Rejected {
		t.Run("reject/"+c.Input, func(t *testing.T) {
			got, err := Decode(bytes.NewReader(input(t, c.Input)))
			if err == nil || !reflect.DeepEqual(got, Manifest{}) {
				t.Fatalf("%s: returned usable manifest %+v (err %v)", c.Why, got, err)
			}
		})
	}
}
