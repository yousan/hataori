package desktopmanifest

import (
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
)

// Application-owned manifest examples, not captured service/agent payloads.
const valid = `{"format":1,"version":"1.2.3","commit":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","platform":"darwin","arch":"arm64","schema":1,"control_protocol":"4.0","host_capability":"input-batch-v1","files":{"hataori":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","hataori-desktop-transport":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"}}`

func TestDesignedPlatforms(t *testing.T) {
	for _, platform := range []string{"darwin", "linux"} {
		for _, arch := range []string{"arm64", "x64"} {
			input := strings.ReplaceAll(strings.ReplaceAll(valid, "darwin", platform), "arm64", arch)
			got, err := Decode(strings.NewReader(input))
			if err != nil || got.Platform != platform || got.Arch != arch || len(got.Files) != 2 {
				t.Fatalf("%s/%s: %+v %v", platform, arch, got, err)
			}
		}
	}
	input := strings.Replace(valid, "1.2.3", "1.2.3-dev."+strings.Repeat("a", 40), 1)
	if _, err := Decode(strings.NewReader(input)); err != nil {
		t.Fatal(err)
	}
}

func TestRefusesAmbiguityAndMalformedFields(t *testing.T) {
	inputs := []string{
		"", "null", "[]", valid[:len(valid)-1], valid + " {}", valid + " false", valid + " x",
		strings.Replace(valid, `"format":1`, `"format":1,"format":1`, 1),
		strings.Replace(valid, `"format":1`, `"format":1,"Format":1`, 1),
		strings.Replace(valid, `"format":1`, `"format":1,"\u0066ormat":1`, 1),
		strings.Replace(valid, `"format":1`, `"Format":1`, 1),
		strings.Replace(valid, `"format":1`, `"unknown":0,"format":1`, 1),
		strings.Replace(valid, `"files":{`, `"files":{"hataori":"`+strings.Repeat("b", 64)+`",`, 1),
		strings.Replace(valid, `"files":{`, `"files":{"Hataori":"`+strings.Repeat("b", 64)+`",`, 1),
		strings.Replace(valid, `"files":{`, `"files":{"\u0068ataori":"`+strings.Repeat("b", 64)+`",`, 1),
		strings.Replace(valid, `"files":{`, `"files":{"extra":"x",`, 1),
		strings.Replace(valid, `"files":{`, `"files":null,"other":{`, 1),
		strings.Replace(valid, strings.Repeat("b", 64), strings.Repeat("B", 64), 1),
		strings.Replace(valid, strings.Repeat("b", 64), strings.Repeat("b", 63), 1),
		strings.Replace(valid, `"hataori":"`+strings.Repeat("b", 64)+`"`, `"hataori":null`, 1),
		strings.Replace(valid, "darwin", "windows", 1), strings.Replace(valid, "arm64", "amd64", 1),
		strings.Replace(valid, "1.2.3", "v1.2.3", 1), strings.Replace(valid, strings.Repeat("a", 40), strings.Repeat("A", 40), 1),
		strings.Replace(valid, "input-batch-v1", "unknown", 1), strings.Replace(valid, "4.0", "04.0", 1),
	}
	for _, field := range []string{`"format":1`, `"schema":1`} {
		for _, value := range []string{"null", "true", `"1"`, "1.0", "1e0", "0", "-1", "9007199254740992"} {
			inputs = append(inputs, strings.Replace(valid, field, strings.Split(field, ":")[0]+":"+value, 1))
		}
	}
	for _, field := range []string{`"version":"1.2.3"`, `"commit":"` + strings.Repeat("a", 40) + `"`, `"platform":"darwin"`, `"arch":"arm64"`, `"control_protocol":"4.0"`, `"host_capability":"input-batch-v1"`} {
		for _, value := range []string{"null", "1", "true", "{}", "[]", `""`} {
			inputs = append(inputs, strings.Replace(valid, field, strings.Split(field, ":")[0]+":"+value, 1))
		}
		inputs = append(inputs, strings.Replace(valid, field+",", "", 1))
	}
	for i, input := range inputs {
		got, err := Decode(strings.NewReader(input))
		if err == nil || !reflect.DeepEqual(got, Manifest{}) {
			t.Errorf("case %d returned usable manifest: %+v %v", i, got, err)
		}
	}
}

func TestByteBound(t *testing.T) {
	for _, size := range []int{MaxBytes - 1, MaxBytes, MaxBytes + 1, MaxBytes + 1000} {
		input := valid + strings.Repeat(" ", size-len(valid))
		reader := &countedReader{Reader: strings.NewReader(input)}
		got, err := Decode(reader)
		if (err == nil) != (size <= MaxBytes) {
			t.Fatalf("size %d: %v", size, err)
		}
		if err != nil && !reflect.DeepEqual(got, Manifest{}) {
			t.Fatal("partial result")
		}
		if reader.read > MaxBytes+1 {
			t.Fatalf("read %d bytes", reader.read)
		}
	}
}

type countedReader struct {
	io.Reader
	read int
}

func (r *countedReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.read += n
	return n, err
}

type failedReader struct{}

func (failedReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }
func TestReaderFailure(t *testing.T) {
	if _, err := Decode(io.MultiReader(strings.NewReader(valid), failedReader{})); err == nil {
		t.Fatal("ignored read failure")
	}
	if _, err := Decode(nil); err == nil {
		t.Fatal("accepted nil reader")
	}
}
