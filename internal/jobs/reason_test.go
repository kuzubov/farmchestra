package jobs

import (
	"testing"

	"github.com/kuzubov/farmchestra/internal/printer"
)

func TestPrinterReason(t *testing.T) {
	st := printer.Status{PrintError: "0500_C010", PrintErrorText: "Nozzle clog",
		Errors: []printer.HMSError{
			{Code: "0300_1100_0002_0001", Level: "warning", Text: "belt"},
			{Code: "0700_2000_0001_0001", Level: "critical", Text: "AMS stuck"},
		}}
	if got, want := printerReason(st), "Nozzle clog (0500_C010); AMS stuck (0700_2000_0001_0001)"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := printerReason(printer.Status{}); got == "" {
		t.Error("empty reason")
	}
}
