package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/progress"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"

	"conv/batch"
	"conv/convert"
)

// eventMsg carries one batch event into Update. id ties it to a run, so a
// stale event from an earlier run is ignored.
type eventMsg struct {
	id int
	e  batch.Event
}

// runDoneMsg says a run's event channel is closed.
type runDoneMsg struct{ id int }

// waitEvent reads the next event. Update asks for the next one after
// handling each, which keeps the batch workers and the screen in step.
func waitEvent(id int, ch <-chan batch.Event) tea.Cmd {
	return func() tea.Msg {
		e, ok := <-ch
		if !ok {
			return runDoneMsg{id}
		}
		return eventMsg{id, e}
	}
}

type logLine struct {
	kind batch.Kind
	text string
}

const maxLog = 1000

// runScreen shows a run in progress and, after it, the summary.
type runScreen struct {
	id       int
	events   <-chan batch.Event
	prog     batch.Progress
	running  map[int]batch.Job
	log      []logLine
	spin     spinner.Model
	bar      progress.Model
	started  time.Time
	elapsed  time.Duration
	stopping bool

	failed     []batch.Event
	existed    []batch.Job
	notStarted int
	scroll     int
}

func newRunScreen() runScreen {
	return runScreen{
		spin: spinner.New(spinner.WithSpinner(spinner.Dot), spinner.WithStyle(cursorStyle)),
		bar:  progress.New(progress.WithDefaultBlend()),
	}
}

// startRun converts jobs, replacing any earlier run's results.
func (m Model) startRun(jobs []batch.Job, overwrite bool) (tea.Model, tea.Cmd) {
	ctx, cancel := context.WithCancel(m.ctx)
	r := &m.run
	r.id++
	r.events = batch.Run(ctx, m.reg, jobs, batch.Options{
		Workers:   m.format.workers,
		Overwrite: overwrite,
		FailFast:  m.format.failFast,
	})
	r.prog = batch.Progress{Total: len(jobs)}
	r.running = map[int]batch.Job{}
	r.log, r.failed, r.existed = nil, nil, nil
	r.notStarted, r.scroll, r.stopping = 0, 0, false
	r.started = time.Now()
	m.cancel = cancel
	m.ran = true
	m.screen = scrRunning
	return m, tea.Batch(waitEvent(r.id, r.events), r.spin.Tick)
}

func (m Model) updateRunning(msg tea.Msg) (tea.Model, tea.Cmd) {
	r := &m.run
	switch msg := msg.(type) {
	case eventMsg:
		if msg.id != r.id {
			return m, nil
		}
		e := msg.e
		r.prog = e.Progress
		m.prog = e.Progress
		switch e.Kind {
		case batch.Started:
			r.running[e.Index] = e.Job
		case batch.Done:
			delete(r.running, e.Index)
			r.addLog(e.Kind, fmt.Sprintf("%s → %s %s", e.Job.In, e.Job.Out, dimStyle.Render(e.Elapsed.Round(time.Millisecond).String())))
		case batch.Failed:
			delete(r.running, e.Index)
			r.failed = append(r.failed, e)
			r.addLog(e.Kind, e.Job.In+": "+firstLine(e.Err.Error()))
		case batch.Skipped:
			delete(r.running, e.Index)
			if errors.Is(e.Err, convert.ErrExists) {
				r.existed = append(r.existed, e.Job)
				r.addLog(e.Kind, e.Job.Out+" already exists")
			} else {
				r.notStarted++
				m.notStarted = r.notStarted
			}
		}
		return m, waitEvent(r.id, r.events)
	case runDoneMsg:
		if msg.id != r.id {
			return m, nil
		}
		r.elapsed = time.Since(r.started)
		if m.cancel != nil {
			m.cancel()
			m.cancel = nil
		}
		m.screen = scrSummary
		return m, nil
	case spinner.TickMsg:
		if m.screen != scrRunning {
			return m, nil // let the spinner stop
		}
		var cmd tea.Cmd
		r.spin, cmd = r.spin.Update(msg)
		return m, cmd
	case tea.KeyPressMsg:
		switch msg.String() {
		case "ctrl+c", "q", "esc":
			if r.stopping {
				return m, tea.Quit
			}
			r.stopping = true
			if m.cancel != nil {
				m.cancel()
			}
		}
	}
	return m, nil
}

func (r *runScreen) addLog(k batch.Kind, text string) {
	r.log = append(r.log, logLine{k, text})
	if len(r.log) > maxLog {
		r.log = slices.Delete(r.log, 0, len(r.log)-maxLog)
	}
}

func (l logLine) render(w int) string {
	switch l.kind {
	case batch.Done:
		return okStyle.Render("ok   ") + truncRight(l.text, w-5)
	case batch.Failed:
		return errStyle.Render("FAIL ") + truncRight(l.text, w-5)
	default:
		return warnStyle.Render("skip ") + truncRight(l.text, w-5)
	}
}

