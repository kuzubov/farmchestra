package projects

import (
	"strings"
	"testing"
)

func TestReadTailGcode(t *testing.T) {
	end := "\n; filament used [mm] = 9360.35, 0\n; filament used [g] = 28.37, 0\n; estimated printing time (normal mode) = 1h 2m 3s\n" +
		"; filament_type = PLA;PETG\n; filament_colour = #FFFFFF;#000000\n"
	file := strings.Repeat("G1 X1 Y1 E1\n", 1000) + end
	m, ok := ReadTail([]byte(file[len(file)-len(end)-5:]), int64(len(file)), "a.gcode")
	if !ok || m.TimeS != 3723 || len(m.Filaments) != 2 || m.Filaments[0].UsedG != 28.37 || m.Filaments[0].UsedM != 9.36035 {
		t.Fatalf("%v %+v", ok, m)
	}
	if _, ok := ReadTail([]byte(file[:100]), 100, "a.gcode"); ok {
		t.Error("no estimate in this part")
	}
	if _, ok := ReadTail([]byte("not a zip"), 5000, "a.gcode.3mf"); ok {
		t.Error("not a 3MF")
	}
}
