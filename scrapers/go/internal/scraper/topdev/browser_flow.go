package topdev

import (
	"go-version/internal/browser"
	"go-version/utils"
	"log"
	"strings"

	"github.com/playwright-community/playwright-go"
)

func warmUp(page playwright.Page, screenshotDebugger *utils.ScreenShotDebugger) error {
	log.Println("🏠 Navigating to TopDev Home for warm-up...")
	if _, err := page.Goto(topDevHomeURL, playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateDomcontentloaded,
		Timeout:   playwright.Float(30000),
	}); err != nil {
		return err
	}

	title, _ := page.Title()
	if isCloudflareTitle(title) {
		log.Println("❌ Cloudflare blocked on TopDev homepage. Skipping warm-up.")
		screenshotDebugger.CaptureAndLog(page, "topdev-cloudflare-home", "🚨 TopDev: Blocked by Cloudflare on Homepage")
		return nil
	}

	browser.RandomDelay(2000, 4000)
	_ = browser.MouseJiggle(page)
	return browser.HumanScroll(page)
}

func closePromo(page playwright.Page) {
	log.Println("    🎁 Promo popup detected. Attempting to close...")
	closeButton := page.Locator(`button:has-text("Close"), button:has-text("×"), [aria-label="Close"]`).First()
	if visible, _ := closeButton.IsVisible(playwright.LocatorIsVisibleOptions{Timeout: playwright.Float(2000)}); visible {
		_ = closeButton.Click()
		browser.RandomDelay(1000, 1500)
		return
	}
	_, _ = page.GoBack(playwright.PageGoBackOptions{
		WaitUntil: playwright.WaitUntilStateDomcontentloaded,
		Timeout:   playwright.Float(10000),
	})
	browser.RandomDelay(1500, 2500)
}

func isCloudflareTitle(title string) bool {
	return strings.Contains(title, "Just a moment") ||
		strings.Contains(title, "Checking your browser") ||
		strings.Contains(title, "Cloudflare")
}
