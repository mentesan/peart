// SPDX-License-Identifier: AGPL-3.0-only

package evidence

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"strings"
	"testing"
)

func testLimits() Limits {
	return Limits{MaxBytes: 10 << 20, MaxPixels: 4_000_000}
}

func samplePNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode sample png: %v", err)
	}
	return buf.Bytes()
}

func TestIngestAcceptsPNGAndReencodesToPNG(t *testing.T) {
	data := samplePNG(t, 20, 15)

	result, err := Ingest(bytes.NewReader(data), int64(len(data)), testLimits())
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	if result.Kind != KindImage {
		t.Fatalf("kind = %q, want %q", result.Kind, KindImage)
	}
	if result.MIME != "image/png" {
		t.Fatalf("mime = %q, want image/png", result.MIME)
	}
	decoded, err := png.Decode(bytes.NewReader(result.Data))
	if err != nil {
		t.Fatalf("decode result: %v", err)
	}
	if b := decoded.Bounds(); b.Dx() != 20 || b.Dy() != 15 {
		t.Fatalf("decoded bounds = %v, want 20x15", b)
	}
}

func TestIngestAcceptsJPEGAndReencodesToJPEG(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 20, 15))
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatalf("encode sample jpeg: %v", err)
	}

	result, err := Ingest(bytes.NewReader(buf.Bytes()), int64(buf.Len()), testLimits())
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	if result.MIME != "image/jpeg" {
		t.Fatalf("mime = %q, want image/jpeg", result.MIME)
	}
	if _, err := jpeg.Decode(bytes.NewReader(result.Data)); err != nil {
		t.Fatalf("decode result: %v", err)
	}
}

// TestIngestAcceptsWebPAndReencodesToPNG uses a real lossless WebP fixture (testdata/sample.webp,
// generated with cwebp -lossless from a 20x15 RGB source) rather than a hand-built one: WebP's
// VP8L bitstream is not something worth hand assembling for a test when a real encoder already
// exists to produce a minimal, valid file.
func TestIngestAcceptsWebPAndReencodesToPNG(t *testing.T) {
	data, err := os.ReadFile("testdata/sample.webp")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	result, err := Ingest(bytes.NewReader(data), int64(len(data)), testLimits())
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	if result.Kind != KindImage {
		t.Fatalf("kind = %q, want %q", result.Kind, KindImage)
	}
	if result.MIME != "image/png" {
		t.Fatalf("mime = %q, want image/png: WebP has no pure-Go encoder, so it must fall back to PNG", result.MIME)
	}
	decoded, err := png.Decode(bytes.NewReader(result.Data))
	if err != nil {
		t.Fatalf("decode result as png: %v", err)
	}
	if b := decoded.Bounds(); b.Dx() != 20 || b.Dy() != 15 {
		t.Fatalf("decoded bounds = %v, want 20x15", b)
	}
}

func TestIngestAcceptsPlainText(t *testing.T) {
	const content = "$ curl -i https://target.example/api/v1/status\nHTTP/1.1 200 OK\n"

	result, err := Ingest(strings.NewReader(content), int64(len(content)), testLimits())
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	if result.Kind != KindText {
		t.Fatalf("kind = %q, want %q", result.Kind, KindText)
	}
	if string(result.Data) != content {
		t.Fatalf("data = %q, want %q", result.Data, content)
	}
}

func TestIngestRejectsUnsupportedType(t *testing.T) {
	// A Zip local file header: compressed archives are explicitly out of the v1 allowlist.
	data := []byte{0x50, 0x4B, 0x03, 0x04, 0, 0, 0, 0}

	if _, err := Ingest(bytes.NewReader(data), int64(len(data)), testLimits()); err == nil {
		t.Fatal("Ingest accepted a zip file, want a refusal")
	}
}

func TestIngestRejectsVideoAsNotYetSupported(t *testing.T) {
	mp4 := []byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'}

	_, err := Ingest(bytes.NewReader(mp4), int64(len(mp4)), testLimits())
	if err == nil {
		t.Fatal("Ingest accepted an MP4 upload, want a refusal until video ingestion exists")
	}
	// Which error it is, and not only that there is one. docs/security.md section 5 step 3 names
	// ErrVideoNotSupported as the mechanism, which is what tells an upload that video is recognised
	// and deferred rather than unknown; a regression letting the MP4 fall through to the default
	// case would refuse it too, with ErrUnsupportedType, and that policy sentence would be false
	// with the assertion above still green.
	if !errors.Is(err, ErrVideoNotSupported) {
		t.Errorf("Ingest refused the MP4 with %v, want ErrVideoNotSupported", err)
	}
}

func TestIngestRejectsDeclaredSizeOverLimit(t *testing.T) {
	limits := Limits{MaxBytes: 10, MaxPixels: 1_000_000}

	if _, err := Ingest(bytes.NewReader(nil), 1000, limits); err == nil {
		t.Fatal("Ingest accepted a declared size over the limit, want a refusal before reading the body")
	}
}

// countingReader panics if Read is called after more than max bytes have been requested in total,
// standing in for "the body was read past the size limit": if Ingest ever reads unbounded, past
// declaredSize being absent or wrong, this test fails loudly instead of just running slowly.
type countingReader struct {
	r        io.Reader
	max      int64
	consumed int64
	t        *testing.T
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.consumed += int64(n)
	if c.consumed > c.max {
		c.t.Fatalf("read %d bytes, more than the %d byte limit allows even accounting for the +1 overread check", c.consumed, c.max)
	}
	return n, err
}

