//go:build !windows

// Command farmchestra is the Windows tray program for the Farmchestra server;
// on other systems run farmchestra-server directly or as a service instead.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "farmchestra (the tray program) runs on Windows only; start farmchestra-server directly or as a service")
	os.Exit(1)
}
