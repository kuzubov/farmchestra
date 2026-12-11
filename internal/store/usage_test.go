package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// TestJobPlanKeepsEverything stores a print's plan and outcome and reads
// every field back.
func TestJobPlanKeepsEverything(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "farm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	j := &Job{PrinterID: "p1", Name: "frame", StartedAt: time.Now(), Source: SourceFarm}
	if err := s.StartJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	f := JobFilament{Filament: 1, Type: "PLA", Color: "#FFFFFF", EstG: 10, EstM: 3, Unit: 0, Slot: 2, Extruder: 1,
		LoadedType: "PLA", LoadedColor: "#00FF00", LoadedBrand: "PLA Glow", LoadedProfile: "GFA12",
		LoadedProduct: "A12-G0", Preset: "Bambu PLA Glow @BBL H2S", NozzleDiameter: 0.4, NozzleType: "hardened_steel",
		RemainStartG: 800, RemainStartPct: 80, RemainEndG: -1, RemainEndPct: -1, UsedG: -1, UsedM: -1}
	plan := JobPlan{Model: "Bambu Lab H2S", EstTimeS: 600, Plate: 2, PlateName: "Grid 1", Slicer: "OrcaSlicer",
		MachinePreset: "Bambu Lab H2S 0.4 nozzle", ProcessPreset: "0.20mm Standard @BBL H2S", LayerHeight: 0.2,
		SliceBed: "Textured PEI Plate", BuildPlate: "textured_pei", Filaments: []JobFilament{f}}
	if err := s.SetJobPlan(ctx, j.ID, plan); err != nil {
		t.Fatal(err)
	}
	f.UsedG, f.UsedM, f.UsedSource, f.RemainEndG, f.RemainEndPct = 10, 3, UsedSlicer, 790, 79
	if err := s.SetJobOutcome(ctx, j.ID, 0, -1, 100, []JobFilament{f}); err != nil {
		t.Fatal(err)
	}
	u, err := s.JobUsageOf(ctx, j.ID)
	if err != nil || u == nil {
		t.Fatal(err)
	}
	if u.Plate != 2 || u.PlateName != "Grid 1" || u.Slicer != "OrcaSlicer" || u.MachinePreset != plan.MachinePreset ||
		u.ProcessPreset != plan.ProcessPreset || u.LayerHeight != 0.2 || u.SliceBed != plan.SliceBed ||
		u.BuildPlate != "textured_pei" {
		t.Fatalf("job: %+v", u)
	}
	if len(u.Filaments) != 1 {
		t.Fatalf("filaments: %+v", u.Filaments)
	}
	if got := u.Filaments[0]; got != f {
		t.Fatalf("filament:\n got %+v\nwant %+v", got, f)
	}
}
