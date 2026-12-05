package convert

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// pandoc format names for each extension.
var (
	pandocReaders = map[string]string{
		"md": "markdown", "txt": "markdown", "html": "html", "docx": "docx",
		"odt": "odt", "rtf": "rtf", "epub": "epub", "tex": "latex",
		"rst": "rst", "org": "org",
	}
	pandocWriters = map[string]string{
		"md": "markdown", "txt": "plain", "html": "html", "docx": "docx",
		"odt": "odt", "rtf": "rtf", "epub": "epub", "tex": "latex",
		"rst": "rst", "org": "org",
	}
)

// Pandoc converts between markup and word-processor formats.
type Pandoc struct{}

func (Pandoc) Name() string { return "pandoc" }

func (Pandoc) Supports(in, out string) bool {
	_, r := pandocReaders[in]
	_, w := pandocWriters[out]
	return r && w && in != out
}

func (Pandoc) Formats() ([]string, []string) { return keys(pandocReaders), keys(pandocWriters) }

func (Pandoc) Convert(ctx context.Context, in, out string) error {
	tool, err := lookTool("pandoc")
	if err != nil {
		return err
	}
	args := []string{
		"-f", pandocReaders[Ext(in)],
		"-t", pandocWriters[Ext(out)],
		"-o", out, in,
	}
	switch Ext(out) {
	case "html", "rtf", "tex":
		args = append(args, "--standalone") // a whole document, not a fragment
	}
	return run(ctx, tool, args...)
}

// Office uses LibreOffice in headless mode for office documents:
// documents, presentations and spreadsheets to PDF, spreadsheets to CSV and
// CSV to spreadsheets.
type Office struct{}

var (
	officeDocs   = newSet("docx", "doc", "odt", "rtf", "pptx", "ppt", "odp")
	officeSheets = newSet("xlsx", "xls", "ods")
	officeIn     = union(officeDocs, officeSheets, newSet("csv"))
	officeOut    = union(newSet("pdf", "csv"), officeSheets)
)

func (Office) Name() string { return "libreoffice" }

func (Office) Supports(in, out string) bool {
	switch {
	case out == "pdf":
		return officeDocs[in] || officeSheets[in] || in == "csv"
	case out == "csv":
		return officeSheets[in]
	case officeSheets[out]:
		return (in == "csv" || officeSheets[in]) && in != out
	}
	return false
}

func (Office) Formats() ([]string, []string) { return officeIn.sorted(), officeOut.sorted() }

func (Office) Convert(ctx context.Context, in, out string) error {
	return sofficeConvert(ctx, in, out)
}

// sofficeConvert runs one headless LibreOffice conversion. Each call gets
// its own profile and output directory so several can run at once.
func sofficeConvert(ctx context.Context, in, out string) error {
	tool, err := lookTool("soffice", "libreoffice")
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "conv-soffice-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	absWork, err := filepath.Abs(work)
	if err != nil {
		return err
	}
	profile := (&url.URL{Scheme: "file", Path: filepath.ToSlash(filepath.Join(absWork, "profile"))}).String()
	outDir := filepath.Join(work, "out")
	target := Ext(out)
	args := []string{
		"-env:UserInstallation=" + profile,
		"--headless", "--norestore", "--nolockcheck",
		"--convert-to", target,
		"--outdir", outDir, in,
	}
	if err := run(ctx, tool, args...); err != nil {
		return err
	}
	// LibreOffice names the result after the input; find it and move it.
	base := strings.TrimSuffix(filepath.Base(in), filepath.Ext(in))
	produced := filepath.Join(outDir, base+"."+target)
	if _, err := os.Stat(produced); err != nil {
		return fmt.Errorf("libreoffice produced no output for %s", in)
	}
	return moveFile(produced, out)
}

// DocToPDF makes PDFs from markup formats without needing LaTeX: pandoc
// writes a .docx, then LibreOffice prints it to PDF.
type DocToPDF struct{}

func (DocToPDF) Name() string { return "pandoc+libreoffice" }

func (DocToPDF) Supports(in, out string) bool {
	_, r := pandocReaders[in]
	return r && out == "pdf" && !officeDocs[in]
}

func (DocToPDF) Formats() ([]string, []string) {
	var in []string
	for _, k := range keys(pandocReaders) {
		if !officeDocs[k] {
			in = append(in, k)
		}
	}
	return in, []string{"pdf"}
}

func (DocToPDF) Convert(ctx context.Context, in, out string) error {
	work, err := os.MkdirTemp("", "conv-docpdf-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	base := strings.TrimSuffix(filepath.Base(in), filepath.Ext(in))
	mid := filepath.Join(work, base+".docx")
	if err := (Pandoc{}).Convert(ctx, in, mid); err != nil {
		return err
	}
	return sofficeConvert(ctx, mid, out)
}

// moveFile renames src to dst, copying when they are on different devices.
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o644)
}

func keys(m map[string]string) []string {
	s := set{}
	for k := range m {
		s[k] = true
	}
	return s.sorted()
}
