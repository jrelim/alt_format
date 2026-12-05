// Command conv converts a file to another format, inferred from the
// extensions: `conv photo.heic photo.jpg`.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"conv/convert"
)

func main() {
	force := flag.Bool("f", false, "overwrite the output file if it exists")
	list := flag.Bool("formats", false, "list supported formats and exit")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: conv [-f] <input> <output>")
		fmt.Fprintln(os.Stderr, "       conv -formats")
		flag.PrintDefaults()
	}
	flag.Parse()

	reg := convert.Default()
	if *list {
		printFormats(reg)
		return
	}
	if flag.NArg() != 2 {
		flag.Usage()
		os.Exit(2)
	}
	in, out := flag.Arg(0), flag.Arg(1)

	// Ctrl-C stops the external tool instead of leaving it running.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	err := reg.Convert(ctx, in, out, convert.Options{Overwrite: *force})
	if err != nil {
		fmt.Fprintln(os.Stderr, "conv:", err)
		switch {
		case errors.Is(err, convert.ErrExists):
			fmt.Fprintln(os.Stderr, "conv: use -f to overwrite it")
		case errors.Is(err, convert.ErrUnsupported):
			fmt.Fprintln(os.Stderr, "conv: run `conv -formats` to see what is supported")
		}
		os.Exit(1)
	}
}

func printFormats(reg *convert.Registry) {
	for _, f := range reg.Formats() {
		fmt.Printf("%s\n  from: %s\n  to:   %s\n", f.Name, strings.Join(f.In, " "), strings.Join(f.Out, " "))
	}
}
