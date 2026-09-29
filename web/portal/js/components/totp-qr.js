// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only
import { qrcode } from "/vendor/qrcode-generator/qrcode.mjs";

/** cellPixels is the on-screen size of one QR module, chosen so a typical TOTP otpauth:// URI (well
 * under version 10's capacity) renders large enough to scan comfortably on a phone camera without
 * the canvas itself becoming unwieldy on the page. Same value as the internal surface's own copy of
 * this file (web/js/components/totp-qr.js) -- not shared code (ADR 0014: "nada compartilhado além
 * dos tokens CSS"), only the same rendering choice made twice. */
const cellPixels = 6;

/**
 * renderQRToCanvas draws text as a QR code directly onto canvas's own pixels via the Canvas 2D API
 * -- fillRect calls, nothing else -- deliberately not qrcode-generator's own createImgTag,
 * createDataURL or createTableTag helpers: those produce a data: image, or elements carrying inline
 * style attributes, and this surface's CSP is `img-src 'self'` and `style-src 'self'`, neither of
 * which a data: URI or an inline style="" satisfies. Canvas drawing operations are not covered by
 * either directive at all.
 * @param {HTMLCanvasElement} canvas
 * @param {string} text
 */
export function renderQRToCanvas(canvas, text) {
  const code = qrcode(0, "M");
  code.addData(text);
  code.make();

  const moduleCount = code.getModuleCount();
  const size = moduleCount * cellPixels;
  canvas.width = size;
  canvas.height = size;

  const ctx = canvas.getContext("2d");
  if (!ctx) return;
  ctx.fillStyle = "#ffffff";
  ctx.fillRect(0, 0, size, size);
  ctx.fillStyle = "#000000";
  for (let row = 0; row < moduleCount; row += 1) {
    for (let col = 0; col < moduleCount; col += 1) {
      if (code.isDark(row, col)) {
        ctx.fillRect(col * cellPixels, row * cellPixels, cellPixels, cellPixels);
      }
    }
  }
}
