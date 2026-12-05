// Package batch converts many files at once. Plan expands files, folders and
// glob patterns into a list of jobs without touching anything; Run converts
// them on a fixed pool of worker goroutines and reports each step on a
// channel of events, which a CLI can print and a TUI can render as progress.
package batch

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"conv/convert"
)

// Job is one file to convert.
type Job struct {
	In, Out string
}

// Skip is a file that Plan found but will not convert, and why.
type Skip struct {
	Path, Reason string
}

// Spec describes what to convert.
type Spec struct {
	// Inputs are files, folders, or glob patterns such as "photos/*.png" or
	// "src/**/*.heic" ("**" matches any number of folders).
	Inputs []string
	// To is the target format, as an extension: "webp" or ".webp".
	To string
	// Recursive includes files in subfolders of folder inputs. Patterns with
	// "**" always recurse.
	Recursive bool
	// OutDir, if set, receives every output, keeping each file's path
	// relative to the folder (or the fixed part of the pattern) it came
	// from. Empty means each output goes next to its input.
	OutDir string
}

// Finder reports whether a conversion is supported. *convert.Registry
// implements it.
type Finder interface {
	Find(inPath, outPath string) (convert.Converter, error)
}

var (
	// ErrNoMatch means an input pattern or folder matched no files.
	ErrNoMatch = errors.New("no files matched")
	// ErrCollision means two inputs would be written to the same output.
	ErrCollision = errors.New("inputs would overwrite each other")
)

// Plan expands spec into jobs. Files already in the target format, files no
// converter supports, and files whose output would replace another input are
// returned as skips rather than errors, so a mixed folder still works. A
// missing input, an input that matches nothing, or two inputs with the same
// output are errors, and no jobs are returned.
func Plan(spec Spec, f Finder) ([]Job, []Skip, error) {
	to := strings.TrimPrefix(strings.ToLower(spec.To), ".")
	if to == "" {
		return nil, nil, errors.New("no target format given")
	}
	target := convert.Ext("x." + to)

	type found struct{ path, root string }
	var files []found
	seen := map[string]bool{}
	for _, in := range spec.Inputs {
		paths, root, err := expand(in, spec.Recursive)
		if err != nil {
			return nil, nil, err
		}
		for _, p := range paths {
			abs, err := filepath.Abs(p)
			if err != nil {
				return nil, nil, err
			}
			if !seen[abs] {
				seen[abs] = true
				files = append(files, found{p, root})
			}
		}
	}

	var jobs []Job
	var skips []Skip
	outs := map[string]string{} // output abs path -> input
	var collisions []string
	for _, fl := range files {
		if convert.Ext(fl.path) == target {
			skips = append(skips, Skip{fl.path, "already ." + target})
			continue
		}
		out := outPath(fl.path, fl.root, spec.OutDir, to)
		if _, err := f.Find(fl.path, out); err != nil {
			skips = append(skips, Skip{fl.path, fmt.Sprintf("can't convert .%s to .%s", convert.Ext(fl.path), target)})
			continue
		}
		abs, err := filepath.Abs(out)
		if err != nil {
			return nil, nil, err
		}
		if seen[abs] {
			skips = append(skips, Skip{fl.path, "output " + out + " is one of the inputs"})
			continue
		}
		if prev, ok := outs[abs]; ok {
			collisions = append(collisions, fmt.Sprintf("%s and %s both become %s", prev, fl.path, out))
			continue
		}
		outs[abs] = fl.path
		jobs = append(jobs, Job{In: fl.path, Out: out})
	}
	if len(collisions) > 0 {
		return nil, nil, fmt.Errorf("%w:\n  %s", ErrCollision, strings.Join(collisions, "\n  "))
	}
	return jobs, skips, nil
}

// outPath swaps the extension of in for to, and moves it under outDir
// (keeping its path relative to root) when outDir is set.
func outPath(in, root, outDir, to string) string {
	out := strings.TrimSuffix(in, filepath.Ext(in)) + "." + to
	if outDir == "" {
		return out
	}
	rel, err := filepath.Rel(root, out)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		rel = filepath.Base(out)
	}
	return filepath.Join(outDir, rel)
}

