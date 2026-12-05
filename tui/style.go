package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// Plain ANSI colours, so the terminal's own theme decides the shades.
var (
	titleStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(lipgloss.Color("6"))
	stepStyle   = lipgloss.NewStyle().Faint(true)
	stepOnStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6"))
	helpStyle   = lipgloss.NewStyle().Faint(true)
	errStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	okStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	warnStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	dimStyle    = lipgloss.NewStyle().Faint(true)
	cursorStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6"))
	dirStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("4")).Bold(true)
	labelStyle  = lipgloss.NewStyle().Bold(true)
)

// truncLeft shortens s to width w by cutting from the start, which keeps the
// file name at the end of a long path visible.
func truncLeft(s string, w int) string {
	r := []rune(s)
	if w <= 1 || len(r) <= w {
		return s
	}
	return "…" + string(r[len(r)-w+1:])
}

// truncRight shortens s to width w by cutting from the end.
func truncRight(s string, w int) string {
	r := []rune(s)
	if w <= 1 || len(r) <= w {
		return s
	}
	return string(r[:w-1]) + "…"
}

// window returns the range [lo, hi) of a list of n items to show in h lines
// so that the cursor stays visible.
func window(n, cursor, h int) (lo, hi int) {
	if n <= h {
		return 0, n
	}
	lo = max(0, min(cursor-h/2, n-h))
	return lo, lo + h
}

// pointer marks the cursor line.
func pointer(on bool) string {
	if on {
		return cursorStyle.Render("› ")
	}
	return "  "
}

// firstLine keeps a tool's multi-line error to one line in a list.
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " …"
	}
	return s
}
