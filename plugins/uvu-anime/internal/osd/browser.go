package osd

import (
	"github.com/BeingNoAbility/mpvhub/pkg/browser"
)

// OpenExternalURL opens a strictly validated https URL in the OS default browser.
func OpenExternalURL(rawURL string) error {
	return browser.Open(rawURL)
}
