// Package convert turns one file into another by picking a converter from the
// input and output file extensions. Converters are safe to call from many
// goroutines at once: they hold no shared state, honour context cancellation,
// and return errors (with the tool's own stderr) instead of printing.
package convert

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Converter converts files between a set of formats.
type Converter interface {
	// Name is a short label for the converter, e.g. "ffmpeg".
	Name() string
	// Supports reports whether the converter can turn an `in` file into an
	// `out` file. Both are normalised extensions without the dot ("png").
	Supports(in, out string) bool
	// Convert writes outPath from inPath. The output directory exists and
	// outPath may already exist as an empty file; Convert overwrites it.
	Convert(ctx context.Context, inPath, outPath string) error
}

// Lister is optionally implemented by converters that can describe the
// formats they read and write, for help output and future UIs.
type Lister interface {
	Formats() (in, out []string)
}

// Options control Registry.Convert.
type Options struct {
	// Overwrite replaces an existing output file instead of failing.
	Overwrite bool
}

var (
	// ErrUnsupported means no converter handles the input/output pair.
	ErrUnsupported = errors.New("unsupported conversion")
	// ErrExists means the output file is already there and Overwrite is off.
	ErrExists = errors.New("output file already exists")
	// ErrSameFile means input and output name the same file.
	ErrSameFile = errors.New("input and output are the same file")
	// ErrEmptyOutput means the tool reported success but wrote nothing.
	ErrEmptyOutput = errors.New("no output was written")
)

// Registry is an ordered list of converters; the first one that supports a
// pair wins. A Registry is read-only after construction and safe for
// concurrent use.
type Registry struct {
	converters []Converter
}

// NewRegistry returns a registry that tries converters in the given order.
func NewRegistry(cs ...Converter) *Registry {
	return &Registry{converters: cs}
}

// Default returns the registry with every built-in converter, ordered so
// the most specific tool for a pair is tried first.
func Default() *Registry {
	return NewRegistry(
		Data{},
		ImageMagick{},
		FFmpeg{},
		Office{},
		DocToPDF{},
		Pandoc{},
	)
}

// Ext returns the normalised extension of path: lower case, no dot, with
// common aliases folded together (jpeg→jpg, yml→yaml, ...).
func Ext(path string) string {
	e := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	if a, ok := aliases[e]; ok {
		return a
	}
	return e
}

var aliases = map[string]string{
	"jpeg":     "jpg",
	"tif":      "tiff",
	"heif":     "heic",
	"yml":      "yaml",
	"htm":      "html",
	"markdown": "md",
	"latex":    "tex",
}

// Find returns the converter for turning inPath into outPath.
func (r *Registry) Find(inPath, outPath string) (Converter, error) {
	in, out := Ext(inPath), Ext(outPath)
	for _, c := range r.converters {
		if c.Supports(in, out) {
			return c, nil
		}
	}
	return nil, fmt.Errorf("%w: .%s to .%s", ErrUnsupported, in, out)
}

// Convert checks the paths, picks a converter and runs it.
func (r *Registry) Convert(ctx context.Context, inPath, outPath string, opts Options) error {
	inInfo, err := os.Stat(inPath)
	if err != nil {
		return err
	}
	if inInfo.IsDir() {
		return fmt.Errorf("%s is a directory", inPath)
	}
	if outInfo, err := os.Stat(outPath); err == nil {
		if os.SameFile(inInfo, outInfo) {
			return ErrSameFile
		}
		if !opts.Overwrite {
			return fmt.Errorf("%w: %s", ErrExists, outPath)
		}
	}
	c, err := r.Find(inPath, outPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	// Write to a temporary file next to the target and rename it into place
	// on success, so a failed or cancelled job never leaves a half-written
	// file or clobbers an existing one.
	tmp, err := os.CreateTemp(filepath.Dir(outPath), ".conv-*-"+filepath.Base(outPath))
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	tmp.Close()
	defer os.Remove(tmpPath) // no-op after a successful rename

	if err := c.Convert(ctx, inPath, tmpPath); err != nil {
		return fmt.Errorf("%s: %w", c.Name(), err)
	}
	// Some tools exit cleanly without writing anything, e.g. ImageMagick
	// when it was built without an encoder for the target format.
	if info, err := os.Stat(tmpPath); err != nil || info.Size() == 0 {
		return fmt.Errorf("%s: %w: .%s (the tool may lack support for writing this format)", c.Name(), ErrEmptyOutput, Ext(outPath))
	}
	return os.Rename(tmpPath, outPath)
}

// Formats lists, per converter, what it reads and writes.
func (r *Registry) Formats() []FormatInfo {
	var infos []FormatInfo
	for _, c := range r.converters {
		if l, ok := c.(Lister); ok {
			in, out := l.Formats()
			infos = append(infos, FormatInfo{Name: c.Name(), In: in, Out: out})
		}
	}
	return infos
}

// FormatInfo describes one converter's formats.
type FormatInfo struct {
	Name    string
	In, Out []string
}

// set is a small helper for format lists.
type set map[string]bool

func newSet(items ...string) set {
	s := set{}
	for _, i := range items {
		s[i] = true
	}
	return s
}

func union(sets ...set) set {
	u := set{}
	for _, s := range sets {
		for k := range s {
			u[k] = true
		}
	}
	return u
}

func (s set) sorted() []string {
	out := make([]string, 0, len(s))
	for k := range s {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
