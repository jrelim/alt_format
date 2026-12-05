Super basic wrapper for file conversion because using browser-based solutions are cumbersome and my nees are often too simple for the capabilities of the larger files. Just gimme the thing I want ASAP.

## Usage

```
conv [-f] <input> <output>   # formats come from the file extensions
conv -formats                # list what converts to what
```

`-f` overwrites an existing output file. Output folders are created as needed.

### Many files at once

```
conv -to webp photos/                 # every convertible file in a folder
conv -to webp -r photos/              # ...and its subfolders
conv -to png 'shots/*.heic' a.jpg     # patterns and files, mixed
conv -to mp3 'music/**/*.flac'        # ** matches any depth
conv -to pdf -o out/ docs/            # write to out/, keeping subfolders
conv -to webp -n photos/              # dry run: show the plan, convert nothing
```

Files are converted in parallel, one per CPU by default (`-j 4` to change it). One failure doesn't stop the rest unless you pass `-fail-fast`; the exit code is 1 if anything failed. Existing outputs are skipped unless you pass `-f`, and Ctrl-C stops everything without leaving half-written files. Files already in the target format, files that can't be converted, and hidden files are skipped. If two inputs would produce the same output (`a.png` and `a.jpg` both becoming `a.webp`), nothing runs; narrow the inputs with a pattern. Quote patterns so `conv` expands them itself. Flags go before the inputs.

### Interactive interface

Run `conv` with no arguments in a terminal to open the interface. It walks through five steps:

1. **Inputs**: browse folders, mark files or folders with space (`a` marks every file in the folder), add a pattern such as `photos/**/*.png` with `p`, and toggle subfolders with `r`. Press tab to continue.
2. **Format**: pick a target from the formats your files can actually become, with how many of them can. Type to filter. Tab switches to the options: output folder, workers, overwrite and stop on failure.
3. **Preview**: the dry run, showing every input, where its output goes, and what will be skipped and why. Nothing is written until you press enter.
4. **Convert**: a progress bar, a spinner for each file being converted, and a log of finished files. `q` stops the run cleanly.
5. **Done**: totals and each failure with its error. `r` retries the failed files, `o` re-runs files whose output already existed with overwrite on, `n` starts a new batch.

`conv -ui [flags] [inputs...]` opens it with the inputs and flags filled in, e.g. `conv -ui -to webp -r photos/`.

## Supported conversions

| Kind | Reads | Writes | Needs |
| --- | --- | --- | --- |
| Images | png jpg webp gif bmp tiff ico heic avif svg | the same (not svg), plus pdf | ImageMagick (`magick` or `convert`) |
| Audio / video | mp4 mkv webm mov avi m4v, mp3 flac wav ogg m4a aac opus, gif | the same, plus gif from video | ffmpeg |
| Documents | md txt html docx odt rtf epub tex rst org | the same | pandoc |
| Office | docx doc odt rtf pptx ppt odp xlsx xls ods csv | pdf; csv from spreadsheets; xlsx/xls/ods from csv | LibreOffice |
| Markup to PDF | md txt html epub tex rst org | pdf (pandoc, then LibreOffice; no LaTeX needed) | pandoc + LibreOffice |
| Data | json yaml toml, csv | json yaml toml (csv to json or yaml) | nothing |

HEIC and AVIF output only work if your ImageMagick was built with an encoder for them; `conv` reports an error rather than writing a bad file.

## Development

```
go test -short ./...   # quick: skips the slow ffmpeg and LibreOffice tests
go test ./...          # everything; tests for tools you don't have are skipped
```

The conversion logic lives in the `convert` package, so other front ends (batch mode, a TUI) can call `convert.Default().Convert(ctx, in, out, opts)` directly. It is safe to call from many goroutines at once.

The `batch` package builds on it: `batch.Plan` expands files, folders and patterns into jobs, and `batch.Run` converts them on a worker pool and returns a channel of events (started, done, failed, skipped, each with progress counts) for a front end to print or render.

The `tui` package is the interactive interface, built on [Bubbletea v2](https://github.com/charmbracelet/bubbletea), Bubbles and Lip Gloss. It calls `batch.Files` to work out which formats a selection can become, `batch.Plan` for the preview, and reads `batch.Run`'s event channel to draw progress.
