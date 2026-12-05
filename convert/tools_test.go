package convert

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests run the real external tools and are skipped when a tool is
// not installed. Run only the fast ones with `go test -short ./...`.

func need(t *testing.T, tools ...string) {
	t.Helper()
	if _, err := lookTool(tools...); err != nil {
		t.Skip(err)
	}
}

func mustRun(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

func convertOK(t *testing.T, in, out string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := Default().Convert(ctx, in, out, Options{}); err != nil {
		t.Fatalf("%s -> %s: %v", filepath.Base(in), filepath.Base(out), err)
	}
	info, err := os.Stat(out)
	if err != nil || info.Size() == 0 {
		t.Fatalf("%s: missing or empty output (%v)", out, err)
	}
}

func TestImageMagick(t *testing.T) {
	need(t, "magick", "convert")
	dir := t.TempDir()
	tool, _ := lookTool("magick", "convert")
	src := filepath.Join(dir, "src.png")
	mustRun(t, tool, "-size", "320x200", "gradient:blue-yellow", src)
	svg := write(t, dir, "logo.svg", `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64"><circle cx="32" cy="32" r="30" fill="red"/></svg>`)

	for _, out := range []string{"a.jpg", "a.webp", "a.gif", "a.bmp", "a.tiff", "a.ico", "a.pdf"} {
		convertOK(t, src, filepath.Join(dir, out))
	}
	convertOK(t, filepath.Join(dir, "a.gif"), filepath.Join(dir, "frame.png"))

	t.Run("svg", func(t *testing.T) {
		err := Default().Convert(context.Background(), svg, filepath.Join(dir, "logo.png"), Options{})
		if err != nil && strings.Contains(err.Error(), "delegate") {
			t.Skip("ImageMagick here has no SVG renderer (install librsvg):", err)
		}
		if err != nil {
			t.Fatal(err)
		}
	})
}

func TestFFmpeg(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	need(t, "ffmpeg")
	dir := t.TempDir()
	video := filepath.Join(dir, "clip.mp4")
	mustRun(t, "ffmpeg", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=duration=1:size=160x120:rate=10",
		"-f", "lavfi", "-i", "sine=duration=1", "-shortest", "-pix_fmt", "yuv420p", video)

	for _, out := range []string{"clip.mkv", "clip.webm", "clip.mp3", "clip.wav", "clip.gif"} {
		convertOK(t, video, filepath.Join(dir, out))
	}
	convertOK(t, filepath.Join(dir, "clip.wav"), filepath.Join(dir, "tone.flac"))
	convertOK(t, filepath.Join(dir, "clip.gif"), filepath.Join(dir, "fromgif.mp4"))
}

func TestPandoc(t *testing.T) {
	need(t, "pandoc")
	dir := t.TempDir()
	md := write(t, dir, "notes.md", "# Title\n\nSome *text* and a [link](https://example.com).\n")
	for _, out := range []string{"notes.html", "notes.docx", "notes.odt", "notes.rtf", "notes.epub", "notes.tex", "notes.rst", "notes.org", "notes.txt"} {
		convertOK(t, md, filepath.Join(dir, out))
	}
	convertOK(t, filepath.Join(dir, "notes.docx"), filepath.Join(dir, "back.md"))
}

func TestOffice(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	need(t, "pandoc")
	need(t, "soffice", "libreoffice")
	dir := t.TempDir()
	md := write(t, dir, "doc.md", "# Report\n\nHello from conv.\n")
	csv := write(t, dir, "sheet.csv", "a,b\n1,2\n3,4\n")
	convertOK(t, md, filepath.Join(dir, "doc.pdf"))
	convertOK(t, csv, filepath.Join(dir, "sheet.xlsx"))
	convertOK(t, filepath.Join(dir, "sheet.xlsx"), filepath.Join(dir, "sheet2.csv"))

	// Separate profiles let LibreOffice jobs run side by side, which the
	// batch mode will rely on.
	var wg sync.WaitGroup
	errs := make(chan error, 3)
	for i := range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out := filepath.Join(dir, "par", string(rune('a'+i))+".pdf")
			errs <- Default().Convert(context.Background(), csv, out, Options{})
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Error(err)
		}
	}
}

func TestCancelStopsTool(t *testing.T) {
	need(t, "ffmpeg")
	dir := t.TempDir()
	// A long synthetic input that would take a while to encode.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := run(ctx, "ffmpeg", "-f", "lavfi", "-i", "testsrc=duration=600", filepath.Join(dir, "x.mp4"))
	if err == nil {
		t.Fatal("want an error from a cancelled context")
	}
}
