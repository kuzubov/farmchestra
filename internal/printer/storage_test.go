package printer

import "testing"

func TestClassify(t *testing.T) {
	for _, c := range []struct {
		path      string
		dir       bool
		cat       string
		protected bool
	}{
		{"/ipcam", true, CatVideo, true},
		{"/ipcam/2026-01-01.mp4", false, CatVideo, false},
		{"/ipcam/index", false, CatSystem, true},
		{"/timelapse/video_1.mp4", false, CatTimelapse, false},
		{"/logger/a.log", false, CatSystem, true},
		{"/cache/x.bin", false, CatSystem, true},
		{"/verify_job", false, CatSystem, true},
		{"/part.gcode.3mf", false, CatPrints, false},
		{"/sub/part.gcode", false, CatPrints, false},
		{"/holder.lac", false, CatPrints, false},
		{"/sub/.thumbs/part.png", false, CatSystem, true},
		{"/CutProject.LAC", false, CatPrints, false},
		{"/../logger/a.log", false, CatSystem, true},
	} {
		cat, prot := Classify(c.path, c.dir)
		if cat != c.cat || prot != c.protected {
			t.Errorf("%s: %s %v, want %s %v", c.path, cat, prot, c.cat, c.protected)
		}
	}
}

func TestSumCategories(t *testing.T) {
	got := SumCategories([]FileEntry{
		{Category: CatVideo, Size: 10}, {Category: CatVideo, Size: 5}, {Category: CatPrints, Size: 1}, {Dir: true, Category: CatOther, Size: 99},
	})
	if len(got) != 2 || got[0].ID != CatPrints || got[1].Bytes != 15 || got[1].Files != 2 {
		t.Errorf("%+v", got)
	}
}
