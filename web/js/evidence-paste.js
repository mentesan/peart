// @ts-check
// SPDX-License-Identifier: AGPL-3.0-only

/**
 * extractPastedImageFile pulls a File out of a paste event's own clipboard data, however the source
 * application chose to represent it. A raw image bitmap -- item.type starting "image/", the shape a
 * screenshot tool or a plain webpage's own browser-native "Copy Image" both write directly -- is the
 * common case, tried first.
 *
 * Reported directly: copying a selected image out of Word Online pasted nothing at all, because that
 * app's own rich-copy handler writes text/html carrying an inline
 * <img src="data:image/...;base64,..."> instead of a bitmap -- confirmed by inspecting the clipboard
 * directly, the same shape most browser-based rich text editors use. extractDataURLImage below is
 * the fallback for exactly that: it only ever decodes bytes already sitting in the clipboard, never
 * fetches anything. A source that instead references its own remote image (an <img src="https://...">
 * pointing at that app's own CDN, never inlining the bytes) is deliberately left unsupported --
 * fetching a URL pulled out of pasted content is a different, larger decision than decoding one
 * already handed over.
 * @param {ClipboardEvent} event
 * @returns {File | null}
 */
export function extractPastedImageFile(event) {
  const items = event.clipboardData ? Array.from(event.clipboardData.items) : [];
  const imageItem = items.find((item) => item.type.startsWith("image/"));
  if (imageItem) {
    const file = imageItem.getAsFile();
    if (file) return file;
  }

  const html = event.clipboardData?.getData("text/html");
  return html ? extractDataURLImage(html) : null;
}

/** @param {string} html @returns {File | null} */
function extractDataURLImage(html) {
  // Parsed detached, never inserted into the live document: this reads one attribute off one
  // element, the same "never render untrusted content as raw HTML" discipline docs/ux-flows.md
  // section 11 describes generally, applied here to a value this function only ever decodes, never
  // displays.
  const doc = new DOMParser().parseFromString(html, "text/html");
  const dataURL = doc.querySelector('img[src^="data:image/"]')?.getAttribute("src");
  return dataURL ? dataURLToFile(dataURL) : null;
}

/** @param {string} dataURL @returns {File | null} */
function dataURLToFile(dataURL) {
  const match = dataURL.match(/^data:(image\/[a-zA-Z0-9.+-]+);base64,(.+)$/);
  if (!match) return null;
  const [, mime, base64] = match;
  let binary;
  try {
    binary = atob(base64);
  } catch {
    return null;
  }
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i);
  const extension = mime.split("/")[1] || "png";
  return new File([bytes], `pasted-image.${extension}`, { type: mime });
}
