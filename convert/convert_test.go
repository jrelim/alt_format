package convert

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindRoutesByPair(t *testing.T) {
	reg := Default()
	cases := []struct {
		in, out, want string
	}{
		{"a.png", "a.gif", "imagemagick"},
		{"a.mp4", "a.gif", "ffmpeg"},
		{"a.gif", "a.mp4", "ffmpeg"},
		{"a.gif", "a.png", "imagemagick"},
		{"a.JPEG", "a.webp", "imagemagick"},
		{"a.svg", "a.png", "imagemagick"},
		{"a.png", "a.pdf", "imagemagick"},
		{"a.mkv", "a.mp3", "ffmpeg"},
		{"a.wav", "a.opus", "ffmpeg"},
		{"a.docx", "a.pdf", "libreoffice"},
		{"a.xlsx", "a.csv", "libreoffice"},
		{"a.csv", "a.xlsx", "libreoffice"},
		{"a.csv", "a.pdf", "libreoffice"},
		{"a.md", "a.pdf", "pandoc+libreoffice"},
		{"a.md", "a.docx", "pandoc"},
		{"a.docx", "a.md", "pandoc"},
		{"a.yml", "a.json", "data"},
		{"a.csv", "a.json", "data"},
		{"a.toml", "a.yaml", "data"},
	}
	for _, c := range cases {
		conv, err := reg.Find(c.in, c.out)
		if err != nil {
			t.Errorf("%s -> %s: %v", c.in, c.out, err)
			continue
		}
		if conv.Name() != c.want {
			t.Errorf("%s -> %s: got %s, want %s", c.in, c.out, conv.Name(), c.want)
		}
	}
}

func TestFindRejects(t *testing.T) {
	reg := Default()
	for _, pair := range [][2]string{
		{"a.mp3", "a.mp4"}, // no picture
		{"a.mp3", "a.gif"},
		{"a.pdf", "a.md"}, // nothing reads PDF
		{"a.png", "a.svg"},
		{"a.csv", "a.toml"},
		{"a.png", "a.png"},
		{"a.xyz", "a.png"},
	} {
		if c, err := reg.Find(pair[0], pair[1]); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s -> %s: want ErrUnsupported, got %v (%v)", pair[0], pair[1], c, err)
		}
	}
}

func TestConvertChecksPaths(t *testing.T) {
	dir := t.TempDir()
	in := write(t, dir, "in.json", `{"a": 1}`)
	out := write(t, dir, "out.yaml", "old")
	reg := Default()
	ctx := context.Background()

	if err := reg.Convert(ctx, in, out, Options{}); !errors.Is(err, ErrExists) {
		t.Fatalf("want ErrExists, got %v", err)
	}
	if err := reg.Convert(ctx, in, out, Options{Overwrite: true}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Convert(ctx, in, in, Options{Overwrite: true}); !errors.Is(err, ErrSameFile) {
		t.Fatalf("want ErrSameFile, got %v", err)
	}
	nested := filepath.Join(dir, "sub", "dir", "out.toml")
	if err := reg.Convert(ctx, in, nested, Options{}); err != nil {
		t.Fatalf("output dirs should be created: %v", err)
	}
}

func TestDataRoundTrip(t *testing.T) {
	dir := t.TempDir()
	reg := Default()
	ctx := context.Background()
	src := write(t, dir, "src.json", `{"name": "conv", "tags": ["a", "b"], "nested": {"n": 2}}`)

	steps := []string{"step.yaml", "step.toml", "back.json"}
	prev := src
	for _, s := range steps {
		next := filepath.Join(dir, s)
		if err := reg.Convert(ctx, prev, next, Options{}); err != nil {
			t.Fatalf("%s -> %s: %v", prev, next, err)
		}
		prev = next
	}
	got := read(t, prev)
	for _, want := range []string{`"name": "conv"`, `"a"`, `"n": 2`} {
		if !strings.Contains(got, want) {
			t.Errorf("round trip lost %s:\n%s", want, got)
		}
	}
}

func TestCSVToJSON(t *testing.T) {
	dir := t.TempDir()
	in := write(t, dir, "people.csv", "name,age\nAda,36\nLinus,\n")
	out := filepath.Join(dir, "people.json")
	if err := Default().Convert(context.Background(), in, out, Options{}); err != nil {
		t.Fatal(err)
	}
	got := read(t, out)
	for _, want := range []string{`"name": "Ada"`, `"age": "36"`, `"name": "Linus"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in:\n%s", want, got)
		}
	}
}

func TestJSONArrayToTOMLFails(t *testing.T) {
	dir := t.TempDir()
	in := write(t, dir, "list.json", `[1, 2]`)
	err := Default().Convert(context.Background(), in, filepath.Join(dir, "list.toml"), Options{})
	if err == nil || !strings.Contains(err.Error(), "table") {
		t.Fatalf("want a clear TOML error, got %v", err)
	}
}

func write(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// failing is a converter that writes junk and then fails.
type failing struct{}

func (failing) Name() string                 { return "failing" }
func (failing) Supports(in, out string) bool { return true }
func (failing) Convert(_ context.Context, _, out string) error {
	os.WriteFile(out, []byte("partial"), 0o644)
	return errors.New("boom")
}

// silent is a converter that reports success but writes nothing.
type silent struct{}

func (silent) Name() string                                  { return "silent" }
func (silent) Supports(in, out string) bool                  { return true }
func (silent) Convert(context.Context, string, string) error { return nil }

func TestFailedConversionKeepsExistingOutput(t *testing.T) {
	for _, c := range []Converter{failing{}, silent{}} {
		dir := t.TempDir()
		in := write(t, dir, "in.a", "input")
		out := write(t, dir, "out.b", "precious")
		if err := NewRegistry(c).Convert(context.Background(), in, out, Options{Overwrite: true}); err == nil {
			t.Fatalf("%s: want an error", c.Name())
		}
		if got := read(t, out); got != "precious" {
			t.Errorf("%s: existing output changed to %q", c.Name(), got)
		}
		entries, _ := os.ReadDir(dir)
		if len(entries) != 2 {
			t.Errorf("%s: temp file left behind: %v", c.Name(), entries)
		}
	}
}
