package tui

import (
	"fmt"
	"runtime"
	"sort"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"conv/batch"
	"conv/convert"
)

// formatChoice is a target format and how many of the selected files can
// be converted to it.
type formatChoice struct {
	ext string
	n   int
}

const (
	optOutDir = iota
	optWorkers
	optOverwrite
	optFailFast
	numOpts
)

// formatScreen picks the target format and the run options.
type formatScreen struct {
	total     int // files in the selection
	choices   []formatChoice
	filter    textinput.Model
	cursor    int
	inOpts    bool // focus is on the options, not the format list
	opt       int
	outDir    textinput.Model
	workers   int
	overwrite bool
	failFast  bool
	want      string // format to preselect, from Config.To
}

func newFormatScreen(cfg Config) formatScreen {
	f := textinput.New()
	f.Prompt = "filter: "
	f.Placeholder = "type to narrow the list"
	o := textinput.New()
	o.Prompt = ""
	o.Placeholder = "next to each input"
	o.SetValue(cfg.OutDir)
	return formatScreen{
		filter:    f,
		outDir:    o,
		workers:   cfg.Workers,
		overwrite: cfg.Overwrite,
		failFast:  cfg.FailFast,
		want:      strings.TrimPrefix(strings.ToLower(cfg.To), "."),
	}
}

// load lists the formats that at least one selected file converts to,
// most widely supported first.
func (f *formatScreen) load(reg Registry, inputs []string, recursive bool) error {
	files, err := batch.Files(inputs, recursive)
	if err != nil {
		return err
	}
	exts := map[string]int{}
	for _, p := range files {
		exts[convert.Ext(p)]++
	}
	outs := map[string]bool{}
	for _, fi := range reg.Formats() {
		for _, o := range fi.Out {
			outs[o] = true
		}
	}
	var choices []formatChoice
	for out := range outs {
		n := 0
		for in, c := range exts {
			if in == out {
				continue
			}
			if _, err := reg.Find("x."+in, "x."+out); err == nil {
				n += c
			}
		}
		if n > 0 {
			choices = append(choices, formatChoice{out, n})
		}
	}
	if len(choices) == 0 {
		return fmt.Errorf("none of the %d selected file(s) can be converted; run conv -formats to see what is supported", len(files))
	}
	sort.Slice(choices, func(i, j int) bool {
		if choices[i].n != choices[j].n {
			return choices[i].n > choices[j].n
		}
		return choices[i].ext < choices[j].ext
	})
	keep := ""
	if cur, ok := f.current(); ok {
		keep = cur.ext
	}
	if f.want != "" {
		keep, f.want = f.want, ""
	}
	f.total, f.choices, f.cursor = len(files), choices, 0
	f.filter.Reset()
	for i, c := range choices {
		if c.ext == keep {
			f.cursor = i
		}
	}
	return nil
}

func (f *formatScreen) visible() []formatChoice {
	q := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(f.filter.Value())), ".")
	if q == "" {
		return f.choices
	}
	var out []formatChoice
	for _, c := range f.choices {
		if strings.Contains(c.ext, q) {
			out = append(out, c)
		}
	}
	return out
}

func (f *formatScreen) current() (formatChoice, bool) {
	v := f.visible()
	if f.cursor < 0 || f.cursor >= len(v) {
		return formatChoice{}, false
	}
	return v[f.cursor], true
}

// focus puts keyboard focus on the list's filter or the output folder.
func (f *formatScreen) focus() tea.Cmd {
	f.filter.Blur()
	f.outDir.Blur()
	if !f.inOpts {
		return f.filter.Focus()
	}
	if f.opt == optOutDir {
		return f.outDir.Focus()
	}
	return nil
}

func (m Model) spec() batch.Spec {
	f := m.format
	c, _ := f.current()
	return batch.Spec{
		Inputs:    m.browser.selected,
		To:        c.ext,
		Recursive: m.browser.recursive,
		OutDir:    strings.TrimSpace(f.outDir.Value()),
	}
}