func (m Model) counts(p batch.Progress) string {
	return fmt.Sprintf("%s  %s  %s",
		okStyle.Render(fmt.Sprintf("%d converted", p.Done)),
		errStyle.Render(fmt.Sprintf("%d failed", p.Failed)),
		warnStyle.Render(fmt.Sprintf("%d skipped", p.Skipped)))
}

func (m Model) viewRunning() (string, string) {
	r := m.run
	w := m.lineWidth()
	var s strings.Builder
	bar := r.bar
	bar.SetWidth(min(60, w-20))
	pct := 0.0
	if r.prog.Total > 0 {
		pct = float64(r.prog.Finished()) / float64(r.prog.Total)
	}
	fmt.Fprintf(&s, "%s  %d/%d  %s\n", bar.ViewAs(pct), r.prog.Finished(), r.prog.Total,
		dimStyle.Render(time.Since(r.started).Round(time.Second).String()))
	s.WriteString(m.counts(r.prog) + "\n\n")

	idx := make([]int, 0, len(r.running))
	for i := range r.running {
		idx = append(idx, i)
	}
	slices.Sort(idx)
	s.WriteString(labelStyle.Render(fmt.Sprintf("Converting (%d)", len(idx))) + "\n")
	for _, i := range idx {
		j := r.running[i]
		s.WriteString(r.spin.View() + " " + truncLeft(j.In, w-4) + "\n")
	}
	h := m.bodyHeight(4 + len(idx))
	lo := max(0, len(r.log)-h)
	if len(r.log) > 0 {
		s.WriteString("\n")
	}
	for _, l := range r.log[lo:] {
		s.WriteString(l.render(w) + "\n")
	}
	help := "q stop"
	if r.stopping {
		help = "stopping: waiting for running conversions to end • q again to quit now"
	}
	return strings.TrimRight(s.String(), "\n"), help
}

func (m Model) updateSummary(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	r := &m.run
	switch key.String() {
	case "up", "k":
		r.scroll = max(0, r.scroll-1)
	case "down", "j":
		r.scroll = min(max(0, len(r.failed)-1), r.scroll+1)
	case "r":
		if len(r.failed) == 0 {
			m.status = "Nothing failed."
			return m, nil
		}
		jobs := make([]batch.Job, len(r.failed))
		for i, e := range r.failed {
			jobs[i] = e.Job
		}
		return m.startRun(jobs, m.format.overwrite)
	case "o":
		if len(r.existed) == 0 {
			m.status = "No outputs were skipped for already existing."
			return m, nil
		}
		return m.startRun(slices.Clone(r.existed), true)
	case "n":
		m.screen = scrInputs
		m.browser.load() // show the new outputs
	case "q", "esc", "enter":
		return m, tea.Quit
	}
	return m, nil
}

func (m Model) viewSummary() (string, string) {
	r := m.run
	w := m.lineWidth()
	var s strings.Builder
	head := "Finished"
	if r.notStarted > 0 || r.stopping {
		head = "Stopped"
	}
	fmt.Fprintf(&s, "%s in %s\n%s\n", labelStyle.Render(head), r.elapsed.Round(time.Millisecond), m.counts(r.prog))
	if r.notStarted > 0 {
		why := "you stopped the run"
		if !r.stopping {
			why = "stopped after a failure"
		}
		s.WriteString(warnStyle.Render(fmt.Sprintf("%d file(s) not started: %s", r.notStarted, why)) + "\n")
	}
	if len(r.existed) > 0 {
		s.WriteString(warnStyle.Render(fmt.Sprintf("%d output(s) already existed and were left alone", len(r.existed))) + "\n")
	}
	if len(r.failed) > 0 {
		s.WriteString("\n" + labelStyle.Render("Failures") + "\n")
		h := m.bodyHeight(6)
		lo, hi := window(len(r.failed), r.scroll, h/2)
		for i := lo; i < hi; i++ {
			e := r.failed[i]
			s.WriteString(pointer(i == r.scroll) + errStyle.Render(truncLeft(e.Job.In, w-2)) + "\n")
			// The selected failure shows more of the tool's output.
			lines := strings.Split(strings.TrimSpace(e.Err.Error()), "\n")
			show := 1
			if i == r.scroll {
				show = 6
			}
			for _, line := range lines[:min(show, len(lines))] {
				s.WriteString("    " + dimStyle.Render(truncRight(line, w-4)) + "\n")
			}
		}
	}
	var keys []string
	if len(r.failed) > 0 {
		keys = append(keys, "↑/↓ failures", "r retry failed")
	}
	if len(r.existed) > 0 {
		keys = append(keys, "o overwrite existing")
	}
	keys = append(keys, "n new batch", "q quit")
	return strings.TrimRight(s.String(), "\n"), strings.Join(keys, " • ")
}