func TestIngestNeverReadsMoreThanMaxBytesPlusOne(t *testing.T) {
	limits := Limits{MaxBytes: 1024, MaxPixels: 1_000_000}
	huge := bytes.Repeat([]byte("A"), 10*1024*1024)
	cr := &countingReader{r: bytes.NewReader(huge), max: limits.MaxBytes + 1, t: t}

	// declaredSize 0 simulates a client that never sent Content-Length: the only thing standing
	// between Ingest and reading the whole 10 MiB body is the io.LimitReader inside Ingest itself.
	if _, err := Ingest(cr, 0, limits); err == nil {
		t.Fatal("Ingest accepted a body far larger than the limit with no declared size, want a refusal")
	}
}

// TestIngestReencodePNGStripsPayloadAfterEndMarker is the property task 3.4 explicitly asks for: an
// image carrying arbitrary bytes appended after its own end marker -- a classic polyglot or
// embedded-payload trick, since ordinary viewers and most naive "is this an image" checks ignore
// trailing bytes -- must not survive Ingest's mandatory reencode. The IEND chunk is PNG's real end
// marker; anything after it is not part of any chunk the decoder reads, so the encoder that
// produces Data has no way to reproduce it.
func TestIngestReencodePNGStripsPayloadAfterEndMarker(t *testing.T) {
	clean := samplePNG(t, 20, 15)
	const payload = "MZ\x90\x00-this-is-not-a-png-its-a-smuggled-payload-appended-after-IEND"

	tampered := append(append([]byte(nil), clean...), []byte(payload)...)
	if !bytes.Contains(tampered, []byte(payload)) {
		t.Fatal("test fixture assumption broken: payload not present in the input")
	}

	result, err := Ingest(bytes.NewReader(tampered), int64(len(tampered)), testLimits())
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	if bytes.Contains(result.Data, []byte(payload)) {
		t.Fatal("reencoded output still contains the payload appended after IEND, reencode did not strip it")
	}
	// The clean version should decode to the same pixels the appended-payload version does,
	// confirming the difference in output is specifically the missing trailing payload, not some
	// unrelated encoding nondeterminism between two separate Ingest calls.
	cleanResult, err := Ingest(bytes.NewReader(clean), int64(len(clean)), testLimits())
	if err != nil {
		t.Fatalf("ingest clean: %v", err)
	}
	if !bytes.Equal(result.Data, cleanResult.Data) {
		t.Fatal("reencoding the payload-appended file produced different bytes than reencoding the clean file")
	}
}

// TestIngestRejectsAbsurdImageDimensionsBeforeDecoding is task 3.4's other required property: a
// PNG whose header declares a huge canvas must be refused before Ingest ever performs the full
// decode a decompression bomb relies on. The fixture below is a hand built, correctly CRC'd PNG
// signature and IHDR chunk declaring a 60000x60000 image (3.6 billion pixels, ~14GB once decoded
// as RGBA) with no IDAT or IEND chunk at all: if Ingest's dimension check runs before the full
// decode, as required, image.DecodeConfig only ever needs to read the IHDR chunk to see this and
// refuse, so the file does not need to be a complete, decodable PNG for this test to be valid.
func TestIngestRejectsAbsurdImageDimensionsBeforeDecoding(t *testing.T) {
	data := bombPNGHeader(t, 60000, 60000)

	_, err := Ingest(bytes.NewReader(data), int64(len(data)), testLimits())
	if err == nil {
		t.Fatal("Ingest accepted a PNG declaring 60000x60000 dimensions, want a refusal")
	}
	// The fixture has no IDAT or IEND chunk, so a full png.Decode would also fail on it, for an
	// entirely different reason (a truncated file) that says nothing about the dimension check
	// this test exists to prove. Requiring the specific sentinel is what makes this test fail if
	// the dimension check is ever removed and Ingest starts relying on the decoder to reject this
	// fixture instead -- which it would, but too late, after already being asked to decode a
	// 60000x60000 canvas.
	if !errors.Is(err, ErrDimensionsTooLarge) {
		t.Fatalf("Ingest failed with %v, want an error wrapping ErrDimensionsTooLarge specifically", err)
	}
}

func bombPNGHeader(t *testing.T, width, height uint32) []byte {
	t.Helper()
	var ihdrData bytes.Buffer
	_ = binary.Write(&ihdrData, binary.BigEndian, width)
	_ = binary.Write(&ihdrData, binary.BigEndian, height)
	ihdrData.Write([]byte{8, 6, 0, 0, 0}) // bit depth 8, color type 6 (RGBA), no interlace

	var chunk bytes.Buffer
	// G115 false positive: ihdrData is this test's own ~13-byte IHDR chunk, built two lines above,
	// nowhere near uint32's range. G104 false positive: hash.Hash.Write's own documented contract
	// is to never return an error -- crc32.NewIEEE() satisfies hash.Hash, so both Write calls below
	// cannot fail by construction, not merely by absence of a test case that would trigger one.
	_ = binary.Write(&chunk, binary.BigEndian, uint32(ihdrData.Len())) //nolint:gosec
	chunk.WriteString("IHDR")
	chunk.Write(ihdrData.Bytes())
	crc := crc32.NewIEEE()
	crc.Write([]byte("IHDR"))   //nolint:gosec
	crc.Write(ihdrData.Bytes()) //nolint:gosec
	_ = binary.Write(&chunk, binary.BigEndian, crc.Sum32())

	var out bytes.Buffer
	out.Write(pngMagic)
	out.Write(chunk.Bytes())
	return out.Bytes()
}
