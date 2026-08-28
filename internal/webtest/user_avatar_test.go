package webtest

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
)

// sampleAvatarPNGFile writes a small, real PNG to a file under t.TempDir() and returns its path --
// chromedp.SetUploadFiles needs a real file on disk, unlike internal/httpapi's own tests, which
// upload bytes directly through a hand built multipart request.
func sampleAvatarPNGFile(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 6, 6))
	for y := 0; y < 6; y++ {
		for x := 0; x < 6; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 10), G: uint8(y * 10), B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode sample png: %v", err)
	}
	path := filepath.Join(UploadFixtureDir(t), "avatar.png")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write avatar file: %v", err)
	}
	return path
}

// TestUploadAndRemoveOwnAvatarOverBrowser is task 11.6's own end-to-end proof: PeartUserList's
// avatar column really reaches PUT/DELETE /users/{userId}/avatar (task 11.6's own routes, mirrored
// from the client logo's own PUT/GET/DELETE), a route that existed, tested, only at the HTTP layer
// until this task built a way to reach it from the interface.
func TestUploadAndRemoveOwnAvatarOverBrowser(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)
	avatarFile := sampleAvatarPNGFile(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	code := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	if err := chromedp.Run(ctx,
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, admin.Email),
		setInputValue(`input[name="password"]`, admin.Password),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`a[href="/users.html"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	if err := chromedp.Run(ctx,
		chromedp.Click(".app-nav-toggle", chromedp.ByQuery),
		chromedp.Click(`a[href="/users.html"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-user-list table`, chromedp.ByQuery),
		// The file input stays hidden regardless of what triggers it (a real <button> now, task
		// A11Y-FILE-TRIGGERS), so this waits on it existing rather than being visible -- the same
		// reason library_test.go waits with WaitReady, not WaitVisible, for an <option>: a browser
		// never gives some kinds of element a real box model to check visibility against.
		chromedp.WaitReady(`peart-user-list input[type="file"]`, chromedp.ByQuery),
		chromedp.SetUploadFiles(`peart-user-list input[type="file"]`, []string{avatarFile}, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-user-list img.peart-avatar-thumb`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (upload avatar): %v", err)
	}

	// The upload trigger is a <button> too now, sharing the same tbody cell as the remove button --
	// :last-of-type is what still picks remove specifically, the second of the two.
	if err := chromedp.Run(ctx,
		chromedp.Click(`peart-user-list tbody button:last-of-type`, chromedp.ByQuery),
		chromedp.WaitNotPresent(`peart-user-list img.peart-avatar-thumb`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (remove avatar): %v", err)
	}

	watcher.Assert(t)
}
