package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"conv/convert"
)

// fakeReg converts txt to md or html, and md to html, by copying bytes.
// Files whose name contains "bad" fail.
type fakeReg struct{}

func (fakeReg) Formats() []convert.FormatInfo {
	return []convert.FormatInfo{{Name: "fake", In: []string{"md", "txt"}, Out: []string{"html", "md"}}}
}

func (fakeReg) Find(in, out string) (convert.Converter, error) {
	i, o := convert.Ext(in), convert.Ext(out)
	if (i == "txt" && (o == "md" || o == "html")) || (i == "md" && o == "html") {
		return nil, nil
	}
	return nil, convert.ErrUnsupported
}

func (fakeReg) Convert(ctx context.Context, in, out string, opts convert.Options) error {
	if _, err := os.Stat(out); err == nil && !opts.Overwrite {
		return fmt.Errorf("%w: %s", convert.ErrExists, out)
	}
	if strings.Contains(in, "bad") {
		return errors.New("fake: cannot read\nsecond line")
	}
	b, err := os.ReadFile(in)
	if err != nil {
		return err
	}
	return os.WriteFile(out, b, 0o644)
}

// setup makes a folder of files and runs the test from inside it.
func setup(t *testing.T, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range files {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	return dir
}

func key(s string) tea.KeyPressMsg {
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	}
	r := []rune(s)
	return tea.KeyPressMsg{Code: r[0], Text: s}
}

// press sends keys, running each resulting command just enough to see if
// it quits. Commands that wait (cursor blinks) are dropped.
func press(t *testing.T, m Model, keys ...string) Model {
	t.Helper()
	for _, k := range keys {
		next, _ := m.Update(key(k))
		m = next.(Model)
	}
	return m
}

// typeText types each character of s.
func typeText(t *testing.T, m Model, s string) Model {
	for _, r := range s {
		next, _ := m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = next.(Model)
	}
	return m
}

// driver runs a model's commands in the background and feeds their
// messages back, the way a tea.Program would.
type driver struct {
	t    *testing.T
	m    Model
	msgs chan tea.Msg
}

func drive(t *testing.T, m Model) *driver {
	return &driver{t: t, m: m, msgs: make(chan tea.Msg, 64)}
}

func (d *driver) launch(c tea.Cmd) {
	if c != nil {
		go func() { d.msgs <- c() }()
	}
}

// send gives the model a message and runs the command it returns.
func (d *driver) send(msg tea.Msg) {
	next, c := d.m.Update(msg)
	d.m = next.(Model)
	d.launch(c)
}

// until feeds messages until done reports true.
func (d *driver) until(done func(Model) bool) Model {
	d.t.Helper()
	timeout := time.After(5 * time.Second)
	for !done(d.m) {
		select {
		case msg := <-d.msgs:
			switch msg := msg.(type) {
			case tea.BatchMsg:
				for _, c := range msg {
					d.launch(c)
				}
			case spinner.TickMsg, nil:
				// don't keep the spinner going in tests
			default:
				d.send(msg)
			}
		case <-timeout:
			d.t.Fatalf("timed out on screen %s\n%s", screenNames[d.m.screen], d.m.render())
		}
	}
	return d.m
}

func summary(m Model) bool { return m.screen == scrSummary }

// runKey presses k, which starts a run, and returns the model once the run
// has finished.
func runKey(t *testing.T, m Model, k string) Model {
	t.Helper()
	d := drive(t, m)
	d.send(key(k))
	if d.m.screen != scrRunning {
		t.Fatalf("%s should start a run, on %s: %s", k, screenNames[d.m.screen], d.m.status)
	}
	return d.until(summary)
}

func TestFullFlow(t *testing.T) {
	dir := setup(t, "a.txt", "b.txt", "bad.txt", "notes.md", "img.png")
	m := New(context.Background(), fakeReg{}, Config{})
	if m.screen != scrInputs {
		t.Fatalf("starts on %s", screenNames[m.screen])
	}

	// Continuing with nothing marked is refused with a hint.
	m = press(t, m, "tab")
	if m.screen != scrInputs || m.status == "" {
		t.Fatal("tab with no selection should stay and explain")
	}

	// Mark every file in the folder.
	m = press(t, m, "a")
	if len(m.browser.selected) != 5 {
		t.Fatalf("selected %v", m.browser.selected)
	}
	m = press(t, m, "tab")
	if m.screen != scrFormat {
		t.Fatalf("on %s: %s", screenNames[m.screen], m.status)
	}
	// html is reachable from 4 files (3 txt + md), md from 3.
	if got := m.format.choices; len(got) != 2 || got[0] != (formatChoice{"html", 4}) || got[1] != (formatChoice{"md", 3}) {
		t.Fatalf("choices %v", got)
	}
	if out := m.render(); !strings.Contains(out, "4 of 5 files") {
		t.Fatalf("format screen missing counts:\n%s", out)
	}

	// Filtering narrows the list.
	m = typeText(t, m, "md")
	if v := m.format.visible(); len(v) != 1 || v[0].ext != "md" {
		t.Fatalf("filtered %v", v)
	}
	m = press(t, m, "esc") // clears the filter
	if len(m.format.visible()) != 2 {
		t.Fatal("esc should clear the filter")
	}

	// Preview: html is first; nothing is written yet.
	m = press(t, m, "enter")
	if m.screen != scrPreview {
		t.Fatalf("on %s: %s", screenNames[m.screen], m.status)
	}
	if len(m.preview.jobs) != 4 || len(m.preview.skips) != 1 {
		t.Fatalf("plan %v skips %v", m.preview.jobs, m.preview.skips)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.html")); err == nil {
		t.Fatal("preview wrote a file")
	}

	// Run it.
	m = runKey(t, m, "enter")
	if p := m.run.prog; p.Done != 3 || p.Failed != 1 {
		t.Fatalf("progress %+v", p)
	}
	for _, f := range []string{"a.html", "b.html", "notes.html"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s not written", f)
		}
	}
	out := m.render()
	if !strings.Contains(out, "bad.txt") || !strings.Contains(out, "cannot read") {
		t.Fatalf("summary should list the failure:\n%s", out)
	}

	// Retrying only re-runs the failed file.
	m = runKey(t, m, "r")
	if m.run.prog.Total != 1 || m.run.prog.Failed != 1 {
		t.Fatalf("retry progress %+v", m.run.prog)
	}

	// Run the same batch again: every output exists, so o overwrites them.
	m = press(t, m, "n", "tab", "enter")
	m = runKey(t, m, "enter")
	if len(m.run.existed) != 3 {
		t.Fatalf("existed %v", m.run.existed)
	}
	m = runKey(t, m, "o")
	if m.run.prog.Done != 3 {
		t.Fatalf("overwrite progress %+v", m.run.prog)
	}
}

