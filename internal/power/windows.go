package power

import (
	"fmt"
	"os/exec"
	"runtime"
)

// Windows restarts or shuts the computer down a few seconds from now
// (shutdown.exe, the same as the Start menu: programs are asked to close).
func Windows(a Action) error {
	if runtime.GOOS != "windows" {
		return fmt.Errorf("%s is possible only on Windows", a)
	}
	var mode, why string
	switch a {
	case RestartPC:
		mode, why = "/r", "Farmchestra: the farm restarts the computer"
	case ShutdownPC:
		mode, why = "/s", "Farmchestra: the farm shuts the computer down"
	default:
		return fmt.Errorf("not a computer action: %s", a)
	}
	// /d p:0:0 = planned, other reason; /t 5 leaves time to close the log.
	out, err := exec.Command("shutdown.exe", mode, "/t", "5", "/d", "p:0:0", "/c", why).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	return nil
}
