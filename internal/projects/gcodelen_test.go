package projects

import (
	"strings"
	"testing"
)

// Orca writes the length of each filament in mm: it is kept in metres, so a
// printer's own count (Klipper) can be turned into grams.
func TestGcodeFilamentLength(t *testing.T) {
	g := "; HEADER_BLOCK_START\n; HEADER_BLOCK_END\nG28\n" +
		"; filament used [mm] = 39239.08, 0.00\n; filament used [g] = 118.92, 0.00\n" +
		"; filament_type = PLA;PLA\n; filament_colour = #FFFFFF;#0047BB\n"
	m, _ := readGcode(strings.NewReader(g), gcodeHead)
	if len(m.Filaments) != 2 || m.Filaments[0].UsedM < 39.23 || m.Filaments[0].UsedM > 39.24 ||
		m.Filaments[0].UsedG != 118.92 || m.Filaments[1].UsedM != 0 {
		t.Fatalf("filaments = %+v", m.Filaments)
	}
}