func (m Model) updateFormat(msg tea.Msg) (tea.Model, tea.Cmd) {
	f := &m.format
	key, ok := msg.(tea.KeyPressMsg)
	if ok {
		switch key.String() {
		case "tab", "shift+tab":
			f.inOpts = !f.inOpts
			return m, f.focus()
		case "enter":
			if _, ok := f.current(); !ok {
				m.status = "No format matches the filter."
				return m, nil
			}
			jobs, skips, err := batch.Plan(m.spec(), m.reg)
			if err != nil {
				m.status = err.Error()
				return m, nil
			}
			m.preview = previewScreen{jobs: jobs, skips: skips}
			m.screen = scrPreview
			f.filter.Blur()
			f.outDir.Blur()
			return m, nil
		case "esc":
			switch {
			case f.inOpts:
				f.inOpts = false
				return m, f.focus()
			case f.filter.Value() != "":
				f.filter.Reset()
				f.cursor = 0
				return m, nil
			}
			m.screen = scrInputs
			f.filter.Blur()
			return m, nil
		}
	}

	if !f.inOpts {
		if ok {
			n := len(f.visible())
			switch key.String() {
			case "up", "ctrl+p":
				f.cursor = max(0, f.cursor-1)
				return m, nil
			case "down", "ctrl+n":
				f.cursor = max(0, min(n-1, f.cursor+1))
				return m, nil
			}
		}
		before := f.filter.Value()
		var cmd tea.Cmd
		f.filter, cmd = f.filter.Update(msg)
		if f.filter.Value() != before {
			f.cursor = 0
		}
		return m, cmd
	}

	if ok {
		switch key.String() {
		case "up":
			f.opt = (f.opt + numOpts - 1) % numOpts
			return m, f.focus()
		case "down":
			f.opt = (f.opt + 1) % numOpts
			return m, f.focus()
		}
		switch f.opt {
		case optWorkers:
			switch key.String() {
			case "left", "-", "h":
				f.workers = max(0, f.workers-1)
			case "right", "+", "=", "l":
				f.workers++
			}
			return m, nil
		case optOverwrite:
			if key.String() == "space" || key.String() == "x" {
				f.overwrite = !f.overwrite
			}
			return m, nil
		case optFailFast:
			if key.String() == "space" || key.String() == "x" {
				f.failFast = !f.failFast
			}
			return m, nil
		}
	}
	if f.opt == optOutDir {
		var cmd tea.Cmd
		f.outDir, cmd = f.outDir.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m Model) viewFormat() (string, string) {
	f := m.format
	var s strings.Builder
	fmt.Fprintf(&s, "%s %d file(s) from %s\n", labelStyle.Render("Convert"), f.total, truncRight(strings.Join(m.browser.selected, ", "), m.lineWidth()-30))
	s.WriteString("\n" + f.filter.View() + "\n")

	vis := f.visible()
	h := m.bodyHeight(10)
	lo, hi := window(len(vis), f.cursor, h)
	if len(vis) == 0 {
		s.WriteString(dimStyle.Render("  no format matches") + "\n")
	}
	for i := lo; i < hi; i++ {
		c := vis[i]
		on := i == f.cursor && !f.inOpts
		name := fmt.Sprintf("%-8s", c.ext)
		if i == f.cursor {
			name = cursorStyle.Render(name)
		}
		count := fmt.Sprintf("%d of %d files", c.n, f.total)
		if c.n == f.total {
			count = "all files"
		}
		s.WriteString(pointer(on) + name + " " + dimStyle.Render(count) + "\n")
	}

	s.WriteString("\n" + labelStyle.Render("Options") + "\n")
	check := func(b bool) string {
		if b {
			return okStyle.Render("[x]")
		}
		return "[ ]"
	}
	workers := fmt.Sprintf("%d", f.workers)
	if f.workers == 0 {
		workers = fmt.Sprintf("auto (%d)", runtime.NumCPU())
	}
	rows := []string{
		"Output folder   " + f.outDir.View(),
		"Workers         ‹ " + workers + " ›",
		"Overwrite       " + check(f.overwrite) + dimStyle.Render(" replace outputs that already exist"),
		"Stop on failure " + check(f.failFast),
	}
	for i, r := range rows {
		s.WriteString(pointer(f.inOpts && f.opt == i) + r + "\n")
	}

	help := "type to filter • ↑/↓ choose • tab options • enter preview • esc back"
	if f.inOpts {
		help = "↑/↓ option • ←/→ workers • space toggle • tab formats • enter preview • esc back"
	}
	return strings.TrimRight(s.String(), "\n"), help
}