// expand turns one input into the files it names, plus the root that their
// paths are relative to under an output folder.
func expand(in string, recursive bool) ([]string, string, error) {
	if hasMeta(in) {
		return glob(in)
	}
	info, err := os.Stat(in)
	if err != nil {
		return nil, "", err
	}
	if !info.IsDir() {
		return []string{in}, filepath.Dir(in), nil
	}
	var files []string
	err = filepath.WalkDir(in, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == in {
			return nil
		}
		if hidden(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if !recursive {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	if len(files) == 0 {
		return nil, "", fmt.Errorf("%w in folder %s", ErrNoMatch, in)
	}
	return files, in, nil
}

// glob matches a pattern with path.Match syntax per path segment, plus "**"
// for any number of folders. Hidden files and folders are left out unless
// the pattern segment itself starts with a dot.
func glob(pattern string) ([]string, string, error) {
	segs := strings.Split(filepath.ToSlash(pattern), "/")
	for _, s := range segs {
		if _, err := path.Match(s, ""); err != nil {
			return nil, "", fmt.Errorf("bad pattern %q: %w", pattern, err)
		}
	}
	// The fixed folders before the first wildcard are where the walk starts
	// and what output paths are relative to.
	i := 0
	for i < len(segs)-1 && !hasMeta(segs[i]) {
		i++
	}
	root := filepath.FromSlash(strings.Join(segs[:i], "/"))
	if root == "" {
		root = "."
		if strings.HasPrefix(pattern, "/") {
			root = "/"
		}
	}
	rest := segs[i:]

	var files []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			return nil // unreadable subfolder: leave it out
		}
		if p == root {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if d.IsDir() {
			if !canMatchUnder(rest, parts) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() && match(rest, parts) {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	if len(files) == 0 {
		return nil, "", fmt.Errorf("%w %s", ErrNoMatch, pattern)
	}
	sort.Strings(files)
	return files, root, nil
}

// match reports whether path segments name match pattern segments pat.
func match(pat, name []string) bool {
	if len(pat) == 0 {
		return len(name) == 0
	}
	if pat[0] == "**" {
		for k := 0; k <= len(name); k++ {
			if k > 0 && hidden(name[k-1]) {
				return false
			}
			if match(pat[1:], name[k:]) {
				return true
			}
		}
		return false
	}
	if len(name) == 0 || !matchSeg(pat[0], name[0]) {
		return false
	}
	return match(pat[1:], name[1:])
}

// canMatchUnder reports whether some file inside folder dir (given as path
// segments) could match pat, so the walk can skip folders that can't.
func canMatchUnder(pat, dir []string) bool {
	for i, d := range dir {
		if i >= len(pat) {
			return false
		}
		if pat[i] == "**" {
			// ** absorbs the next k folders, none of them hidden.
			for k := 0; k <= len(dir)-i; k++ {
				if k > 0 && hidden(dir[i+k-1]) {
					break
				}
				if k == len(dir)-i || canMatchUnder(pat[i+1:], dir[i+k:]) {
					return true
				}
			}
			return false
		}
		if !matchSeg(pat[i], d) {
			return false
		}
	}
	return len(pat) > len(dir)
}

func matchSeg(pat, name string) bool {
	if hidden(name) && !strings.HasPrefix(pat, ".") {
		return false
	}
	ok, _ := path.Match(pat, name)
	return ok
}

func hasMeta(s string) bool { return strings.ContainsAny(s, "*?[") }

// hidden reports dotfiles, which also covers the .conv-* temp files that
// convert writes while a job is running.
func hidden(name string) bool { return strings.HasPrefix(name, ".") && name != "." && name != ".." }

// Files expands inputs (files, folders and patterns, as in Spec) into the
// files they name, without choosing a target format. A UI uses it to see
// which formats a selection could be converted to before calling Plan.
func Files(inputs []string, recursive bool) ([]string, error) {
	var files []string
	seen := map[string]bool{}
	for _, in := range inputs {
		paths, _, err := expand(in, recursive)
		if err != nil {
			return nil, err
		}
		for _, p := range paths {
			abs, err := filepath.Abs(p)
			if err != nil {
				return nil, err
			}
			if !seen[abs] {
				seen[abs] = true
				files = append(files, p)
			}
		}
	}
	return files, nil
}
