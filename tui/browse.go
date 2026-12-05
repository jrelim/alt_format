package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"conv/batch"
)

type entry struct {
	name string
	path string // absolute
	dir  bool
}

// browser is the inputs screen: a folder listing where files and folders
// can be marked, and a box for typing glob patterns.
type browser struct {
	start     string // the working directory, which selections are relative to
	cwd       string // the folder being shown
	entries   []entry
	cursor    int
	selected  []string // in the order chosen, as passed to batch.Plan
	recursive bool
	typing    bool
	pattern   textinput.Model
	err       error // reading cwd failed
}

func newBrowser(cwd string, selected []string, recursive bool) browser {
	ti := textinput.New()
	ti.Prompt = "pattern: "
	ti.Placeholder = "photos/**/*.png"
	b := browser{start: cwd, cwd: cwd, selected: slices.Clone(selected), recursive: recursive, pattern: ti}
	b.load()
	b.cursor = b.firstEntry()
	return b
}

// firstEntry is where the cursor starts in a folder: on its first item
// rather than on "..".
func (b *browser) firstEntry() int {
	if len(b.entries) > 1 && b.entries[0].name == ".." {
		return 1
	}
	return 0
}

// load reads the shown folder: parent first, then folders, then files,
// leaving out hidden ones as batch.Plan does.
func (b *browser) load() {
	b.entries, b.err = nil, nil
	if parent := filepath.Dir(b.cwd); parent != b.cwd {
		b.entries = append(b.entries, entry{name: "..", path: parent, dir: true})
	}
	des, err := os.ReadDir(b.cwd)
	if err != nil {
		b.err = err
	}
	var dirs, files []entry
	for _, d := range des {
		if strings.HasPrefix(d.Name(), ".") {
			continue
		}
		e := entry{name: d.Name(), path: filepath.Join(b.cwd, d.Name())}
		if d.IsDir() {
			e.dir = true
			dirs = append(dirs, e)
		} else if d.Type().IsRegular() {
			files = append(files, e)
		} else if info, err := os.Stat(e.path); err == nil { // follow links
			e.dir = info.IsDir()
			if e.dir {
				dirs = append(dirs, e)
			} else {
				files = append(files, e)
			}
		}
	}
	byName := func(s []entry) {
		sort.Slice(s, func(i, j int) bool { return strings.ToLower(s[i].name) < strings.ToLower(s[j].name) })
	}
	byName(dirs)
	byName(files)
	b.entries = append(append(b.entries, dirs...), files...)
	b.cursor = min(b.cursor, max(0, len(b.entries)-1))
}

// rel is how a path is shown and passed on: relative to the starting
// folder when it is inside it, absolute otherwise.
func (b *browser) rel(abs string) string {
	r, err := filepath.Rel(b.start, abs)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return abs
	}
	return r
}

func (b *browser) isSelected(abs string) bool {
	return slices.Contains(b.selected, b.rel(abs))
}

func (b *browser) toggle(abs string) {
	r := b.rel(abs)
	if i := slices.Index(b.selected, r); i >= 0 {
		b.selected = slices.Delete(b.selected, i, i+1)
	} else {
		b.selected = append(b.selected, r)
	}
}

func (b *browser) cd(dir string) {
	prev := b.cwd
	b.cwd, b.cursor = dir, 0
	b.load()
	b.cursor = b.firstEntry()
	// Going up: put the cursor on the folder we came from.
	for i, e := range b.entries {
		if e.path == prev && e.name != ".." {
			b.cursor = i
		}
	}
}

