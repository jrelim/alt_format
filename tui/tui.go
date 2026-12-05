// Package tui is the interactive terminal interface for conv, built on
// Bubbletea v2. It walks through five screens: pick inputs, choose a target
// format and options, preview the plan (a dry run), watch the conversions
// run, and review a summary. It drives the batch package and changes
// nothing on disk until the user starts a run from the preview.
package tui

import (
	"context"
	"errors"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"

	"conv/batch"
	"conv/convert"
)

// Registry is what the interface needs from a converter registry.
// *convert.Registry implements it.
type Registry interface {
	batch.Finder
	batch.Converter
	Formats() []convert.FormatInfo
}

// Config pre-fills the interface, typically from command-line flags.
type Config struct {
	Inputs    []string // files, folders or patterns to start with
	To        string   // target format to preselect
	Recursive bool
	OutDir    string
	Workers   int // 0 means one per CPU
	Overwrite bool
	FailFast  bool
}

// Result says how the session ended, for the exit code.
type Result struct {
	// Failed is true if the last run had failures or was stopped early.
	Failed bool
}

// Run shows the interface until the user quits. Cancelling ctx stops any
// running conversions and closes the interface.
func Run(ctx context.Context, reg Registry, cfg Config) (Result, error) {
	m := New(ctx, reg, cfg)
	final, err := tea.NewProgram(m, tea.WithContext(ctx)).Run()
	fm, _ := final.(Model)
	if fm.cancel != nil {
		fm.cancel() // the user quit mid-run: stop the external tools
	}
	if err != nil && ctx.Err() != nil && errors.Is(err, tea.ErrProgramKilled) {
		err = nil
	}
	res := Result{Failed: fm.ran && (fm.prog.Failed > 0 || fm.notStarted > 0)}
	if fm.screen == scrRunning {
		res.Failed = true
	}
	return res, err
}

type screen int

const (
	scrInputs screen = iota
	scrFormat
	scrPreview
	scrRunning
	scrSummary
)

var screenNames = []string{"Inputs", "Format", "Preview", "Convert", "Done"}

// Model is the Bubbletea model for the whole interface.
type Model struct {
	ctx    context.Context
	reg    Registry
	cfg    Config
	screen screen
	width  int
	height int
	status string // an error or hint shown above the key help

	browser browser
	format  formatScreen
	preview previewScreen
	run     runScreen

	// Set while a batch is running, so quitting can stop it.
	cancel context.CancelFunc
	ran    bool
	// Copied out of run so Run can report the result.
	prog       batch.Progress
	notStarted int
}

// New builds the model. Inputs in cfg start selected; if there are any,
// the interface opens on the format screen.
func New(ctx context.Context, reg Registry, cfg Config) Model {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	m := Model{
		ctx:     ctx,
		reg:     reg,
		cfg:     cfg,
		browser: newBrowser(cwd, cfg.Inputs, cfg.Recursive),
		format:  newFormatScreen(cfg),
		run:     newRunScreen(),
	}
	if len(cfg.Inputs) > 0 {
		if err := m.format.load(reg, m.browser.selected, m.browser.recursive); err != nil {
			m.status = err.Error()
		} else {
			m.screen = scrFormat
		}
	}
	return m
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd {
	if m.screen == scrFormat {
		return m.format.filter.Focus()
	}
	return nil
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" && m.screen != scrRunning {
			return m, tea.Quit
		}
		m.status = ""
	case eventMsg, runDoneMsg:
		return m.updateRunning(msg)
	}

	switch m.screen {
	case scrInputs:
		return m.updateInputs(msg)
	case scrFormat:
		return m.updateFormat(msg)
	case scrPreview:
		return m.updatePreview(msg)
	case scrRunning:
		return m.updateRunning(msg)
	case scrSummary:
		return m.updateSummary(msg)
	}
	return m, nil
}

// View implements tea.Model.
func (m Model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.WindowTitle = "conv"
	return v
}

func (m Model) render() string {
	var body, help string
	switch m.screen {
	case scrInputs:
		body, help = m.viewInputs()
	case scrFormat:
		body, help = m.viewFormat()
	case scrPreview:
		body, help = m.viewPreview()
	case scrRunning:
		body, help = m.viewRunning()
	case scrSummary:
		body, help = m.viewSummary()
	}
	var b strings.Builder
	b.WriteString(m.header())
	b.WriteString("\n\n")
	b.WriteString(body)
	b.WriteString("\n\n")
	if m.status != "" {
		b.WriteString(errStyle.Render(m.status))
		b.WriteString("\n")
	}
	b.WriteString(helpStyle.Render(help))
	return b.String()
}

func (m Model) header() string {
	parts := []string{titleStyle.Render(" conv ")}
	for i, name := range screenNames {
		if screen(i) == m.screen {
			parts = append(parts, stepOnStyle.Render(name))
		} else {
			parts = append(parts, stepStyle.Render(name))
		}
	}
	return strings.Join(parts, stepStyle.Render(" › "))
}

// bodyHeight is the number of lines a screen's list may use, leaving room
// for the header, the screen's own lines, the status and the help.
func (m Model) bodyHeight(reserved int) int {
	h := m.height
	if h == 0 {
		h = 24
	}
	return max(3, h-6-reserved)
}

func (m Model) lineWidth() int {
	if m.width == 0 {
		return 80
	}
	return m.width
}
