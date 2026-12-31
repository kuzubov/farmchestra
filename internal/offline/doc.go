// Package offline holds the test that keeps Farmchestra's promise: the
// program never connects to the internet by itself. The test reads every source
// file and fails on any internet address that is not on the short list in it.
// These are links opened by the user's own click in the browser, and one
// download (Bambu's error codes) made only when a person presses its button.
package offline
