// Package offline holds the test that keeps Farmchestra's promise: after
// installation the program never connects to the internet. The test reads
// every source file and fails on any internet address that is not on the
// short list below, each of which is only shown to the user as a link or
// text and opened (if at all) by the user's own click in the browser.
package offline
