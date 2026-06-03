package browser

import (
	"log"
	"strings"

	"github.com/playwright-community/playwright-go"
)

// SafeInnerText returns the inner text of a locator safely, defaulting to an empty string on error.
func SafeInnerText(loc playwright.Locator) string {
	text, err := loc.InnerText()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(text)
}

// SafeAttribute returns the attribute of a locator safely, defaulting to an empty string on error.
func SafeAttribute(loc playwright.Locator, attr string) string {
	val, err := loc.GetAttribute(attr)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(val)
}

// IsVisible safely checks if a locator is visible without returning an error.
func IsVisible(loc playwright.Locator) bool {
	visible, err := loc.IsVisible()
	if err != nil {
		return false
	}
	return visible
}

// SafeCount returns the count of elements safely.
func SafeCount(loc playwright.Locator) int {
	count, err := loc.Count()
	if err != nil {
		return 0
	}
	return count
}

// LogError is a standardized way to log errors without panicking.
func LogError(contextMsg string, err error) {
	if err != nil {
		log.Printf("⚠️ %s: %v", contextMsg, err)
	}
}
