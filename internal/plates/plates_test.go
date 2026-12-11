package plates

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

func TestLookup(t *testing.T) {
	if p, ok := ByCode("P0301"); !ok || p.ID != "supertack" {
		t.Fatalf("P0301: %v %v", p, ok)
	}
	if p, ok := ByCode("P0101"); !ok || p.ID != "textured_pei" {
		t.Fatalf("P0101: %v %v", p, ok)
	}
	for name, want := range map[string]string{"Supertack Plate": "supertack", "Textured PEI Plate": "textured_pei",
		"textured pei plate": "textured_pei", "High Temp Plate": "high_temp", "Cool Plate": "cool"} {
		if p, ok := BySlicer(name); !ok || p.ID != want {
			t.Errorf("%q: got %v %v, want %s", name, p.ID, ok, want)
		}
	}
	if _, ok := BySlicer(""); ok {
		t.Error("empty name matched")
	}
}

func picture(c color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 320, 180))
	for y := 0; y < 180; y++ {
		for x := 0; x < 320; x++ {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	_ = jpeg.Encode(&b, img, nil)
	return b.Bytes()
}

func TestIsBlue(t *testing.T) {
	if blue, err := IsBlue(picture(color.RGBA{40, 140, 210, 255})); err != nil || !blue {
		t.Errorf("blue plate: %v %v", blue, err)
	}
	if blue, err := IsBlue(picture(color.RGBA{110, 100, 80, 255})); err != nil || blue {
		t.Errorf("textured PEI: %v %v", blue, err)
	}
	if blue, err := IsBlue(picture(color.RGBA{70, 70, 72, 255})); err != nil || blue {
		t.Errorf("black plate, light on: %v %v", blue, err)
	}
	if _, err := IsBlue(picture(color.RGBA{12, 12, 14, 255})); err == nil || !strings.Contains(err.Error(), "too dark") {
		t.Errorf("dark picture: %v", err)
	}
}

// TestIsBlueFiles checks real camera pictures: PLATE_PICTURES=blue:a.jpg,other:b.jpg
func TestIsBlueFiles(t *testing.T) {
	list := os.Getenv("PLATE_PICTURES")
	if list == "" {
		t.Skip("PLATE_PICTURES not set")
	}
	for _, item := range strings.Split(list, ",") {
		want, file, _ := strings.Cut(item, ":")
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		img, _ := jpeg.Decode(bytes.NewReader(b))
		blue, err := IsBlue(b)
		t.Logf("%s: blue share %.2f, blue=%v err=%v", file, blueShare(img), blue, err)
		if err != nil || blue != (want == "blue") {
			t.Errorf("%s: want %s", file, want)
		}
	}
}

func TestSwitchedOn(t *testing.T) {
	m := New(nil, nil, nil, nil, nil, nil)
	t0 := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	plate := &printer.PlateState{Type: "supertack"}
	k2 := func(online bool, p *printer.PlateState) printer.Status {
		return printer.Status{ID: "k2", Online: online, CameraPlate: true, Plate: p}
	}
	steps := []struct {
		name string
		st   printer.Status
		at   time.Duration
		want bool
	}{
		{"on at farm start, plate known", k2(true, plate), 0, false},
		{"still on", k2(true, plate), time.Second, false},
		{"goes off", k2(false, plate), time.Minute, false},
		{"back after a short gap", k2(true, plate), 2 * time.Minute, false},
		{"off again", k2(false, plate), 3 * time.Minute, false},
		{"switched on after 10 min", k2(true, plate), 13 * time.Minute, true},
		{"stays on", k2(true, plate), 14 * time.Minute, false},
	}
	for _, s := range steps {
		if got := m.switchedOn(s.st, t0.Add(s.at)); got != s.want {
			t.Errorf("%s: got %v, want %v", s.name, got, s.want)
		}
	}

	// Plate not known: checked at once; printers off at the farm's start
	// count as switched off; printers that cannot check are left alone.
	m = New(nil, nil, nil, nil, nil, nil)
	if !m.switchedOn(k2(true, nil), t0) {
		t.Error("unknown plate at farm start: want a check")
	}
	m.switchedOn(printer.Status{ID: "h2", Online: false, ReadsPlate: true, Plate: plate}, t0)
	if !m.switchedOn(printer.Status{ID: "h2", Online: true, ReadsPlate: true, Plate: plate}, t0.Add(time.Second)) {
		t.Error("off at farm start, then on: want a check")
	}
	m.switchedOn(printer.Status{ID: "a2l", Online: false, Plate: nil}, t0)
	if m.switchedOn(printer.Status{ID: "a2l", Online: true, Plate: nil}, t0.Add(time.Hour)) {
		t.Error("printer without plate check: want none")
	}
}
