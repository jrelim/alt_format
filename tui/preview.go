package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"conv/batch"
)

// previewScreen is the dry run: what Plan would do, before anything runs.
type previewScreen struct {
	jobs   []batch.Job
	skips  []batch.Skip
	scroll int
}

func (p previewScreen) lines(w int) []string {
	var out []string
	half := max(10, (w-6)/2)
	for _, j := range p.jobs {
		out = append(out, truncLeft(j.In, half)+dimStyle.Render(" → ")+truncLeft(j.Out, half))
	}
	for _, s := range p.skips {
		out = append(out, warnStyle.Render("skip ")+truncLeft(s.Path, half)+dimStyle.Render(": "+s.Reason))
	}
	return out
}

func (m Model) updatePreview(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	p := &m.preview
	n := len(p.jobs) + len(p.skips)
	h := m.bodyHeight(2)
	last := max(0, n-h)
	switch key.String() {
	case "up", "k":
		p.scroll = max(0, p.scroll-1)
	case "down", "j":
		p.scroll = min(last, p.scroll+1)
	case "pgup":
		p.scroll = max(0, p.scroll-h)
	case "pgdown", "space":
		p.scroll = min(last, p.scroll+h)
	case "enter":
		if len(p.jobs) == 0 {
			m.status = "Nothing to convert. Press esc to change the format or inputs."
			return m, nil
		}
		return m.startRun(p.jobs, m.format.overwrite)
	case "esc":
		m.screen = scrFormat
		return m, m.format.focus()
	case "q":
		return m, tea.Quit
	}
	return m, nil
}

func (m Model) viewPreview() (string, string) {
	p := m.preview
	var s strings.Builder
	c, _ := m.format.current()
	dest := "next to each input"
	if d := strings.TrimSpace(m.format.outDir.Value()); d != "" {
		dest = "into " + d
	}
	fmt.Fprintf(&s, "%s, %s, writing %s %s\n\n",
		labelStyle.Render(fmt.Sprintf("%d to convert to .%s", len(p.jobs), c.ext)),
		warnStyle.Render(fmt.Sprintf("%d skipped", len(p.skips))),
		dest, dimStyle.Render("(nothing has changed yet)"))
	lines := p.lines(m.lineWidth())
	h := m.bodyHeight(2)
	end := min(len(lines), p.scroll+h)
	s.WriteString(strings.Join(lines[p.scroll:end], "\n"))
	if end < len(lines) {
		s.WriteString("\n" + dimStyle.Render(fmt.Sprintf("… %d more", len(lines)-end)))
	}
	return s.String(), "enter start converting • ↑/↓ scroll • esc back • q quit"
}