func (m Model) updateInputs(msg tea.Msg) (tea.Model, tea.Cmd) {
	b := &m.browser
	key, ok := msg.(tea.KeyPressMsg)
	if b.typing {
		if ok {
			switch key.String() {
			case "esc":
				b.typing = false
				b.pattern.Blur()
				return m, nil
			case "enter":
				p := strings.TrimSpace(b.pattern.Value())
				if p == "" {
					b.typing = false
					b.pattern.Blur()
					return m, nil
				}
				if _, err := batch.Files([]string{p}, b.recursive); err != nil {
					m.status = err.Error()
					return m, nil
				}
				if !slices.Contains(b.selected, p) {
					b.selected = append(b.selected, p)
				}
				b.pattern.Reset()
				b.typing = false
				b.pattern.Blur()
				return m, nil
			}
		}
		var cmd tea.Cmd
		b.pattern, cmd = b.pattern.Update(msg)
		return m, cmd
	}
	if !ok {
		return m, nil
	}

	var cur *entry
	if b.cursor < len(b.entries) {
		cur = &b.entries[b.cursor]
	}
	page := m.bodyHeight(4)
	switch key.String() {
	case "up", "k":
		b.cursor = max(0, b.cursor-1)
	case "down", "j":
		b.cursor = min(len(b.entries)-1, b.cursor+1)
	case "pgup":
		b.cursor = max(0, b.cursor-page)
	case "pgdown":
		b.cursor = max(0, min(len(b.entries)-1, b.cursor+page))
	case "home", "g":
		b.cursor = 0
	case "end", "G":
		b.cursor = max(0, len(b.entries)-1)
	case "enter", "right", "l":
		if cur == nil {
			break
		}
		if cur.dir {
			b.cd(cur.path)
		} else {
			b.toggle(cur.path)
		}
	case "left", "h", "backspace":
		if parent := filepath.Dir(b.cwd); parent != b.cwd {
			b.cd(parent)
		}
	case "space":
		if cur != nil && cur.name != ".." {
			b.toggle(cur.path)
			b.cursor = min(len(b.entries)-1, b.cursor+1)
		}
	case "a":
		// Mark every file here, or unmark them all if they already are.
		var files []entry
		all := true
		for _, e := range b.entries {
			if !e.dir {
				files = append(files, e)
				all = all && b.isSelected(e.path)
			}
		}
		for _, e := range files {
			if all == b.isSelected(e.path) {
				b.toggle(e.path)
			}
		}
	case "p", "/":
		b.typing = true
		return m, b.pattern.Focus()
	case "r":
		b.recursive = !b.recursive
	case "x":
		b.selected = nil
	case "tab":
		if len(b.selected) == 0 {
			m.status = "Mark at least one file or folder with space, or add a pattern with p."
			return m, nil
		}
		if err := m.format.load(m.reg, b.selected, b.recursive); err != nil {
			m.status = err.Error()
			return m, nil
		}
		m.screen = scrFormat
		return m, m.format.focus()
	case "esc", "q":
		return m, tea.Quit
	}
	return m, nil
}

func (m Model) viewInputs() (string, string) {
	b := m.browser
	w := m.lineWidth()
	var s strings.Builder
	s.WriteString(labelStyle.Render("Folder ") + truncLeft(b.cwd, w-7) + "\n")
	if b.err != nil {
		s.WriteString(errStyle.Render(b.err.Error()) + "\n")
	}
	h := m.bodyHeight(4)
	lo, hi := window(len(b.entries), b.cursor, h)
	if len(b.entries) == 0 {
		s.WriteString(dimStyle.Render("  (empty folder)") + "\n")
	}
	for i := lo; i < hi; i++ {
		e := b.entries[i]
		mark := "[ ] "
		if e.name == ".." {
			mark = "    "
		} else if b.isSelected(e.path) {
			mark = okStyle.Render("[x] ")
		}
		name := truncRight(e.name, w-8)
		if e.dir {
			name = dirStyle.Render(name + "/")
		}
		s.WriteString(pointer(i == b.cursor) + mark + name + "\n")
	}
	for i := hi - lo; i < min(h, max(1, len(b.entries))); i++ {
		s.WriteString("\n")
	}

	s.WriteString("\n")
	sub := "off"
	if b.recursive {
		sub = "on"
	}
	sel := dimStyle.Render("nothing yet")
	if len(b.selected) > 0 {
		sel = truncRight(strings.Join(b.selected, ", "), w-20)
	}
	s.WriteString(labelStyle.Render(fmt.Sprintf("Selected (%d) ", len(b.selected))) + sel + "\n")
	s.WriteString(labelStyle.Render("Subfolders ") + sub)
	if b.typing {
		s.WriteString("\n" + b.pattern.View())
		return s.String(), "enter add pattern • esc cancel • ** matches any number of folders"
	}
	return s.String(), "↑/↓ move • space mark • enter/→ open folder • ← up • a mark all files • p pattern • r subfolders • x clear • tab next • q quit"
}
