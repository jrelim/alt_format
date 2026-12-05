package batch

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"conv/convert"
)

// tree creates files (with "x" in them) under a new temp folder and returns it.
func tree(t *testing.T, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range files {
		p := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// ins returns job inputs relative to dir, slash-separated and sorted.
func ins(t *testing.T, dir string, jobs []Job) []string {
	t.Helper()
	var out []string
	for _, j := range jobs {
		r, err := filepath.Rel(dir, j.In)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, filepath.ToSlash(r))
	}
	slices.Sort(out)
	return out
}

func TestPlanInputs(t *testing.T) {
	dir := tree(t,
		"a.png", "b.jpg", "c.webp", "notes.txt", ".hidden.png",
		"sub/d.png", "sub/deep/e.png", "sub/.git/f.png", ".cache/g.png",
	)
	j := func(p string) string { return filepath.Join(dir, filepath.FromSlash(p)) }
	reg := convert.Default()

	cases := []struct {
		name   string
		inputs []string
		rec    bool
		want   []string
	}{
		{"file", []string{j("a.png")}, false, []string{"a.png"}},
		{"folder", []string{dir}, false, []string{"a.png", "b.jpg"}},
		{"folder recursive", []string{dir}, true, []string{"a.png", "b.jpg", "sub/d.png", "sub/deep/e.png"}},
		{"glob", []string{j("*.png")}, false, []string{"a.png"}},
		{"glob in subfolder", []string{j("sub/*.png")}, false, []string{"sub/d.png"}},
		{"double star", []string{j("**/*.png")}, false, []string{"a.png", "sub/d.png", "sub/deep/e.png"}},
		{"double star middle", []string{j("sub/**/e.png")}, false, []string{"sub/deep/e.png"}},
		{"explicit hidden", []string{j(".*.png")}, false, []string{".hidden.png"}},
		{"duplicates", []string{j("a.png"), j("*.png"), dir}, false, []string{"a.png", "b.jpg"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			jobs, _, err := Plan(Spec{Inputs: c.inputs, To: "webp", Recursive: c.rec}, reg)
			if err != nil {
				t.Fatal(err)
			}
			if got := ins(t, dir, jobs); !slices.Equal(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestPlanSkips(t *testing.T) {
	dir := tree(t, "a.png", "b.webp", "notes.txt")
	jobs, skips, err := Plan(Spec{Inputs: []string{dir}, To: ".WEBP"}, convert.Default())
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].Out != filepath.Join(dir, "a.webp") {
		t.Errorf("jobs = %v", jobs)
	}
	reasons := map[string]string{}
	for _, s := range skips {
		reasons[filepath.Base(s.Path)] = s.Reason
	}
	if reasons["b.webp"] != "already .webp" || reasons["notes.txt"] != "can't convert .txt to .webp" {
		t.Errorf("skips = %v", skips)
	}
}

func TestPlanOutputReplacingAnInputIsSkipped(t *testing.T) {
	// a.jpg -> a.png would overwrite a.png, which is a source file.
	dir := tree(t, "a.jpg", "a.png")
	jobs, skips, err := Plan(Spec{Inputs: []string{dir}, To: "png"}, convert.Default())
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 0 || len(skips) != 2 {
		t.Errorf("jobs = %v, skips = %v", jobs, skips)
	}
}

func TestPlanCollision(t *testing.T) {
	dir := tree(t, "a.png", "a.jpg")
	_, _, err := Plan(Spec{Inputs: []string{dir}, To: "webp"}, convert.Default())
	if !errors.Is(err, ErrCollision) {
		t.Fatalf("want ErrCollision, got %v", err)
	}
}

func TestPlanOutDirMirrorsTree(t *testing.T) {
	dir := tree(t, "src/a.png", "src/sub/b.png")
	out := filepath.Join(dir, "out")
	for _, in := range []string{filepath.Join(dir, "src"), filepath.Join(dir, "src", "**", "*.png")} {
		jobs, _, err := Plan(Spec{Inputs: []string{in}, To: "jpg", Recursive: true, OutDir: out}, convert.Default())
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, j := range jobs {
			got = append(got, j.Out)
		}
		slices.Sort(got)
		want := []string{filepath.Join(out, "a.jpg"), filepath.Join(out, "sub", "b.jpg")}
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", in, got, want)
		}
	}
}

func TestPlanErrors(t *testing.T) {
	dir := tree(t, "a.png")
	reg := convert.Default()
	if _, _, err := Plan(Spec{Inputs: []string{filepath.Join(dir, "*.gif")}, To: "png"}, reg); !errors.Is(err, ErrNoMatch) {
		t.Errorf("empty glob: want ErrNoMatch, got %v", err)
	}
	if _, _, err := Plan(Spec{Inputs: []string{filepath.Join(dir, "missing.png")}, To: "jpg"}, reg); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: want ErrNotExist, got %v", err)
	}
	if _, _, err := Plan(Spec{Inputs: []string{t.TempDir()}, To: "jpg"}, reg); !errors.Is(err, ErrNoMatch) {
		t.Errorf("empty folder: want ErrNoMatch, got %v", err)
	}
	if _, _, err := Plan(Spec{Inputs: []string{dir}}, reg); err == nil {
		t.Error("no target: want an error")
	}
	if _, _, err := Plan(Spec{Inputs: []string{filepath.Join(dir, "[.png")}, To: "jpg"}, reg); err == nil {
		t.Error("bad pattern: want an error")
	}
}

func TestMatch(t *testing.T) {
	cases := []struct {
		pat, name string
		want      bool
	}{
		{"*.png", "a.png", true},
		{"*.png", "a/b.png", false},
		{"**/*.png", "a.png", true},
		{"**/*.png", "a/b/c.png", true},
		{"**/*.png", "a/.git/c.png", false},
		{"**", "a/b", true},
		{"a/**/c", "a/c", true},
		{"a/**/c", "a/x/y/c", true},
		{"*", ".env", false},
		{".*", ".env", true},
	}
	for _, c := range cases {
		if got := match(segs(c.pat), segs(c.name)); got != c.want {
			t.Errorf("match(%q, %q) = %v, want %v", c.pat, c.name, got, c.want)
		}
	}
}

func segs(s string) []string { return strings.Split(s, "/") }

func TestFiles(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"a.png", "b.jpg", "sub/c.png", ".hidden.png"} {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Files([]string{dir, filepath.Join(dir, "*.png")}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %v, want a.png and b.jpg once each", got)
	}
	got, err = Files([]string{dir}, true)
	if err != nil || len(got) != 3 {
		t.Fatalf("recursive: got %v, %v; want 3 files", got, err)
	}
}
