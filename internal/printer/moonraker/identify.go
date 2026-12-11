package moonraker

import (
	"context"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

const (
	identifyBlinks = 3
	identifyPause  = 700 * time.Millisecond
)

// Identify implements printer.Identifier: blink the light (output_pin LED on
// the K2) a few times and leave it as it was.
func (d *Driver) Identify(ctx context.Context) (string, error) {
	d.mu.Lock()
	online := d.online
	led := getMap(d.doc, "output_pin LED")
	d.mu.Unlock()
	if !online {
		return "", printer.ErrOffline
	}
	if led == nil {
		return "", printer.ErrUnsupported
	}
	first, second := printer.ActionLightOff, printer.ActionLightOn
	if getFloat(led, "value", 0) <= 0 {
		first, second = printer.ActionLightOn, printer.ActionLightOff
	}
	for i := 0; i < identifyBlinks; i++ {
		for _, a := range []printer.Action{first, second} {
			if err := d.Command(ctx, a); err != nil {
				return "", err
			}
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(identifyPause):
			}
		}
	}
	return "light", nil
}
