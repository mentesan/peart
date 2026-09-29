// SPDX-License-Identifier: AGPL-3.0-only

package evidence

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"unicode/utf8"

	"golang.org/x/image/webp"
)

// Kind mirrors the evidence.kind column's allowed values.
type Kind string

const (
	// KindImage is an ingested PNG, JPEG or WebP image, always reencoded before storage.
	KindImage Kind = "image"
	// KindVideo is an ingested MP4 or WebM video. See ErrVideoNotSupported.
	KindVideo Kind = "video"
	// KindText is plain text evidence: a terminal transcript, a request/response dump, notes.
	KindText Kind = "text"
)

// pngMagic, jpegMagic and webmMagic are the fixed byte sequences docs/security.md section 5 step 2
// requires classifying by, instead of the client's Content-Type or the uploaded filename's
// extension, neither of which is consulted anywhere in this file.
var (
	pngMagic  = []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
	jpegMagic = []byte{0xFF, 0xD8, 0xFF}
	webmMagic = []byte{0x1A, 0x45, 0xDF, 0xA3}
)

// Limits bounds what Ingest accepts. Both fields are mandatory in practice: MaxBytes alone still
// lets a small, densely compressed file decode into an enormous bitmap in memory, and MaxPixels
// alone still lets an arbitrarily large non-image payload through.
type Limits struct {
	// MaxBytes is the largest upload, in bytes, Ingest accepts. Checked before the body is read in
	// full, docs/security.md section 5 step 1.
	MaxBytes int64
	// MaxPixels is the largest width*height an image may declare in its header, checked before the
	// image is decoded in full, docs/security.md section 5 step 4, to refuse a decompression bomb.
	MaxPixels int64
}

// DefaultLimits is a conservative operator default: 100 MiB is comfortably above any realistic
// screenshot, terminal capture or short screen recording, and 40 megapixels is far beyond any real
// screenshot or camera photo while still small enough that decoding it fully costs low hundreds of
// megabytes, not gigabytes. An installation can pass a stricter Limits; nothing in this package
// reads these values from configuration itself.
var DefaultLimits = Limits{
	MaxBytes:  100 << 20,
	MaxPixels: 40_000_000,
}

// ErrTooLarge is returned when the upload exceeds Limits.MaxBytes, either by its declared size or
// by actually reading more bytes than that.
var ErrTooLarge = errors.New("evidence: file exceeds the configured size limit")

// ErrUnsupportedType is returned when the upload's magic bytes do not match any allowlisted type.
var ErrUnsupportedType = errors.New("evidence: file type is not in the allowlist")

// ErrDimensionsTooLarge is returned when an image's header declares more pixels than
// Limits.MaxPixels, before Ingest ever decodes the full image.
var ErrDimensionsTooLarge = errors.New("evidence: image dimensions exceed the configured pixel limit")

// ErrVideoNotSupported is returned for an otherwise allowlisted MP4 or WebM upload. Every other
// type this package accepts loses embedded metadata as a direct, verifiable side effect: image
// through the mandatory reencode, text by having no container structure to carry metadata in the
// first place. Video has neither: there is no reencode step implemented yet, and without one this
// package cannot back the same metadata removal guarantee docs/security.md section 5 step 6
// requires. Accepting the file type without that guarantee would be a false claim, not a smaller
// one, so Ingest refuses it outright until a video reencode strategy is decided.
var ErrVideoNotSupported = errors.New("evidence: video ingestion is not implemented yet")

// Result is what a successful Ingest produces. Data is the exact bytes to encrypt
// (crypto.EncryptFile) and store; everything else is what the caller persists alongside it.
// Encryption, hashing for the retention record and disk storage are the caller's job (docs/security.md
// section 5 steps 8 through 10), not this package's -- this function only ever returns bytes, it
// never writes to disk itself.
type Result struct {
	Kind Kind
	// MIME is derived from the magic bytes Ingest actually found, never from the client. For an
	// image this is the format Data is encoded in, which is not necessarily the format the upload
	// arrived in: a WebP upload leaves this "image/png".
	MIME string
	Data []byte
}

