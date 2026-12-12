// Package chrometest checks files' serving headers in a real Chromium
// (roadmap M3, ADR 0003). It is its own module so that chromedp never
// becomes a dependency of files. The tests skip when no Chrome is installed,
// unless FILES_CHROME=1 (as CI sets) makes that a failure.
package chrometest
