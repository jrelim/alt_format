// Command conv converts files to other formats, inferred from the
// extensions: `conv photo.heic photo.jpg`, or many at once with
// `conv -to webp photos/`.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"conv/batch"
	"conv/convert"
	"conv/tui"
)

func main() {
	force := flag.Bool("f", false, "overwrite output files that already exist")
	list := flag.Bool("formats", false, "list supported formats and exit")
	to := flag.String("to", "", "batch mode: convert every input to this format, e.g. webp")
	recursive := flag.Bool("r", false, "batch mode: include files in subfolders of folder inputs")
	outDir := flag.String("o", "", "batch mode: write outputs to this folder, keeping subfolders (default: next to each input)")
	workers := flag.Int("j", 0, "batch mode: conversions to run at once (default: one per CPU)")
	dryRun := flag.Bool("n", false, "batch mode: show what would be converted, and convert nothing")
	failFast := flag.Bool("fail-fast", false, "batch mode: stop at the first failure")
	ui := flag.Bool("ui", false, "open the interactive interface, with any inputs and flags filled in")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: conv                 (in a terminal: opens the interactive interface)")
		fmt.Fprintln(os.Stderr, "       conv -ui [-to <format>] [flags] [<file|folder|pattern>...]")
		fmt.Fprintln(os.Stderr, "       conv [-f] <input> <output>")
		fmt.Fprintln(os.Stderr, "       conv -to <format> [-r] [-o dir] [-j n] [-n] [-f] <file|folder|pattern>...")
		fmt.Fprintln(os.Stderr, "       conv -formats")
		fmt.Fprintln(os.Stderr, "\nQuote patterns so conv expands them, which also enables ** for any depth:")
		fmt.Fprintln(os.Stderr, "  conv -to webp 'photos/**/*.png'")
		fmt.Fprintln(os.Stderr)
		flag.PrintDefaults()
	}
	flag.Parse()

	reg := convert.Default()
	if *list {
		printFormats(reg)
		return
	}

	// Ctrl-C stops the external tools instead of leaving them running.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if *ui || (flag.NFlag() == 0 && flag.NArg() == 0 && isTerminal(os.Stdin) && isTerminal(os.Stdout)) {
		res, err := tui.Run(ctx, reg, tui.Config{
			Inputs: flag.Args(), To: *to, Recursive: *recursive, OutDir: *outDir,
			Workers: *workers, Overwrite: *force, FailFast: *failFast,
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "conv:", err)
			os.Exit(1)
		}
		if res.Failed {
			os.Exit(1)
		}
		return
	}

	if *to != "" {
		if flag.NArg() == 0 {
			flag.Usage()
			os.Exit(2)
		}
		spec := batch.Spec{Inputs: flag.Args(), To: *to, Recursive: *recursive, OutDir: *outDir}
		opts := batch.Options{Workers: *workers, Overwrite: *force, FailFast: *failFast}
		os.Exit(runBatch(ctx, reg, spec, opts, *dryRun))
	}

	if flag.NArg() != 2 {
		flag.Usage()
		os.Exit(2)
	}
	err := reg.Convert(ctx, flag.Arg(0), flag.Arg(1), convert.Options{Overwrite: *force})
	if err != nil {
		fmt.Fprintln(os.Stderr, "conv:", err)
		hint(err)
		os.Exit(1)
	}
}

// runBatch plans and runs a batch, printing one line per file, and returns
// the exit code: 1 if anything failed or was cancelled.
func runBatch(ctx context.Context, reg *convert.Registry, spec batch.Spec, opts batch.Options, dryRun bool) int {
	jobs, skips, err := batch.Plan(spec, reg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "conv:", err)
		return 1
	}
	if dryRun {
		for _, j := range jobs {
			fmt.Printf("%s -> %s\n", j.In, j.Out)
		}
		for _, s := range skips {
			fmt.Printf("skip  %s: %s\n", s.Path, s.Reason)
		}
		fmt.Printf("%d to convert, %d skipped\n", len(jobs), len(skips))
		return 0
	}
	if len(skips) > 0 {
		fmt.Printf("skipping %d file(s) that are already .%s or can't be converted (see -n)\n",
			len(skips), strings.TrimPrefix(spec.To, "."))
	}
	if len(jobs) == 0 {
		fmt.Println("nothing to convert")
		return 0
	}

	start := time.Now()
	var last batch.Progress
	notStarted, existed := 0, 0
	for e := range batch.Run(ctx, reg, jobs, opts) {
		last = e.Progress
		n := fmt.Sprintf("[%d/%d]", e.Progress.Finished(), e.Progress.Total)
		switch e.Kind {
		case batch.Done:
			fmt.Printf("%-9s ok    %s -> %s (%s)\n", n, e.Job.In, e.Job.Out, e.Elapsed.Round(time.Millisecond))
		case batch.Failed:
			fmt.Printf("%-9s FAIL  %s: %s\n", n, e.Job.In, indent(e.Err.Error()))
		case batch.Skipped:
			if errors.Is(e.Err, convert.ErrExists) {
				existed++
				fmt.Printf("%-9s skip  %s: %s exists\n", n, e.Job.In, e.Job.Out)
			} else {
				notStarted++ // cancelled or stopped: summarised below
			}
		}
	}

	fmt.Printf("\n%d converted, %d failed, %d skipped in %s\n",
		last.Done, last.Failed, last.Skipped, time.Since(start).Round(time.Millisecond))
	if existed > 0 {
		fmt.Println("use -f to overwrite outputs that already exist")
	}
	if notStarted > 0 {
		why := "cancelled"
		if ctx.Err() == nil {
			why = "stopped after a failure"
		}
		fmt.Printf("%s: %d file(s) not started\n", why, notStarted)
	}
	if last.Failed > 0 || notStarted > 0 {
		return 1
	}
	return 0
}

// indent keeps a tool's multi-line stderr readable under its file's line.
func indent(s string) string {
	return strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n      ")
}

func hint(err error) {
	switch {
	case errors.Is(err, convert.ErrExists):
		fmt.Fprintln(os.Stderr, "conv: use -f to overwrite it")
	case errors.Is(err, convert.ErrUnsupported):
		fmt.Fprintln(os.Stderr, "conv: run `conv -formats` to see what is supported")
	}
}

func printFormats(reg *convert.Registry) {
	for _, f := range reg.Formats() {
		fmt.Printf("%s\n  from: %s\n  to:   %s\n", f.Name, strings.Join(f.In, " "), strings.Join(f.Out, " "))
	}
}

// isTerminal reports whether f is an interactive terminal rather than a
// pipe or file, so a bare `conv` in a script still prints usage.
func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