func TestPatternAndFolders(t *testing.T) {
	setup(t, "docs/one.txt", "docs/deep/two.txt", "other.md")
	m := New(context.Background(), fakeReg{}, Config{})

	// A pattern that matches nothing is refused.
	m = press(t, m, "p")
	m = typeText(t, m, "*.nope")
	m = press(t, m, "enter")
	if m.status == "" || len(m.browser.selected) != 0 {
		t.Fatal("bad pattern should be refused")
	}
	m.browser.pattern.Reset()
	m = typeText(t, m, "docs/**/*.txt")
	m = press(t, m, "enter")
	if len(m.browser.selected) != 1 || m.browser.typing {
		t.Fatalf("selected %v", m.browser.selected)
	}

	// Open docs/ and back out; the cursor returns to it.
	// entries: .., docs/, other.md; the cursor starts on docs/.
	if m.browser.entries[m.browser.cursor].name != "docs" {
		t.Fatalf("entries %v", m.browser.entries)
	}
	m = press(t, m, "enter")
	if filepath.Base(m.browser.cwd) != "docs" {
		t.Fatalf("cwd %s", m.browser.cwd)
	}
	if e := m.browser.entries[m.browser.cursor]; e.name != "deep" {
		t.Fatalf("cursor should start on the first item, not %q", e.name)
	}
	m = press(t, m, "left")
	if m.browser.entries[m.browser.cursor].name != "docs" {
		t.Fatal("cursor should return to docs")
	}

	m = press(t, m, "tab")
	if m.format.total != 2 {
		t.Fatalf("pattern should match 2 files, got %d", m.format.total)
	}
}

func TestConfigPrefills(t *testing.T) {
	setup(t, "a.txt", "b.txt")
	m := New(context.Background(), fakeReg{}, Config{Inputs: []string{"."}, To: ".md", OutDir: "out"})
	if m.screen != scrFormat {
		t.Fatalf("with inputs it should open on the format screen: %s", m.status)
	}
	if c, _ := m.format.current(); c.ext != "md" {
		t.Fatalf("preselected %v", c)
	}
	m = press(t, m, "enter")
	if len(m.preview.jobs) != 2 || m.preview.jobs[0].Out != filepath.Join("out", "a.md") {
		t.Fatalf("jobs %v", m.preview.jobs)
	}
}

func TestStopRun(t *testing.T) {
	setup(t, "a.txt")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New(ctx, blockReg{}, Config{Inputs: []string{"a.txt"}, To: "md"})
	d := drive(t, press(t, m, "enter"))
	d.send(key("enter"))
	d.until(func(m Model) bool { return len(m.run.running) == 1 })
	d.send(key("q"))
	if !d.m.run.stopping {
		t.Fatal("q should stop the run")
	}
	m = d.until(summary)
	if m.run.prog.Failed != 1 || !strings.Contains(m.render(), "Stopped") {
		t.Fatalf("cancelled job should be reported: %+v\n%s", m.run.prog, m.render())
	}
}

// blockReg's conversions wait until cancelled.
type blockReg struct{ fakeReg }

func (blockReg) Convert(ctx context.Context, in, out string, opts convert.Options) error {
	<-ctx.Done()
	return ctx.Err()
}

// TestProgram runs the real Bubbletea program on fake terminal input and
// output, to check that it starts, renders and quits.
func TestProgram(t *testing.T) {
	setup(t, "a.txt")
	var out strings.Builder
	p := tea.NewProgram(New(context.Background(), fakeReg{}, Config{}),
		tea.WithInput(strings.NewReader("q")), tea.WithOutput(&out), tea.WithWindowSize(80, 24))
	done := make(chan error, 1)
	go func() { _, err := p.Run(); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		p.Kill()
		t.Fatal("q did not quit")
	}
	if !strings.Contains(out.String(), "a.txt") {
		t.Fatalf("the file list was not drawn:\n%q", out.String())
	}
}
