// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/store"
)

// SeedEvidence attaches one freshly synthesized PNG to findingID and returns the stored row.
//
// Server-side on purpose. The browser suite's own way of producing evidence is pasteScreenshotExpr,
// which drives a real ClipboardEvent against a mounted paste zone -- the right shape when the upload
// path itself is what is under test, and the wrong one when a test needs two findings that already
// differ before the browser opens, since pasting into the second means having navigated to it, which
// is exactly the navigation such a test is trying not to perform.
//
// The engagement comes from the finding rather than from the caller: store.CreateEvidence checks the
// pair anyway (requireFindingInEngagement), so a caller-supplied engagement could only ever agree or
// produce a confusing failure here instead of at the call site.
//
// width and height are the image's own, and callers that care about telling two items apart should
// vary them: the ingest pipeline reencodes every image, so two PNGs of the same size are byte
// identical and only their ids distinguish them.
func (a *App) SeedEvidence(t *testing.T, findingID, filename string, width, height int) store.Evidence {
	t.Helper()
	ctx := context.Background()
	finding, err := a.Store.GetFinding(ctx, a.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("webtest: seed evidence: get finding %s: %v", findingID, err)
	}
	ingested, err := evidence.Ingest(bytes.NewReader(samplePNG(t, width, height)), 0, evidence.DefaultLimits)
	if err != nil {
		t.Fatalf("webtest: seed evidence: ingest: %v", err)
	}
	item, err := a.Store.CreateEvidence(
		ctx, finding.EngagementID, findingID, ingested, filename, "", nil, a.Master, a.EvidenceRoot,
	)
	if err != nil {
		t.Fatalf("webtest: seed evidence on finding %s: %v", findingID, err)
	}
	return item
}

// samplePNG is a solid rectangle of the requested size, enough for Ingest's own header check and
// reencode; nothing downstream reads the pixels.
func samplePNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: 0x33, G: 0x66, B: 0x99, A: 0xff})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("webtest: encode sample png: %v", err)
	}
	return buf.Bytes()
}