// Ingest runs the mandatory pipeline from docs/security.md section 5, steps 1 through 6: the size
// limit is applied before the body is read in full, the type comes only from magic bytes, the type
// is checked against the allowlist, an image's dimensions are read from its header and checked
// before the full decode, an image is unconditionally reencoded, and metadata removal follows from
// that reencode. Steps 7 through 10 -- the random storage name, the hash and size record,
// encryption and the actual write to disk -- are the caller's responsibility once this function
// returns Data, because none of them are decisions this package has enough context to make: the
// storage name has to come from the same identifier scheme the caller assigns the evidence row
// (domain.IDGenerator), and encryption needs the engagement's own identity (internal/crypto).
//
// declaredSize is the size the client claimed, e.g. a request's Content-Length; it is checked
// first, so an oversized upload is refused without Ingest reading a single byte of src. src is
// separately bounded to limits.MaxBytes+1 while being read, so a client that lies about
// declaredSize, or never supplies one, still cannot force more than that many bytes into memory.
func Ingest(src io.Reader, declaredSize int64, limits Limits) (*Result, error) {
	if declaredSize > limits.MaxBytes {
		return nil, fmt.Errorf("%w: declared size %d exceeds %d bytes", ErrTooLarge, declaredSize, limits.MaxBytes)
	}

	data, err := io.ReadAll(io.LimitReader(src, limits.MaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("evidence: read upload: %w", err)
	}
	if int64(len(data)) > limits.MaxBytes {
		return nil, fmt.Errorf("%w: exceeds %d bytes", ErrTooLarge, limits.MaxBytes)
	}

	switch {
	case bytes.HasPrefix(data, pngMagic):
		return ingestImage(data, "image/png", limits)
	case bytes.HasPrefix(data, jpegMagic):
		return ingestImage(data, "image/jpeg", limits)
	case isWebP(data):
		return ingestImage(data, "image/webp", limits)
	case isMP4(data), bytes.HasPrefix(data, webmMagic):
		return nil, ErrVideoNotSupported
	case isPlainText(data):
		return &Result{Kind: KindText, MIME: "text/plain", Data: data}, nil
	default:
		return nil, ErrUnsupportedType
	}
}

// ingestImage implements docs/security.md section 5 steps 4 and 5 for one image, already
// classified as sourceMIME by its magic bytes. It reads only the header first, to refuse an
// oversized canvas before the decompression a full Decode would perform, then decodes and
// immediately reencodes: the reencode is what destroys any payload appended past the image's own
// end marker, any polyglot structure and any embedded metadata, because none of those things are
// part of what the decoder reads into an image.Image in the first place, so none of them can
// possibly survive being written back out by the encoder.
func ingestImage(data []byte, sourceMIME string, limits Limits) (*Result, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("evidence: read image header: %w", err)
	}
	if pixels := int64(cfg.Width) * int64(cfg.Height); pixels > limits.MaxPixels {
		return nil, fmt.Errorf("%w: %dx%d = %d pixels exceeds %d", ErrDimensionsTooLarge, cfg.Width, cfg.Height, pixels, limits.MaxPixels)
	}

	var img image.Image
	switch sourceMIME {
	case "image/png":
		img, err = png.Decode(bytes.NewReader(data))
	case "image/jpeg":
		img, err = jpeg.Decode(bytes.NewReader(data))
	case "image/webp":
		img, err = webp.Decode(bytes.NewReader(data))
	default:
		return nil, ErrUnsupportedType
	}
	if err != nil {
		return nil, fmt.Errorf("evidence: decode image: %w", err)
	}

	// PNG and JPEG round trip to their own format, so a screenshot does not silently balloon or
	// lose quality on every reencode. WebP has no maintained pure-Go encoder (see go.mod's
	// golang.org/x/image comment), so it reencodes to PNG, lossless, instead.
	outMIME := sourceMIME
	var buf bytes.Buffer
	switch sourceMIME {
	case "image/jpeg":
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90})
	default:
		outMIME = "image/png"
		err = png.Encode(&buf, img)
	}
	if err != nil {
		return nil, fmt.Errorf("evidence: reencode image: %w", err)
	}

	return &Result{Kind: KindImage, MIME: outMIME, Data: buf.Bytes()}, nil
}

func isWebP(data []byte) bool {
	return len(data) >= 12 && bytes.Equal(data[0:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP"))
}

// isMP4 checks for the "ftyp" box every ISO base media file (MP4 and its variants) opens with,
// immediately after the box's own 4-byte size field.
func isMP4(data []byte) bool {
	return len(data) >= 8 && bytes.Equal(data[4:8], []byte("ftyp"))
}

// isPlainText accepts data with no binary type signature above as text/plain if it is valid UTF-8
// containing no control bytes other than tab, newline and carriage return. There is no magic byte
// signature for plain text; this is the same "not obviously binary" heuristic browsers and editors
// use, applied narrowly enough to still refuse anything that merely happens to decode as UTF-8.
func isPlainText(data []byte) bool {
	if len(data) == 0 || !utf8.Valid(data) {
		return false
	}
	for _, r := range string(data) {
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' {
			return false
		}
	}
	return true
}
