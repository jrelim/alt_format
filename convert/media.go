package convert

import (
	"context"
	"strings"
)

var (
	rasterImages = newSet("png", "jpg", "webp", "gif", "bmp", "tiff", "ico", "heic", "avif")
	videoFormats = newSet("mp4", "mkv", "webm", "mov", "avi", "m4v")
	audioFormats = newSet("mp3", "flac", "wav", "ogg", "m4a", "aac", "opus")
)

// ImageMagick converts between still image formats, reads SVG and writes
// PDF. It uses `magick` (v7) or falls back to `convert` (v6).
type ImageMagick struct{}

var (
	magickIn  = union(rasterImages, newSet("svg"))
	magickOut = union(rasterImages, newSet("pdf"))
)

func (ImageMagick) Name() string { return "imagemagick" }

func (ImageMagick) Supports(in, out string) bool {
	return magickIn[in] && magickOut[out] && in != out
}

func (ImageMagick) Formats() ([]string, []string) { return magickIn.sorted(), magickOut.sorted() }

func (ImageMagick) Convert(ctx context.Context, in, out string) error {
	tool, err := lookTool("magick", "convert")
	if err != nil {
		return err
	}
	// Spell out both formats (PNG:file). Without the prefix ImageMagick
	// quietly writes the input format under the new name when it has no
	// encoder for the target, e.g. JPEG bytes in a file called .heic. It
	// also stops a ':' in a file name being read as a format.
	src := strings.ToUpper(Ext(in)) + ":" + in
	if Ext(in) == "gif" && !multiFrame[Ext(out)] {
		src += "[0]" // single-frame targets get the first frame
	}
	args := []string{src}
	if Ext(out) == "ico" {
		// ICO tops out at 256x256; shrink larger images to fit.
		args = append(args, "-resize", "256x256>")
	}
	args = append(args, strings.ToUpper(Ext(out))+":"+out)
	return run(ctx, tool, args...)
}

// multiFrame formats keep every frame of an animated GIF.
var multiFrame = newSet("gif", "webp", "pdf", "tiff")

// FFmpeg converts between audio and video formats, extracts audio from video
// and turns video (or GIFs) into GIFs and videos.
type FFmpeg struct{}

var (
	ffmpegIn  = union(videoFormats, audioFormats, newSet("gif"))
	ffmpegOut = union(videoFormats, audioFormats, newSet("gif"))
)

func (FFmpeg) Name() string { return "ffmpeg" }

func (FFmpeg) Supports(in, out string) bool {
	if !ffmpegIn[in] || !ffmpegOut[out] || in == out {
		return false
	}
	// Audio has no picture to put in a video or GIF.
	if audioFormats[in] && !audioFormats[out] {
		return false
	}
	// A GIF has no sound, so it can only become a video.
	if in == "gif" && !videoFormats[out] {
		return false
	}
	return true
}

func (FFmpeg) Formats() ([]string, []string) { return ffmpegIn.sorted(), ffmpegOut.sorted() }

func (FFmpeg) Convert(ctx context.Context, in, out string) error {
	tool, err := lookTool("ffmpeg")
	if err != nil {
		return err
	}
	// -y is safe: Registry.Convert has already checked for an existing file.
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y", "-i", in}
	switch o := Ext(out); {
	case audioFormats[o]:
		args = append(args, "-vn")
	case o == "gif":
		// Build a palette from the clip for a much better-looking GIF.
		args = append(args, "-vf", "fps=12,scale=480:-1:flags=lanczos,split[a][b];[a]palettegen[p];[b][p]paletteuse")
	case Ext(in) == "gif":
		// Most players need yuv420p and even dimensions.
		args = append(args, "-pix_fmt", "yuv420p", "-vf", "scale=trunc(iw/2)*2:trunc(ih/2)*2")
	}
	return run(ctx, tool, append(args, out)...)
}
