// Command farmchestra-server is the Farmchestra server.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime/pprof"
	"sort"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/kuzubov/farmchestra/internal/backup"
	"github.com/kuzubov/farmchestra/internal/camera"
	"github.com/kuzubov/farmchestra/internal/chips"
	"github.com/kuzubov/farmchestra/internal/config"
	"github.com/kuzubov/farmchestra/internal/datadir"
	"github.com/kuzubov/farmchestra/internal/discovery"
	"github.com/kuzubov/farmchestra/internal/fleet"
	"github.com/kuzubov/farmchestra/internal/groups"
	"github.com/kuzubov/farmchestra/internal/hms"
	"github.com/kuzubov/farmchestra/internal/hub"
	"github.com/kuzubov/farmchestra/internal/intake"
	"github.com/kuzubov/farmchestra/internal/jobs"
	"github.com/kuzubov/farmchestra/internal/launch"
	"github.com/kuzubov/farmchestra/internal/manage"
	"github.com/kuzubov/farmchestra/internal/operator"
	"github.com/kuzubov/farmchestra/internal/plates"
	"github.com/kuzubov/farmchestra/internal/power"
	"github.com/kuzubov/farmchestra/internal/presets"
	"github.com/kuzubov/farmchestra/internal/printer"
	"github.com/kuzubov/farmchestra/internal/printer/bambu"
	"github.com/kuzubov/farmchestra/internal/printer/mock"
	"github.com/kuzubov/farmchestra/internal/printer/moonraker"
	"github.com/kuzubov/farmchestra/internal/projects"
	"github.com/kuzubov/farmchestra/internal/queue"
	"github.com/kuzubov/farmchestra/internal/rawlog"
	"github.com/kuzubov/farmchestra/internal/recording"
	"github.com/kuzubov/farmchestra/internal/slicer"
	"github.com/kuzubov/farmchestra/internal/spools"
	"github.com/kuzubov/farmchestra/internal/storage"
	"github.com/kuzubov/farmchestra/internal/store"
	"github.com/kuzubov/farmchestra/internal/uptime"
	"github.com/kuzubov/farmchestra/internal/web"
)

var version = "dev"

func main() {
	cfgPath := flag.String("config", "", "path to the config file (default: config.yaml next to this program,\n"+
		"one folder up, or the per-user one, made on the first start)")
	debug := flag.Bool("debug", false, "verbose logging")
	showVersion := flag.Bool("version", false, "print the version and quit")
	flag.Parse()
	if *showVersion {
		fmt.Println("Farmchestra server", version)
		return
	}
	if *cfgPath == "" {
		dir := "."
		if exe, err := os.Executable(); err == nil {
			dir = filepath.Dir(exe)
		}
		*cfgPath = config.Locate(dir)
	}
	if _, err := config.EnsureDefault(*cfgPath); err != nil {
		fmt.Fprintln(os.Stderr, "config file not made:", err)
		os.Exit(1)
	}

	level := slog.LevelInfo
	if *debug {
		level = slog.LevelDebug
	}
	// The log goes to stdout and to <data folder>/logs/farmchestra.log.
	out := &logWriter{}
	log := slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: level}))
	_ = os.Remove(stoppedMarkPath(*cfgPath))
	moveTo, after, err := run(*cfgPath, log, out)
	if err != nil {
		log.Error("fatal", "err", err)
		out.closeFile()
		os.Exit(1)
	}
	if moveTo == "" && after == power.RestartServer {
		log.Info("farm server restarts")
		out.closeFile()
		if err := restart(); err != nil {
			log.Error("restart failed: start the server again by hand", "err", err)
			os.Exit(1)
		}
		return
	}
	if moveTo == "" && (after == power.RestartPC || after == power.ShutdownPC) {
		_ = os.WriteFile(stoppedMarkPath(*cfgPath), []byte(time.Now().Format(time.RFC3339)+"\n"), 0o644)
		log.Info("farm stopped: the computer goes down", "action", after)
		if err := power.Windows(after); err != nil {
			log.Error("the computer was not restarted or shut down", "action", after, "err", err)
		}
		out.closeFile()
		return
	}
	if moveTo == "" {
		// A clean stop (asked for): the tray program does not start the
		// server again when it finds this mark.
		_ = os.WriteFile(stoppedMarkPath(*cfgPath), []byte(time.Now().Format(time.RFC3339)+"\n"), 0o644)
		out.closeFile()
		return
	}
	// The data folder is to be moved: everything is stopped and the database is
	// closed. Move, point the config file at the new place and start again.
	out.closeFile()
	moveDataDir(*cfgPath, moveTo, log)
	if err := restart(); err != nil {
		log.Error("restart after the move failed: start the server again by hand", "err", err)
		os.Exit(1)
	}
}

// logWriter writes to stdout and, once opened, to the log file.
type logWriter struct {
	mu   sync.Mutex
	file *os.File
}

func (w *logWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file != nil {
		_, _ = w.file.Write(p)
	}
	return os.Stdout.Write(p)
}

func (w *logWriter) openFile(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	w.mu.Lock()
	w.file = f
	w.mu.Unlock()
	return nil
}

func (w *logWriter) closeFile() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
}

// stoppedMarkPath is written when the server stops because it was asked to,
// and removed when it starts: the tray program restarts a server that went
// away without it (a crash).
func stoppedMarkPath(cfgPath string) string {
	return filepath.Join(filepath.Dir(cfgPath), "farmchestra.stopped")
}

// moveResultPath keeps the outcome of a data folder move between the two runs.
func moveResultPath(cfgPath string) string {
	return filepath.Join(filepath.Dir(cfgPath), "farmchestra.move.json")
}

func moveDataDir(cfgPath, to string, log *slog.Logger) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		log.Error("data folder move", "err", err)
		return
	}
	l, err := datadir.New(cfg.DataDir)
	if err != nil {
		log.Error("data folder move", "err", err)
		return
	}
	log.Info("moving the data folder", "from", l.Root, "to", to)
	res := datadir.Move(l.Root, to)
	if res.OK {
		if err := config.SetDataDir(cfgPath, to); err != nil {
			// The server would start from the old place: put the data back there.
			back := datadir.Move(to, l.Root)
			res.OK = false
			res.Error = "config file not updated (" + err.Error() + ")"
			if !back.OK {
				res.Error += "; moving back failed: " + back.Error + " - the data is in " + to
			}
		}
	}
	if res.OK {
		log.Info("data folder moved", "to", to, "files", res.Files, "bytes", res.Bytes, "left_behind", len(res.LeftBehind))
	} else {
		log.Error("data folder not moved", "err", res.Error)
	}
	if err := datadir.SaveResult(moveResultPath(cfgPath), res); err != nil {
		log.Error("save move result", "err", err)
	}
}

// restart starts a new copy of the server with the same arguments and output.
func restart() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, os.Stdout, os.Stderr
	return cmd.Start()
}

// run serves until stopped. It returns a folder when the data folder is to be
// moved there (asked from the web UI) before the server starts again, and what
// to do after a soft stop asked from the web UI or the tray.
func run(cfgPath string, log *slog.Logger, out *logWriter) (string, power.Action, error) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return "", "", err
	}
	layout, err := datadir.New(cfg.DataDir)
	if err != nil {
		return "", "", err
	}
	if err := layout.Ensure(); err != nil {
		return "", "", err
	}
	if err := out.openFile(filepath.Join(layout.Logs, "farmchestra.log")); err != nil {
		log.Warn("log file disabled", "err", err)
	}
	log.Info("farmchestra starting", "version", version, "data", layout.Root)
	lastMove := datadir.TakeResult(moveResultPath(cfgPath))
	if lastMove != nil {
		log.Info("last data folder move", "ok", lastMove.OK, "from", lastMove.From, "to", lastMove.To, "err", lastMove.Error)
	}

	st, err := store.Open(layout.DB)
	if err != nil {
		return "", "", err
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// When the server runs, for the reports (the first time also the past runs
	// from the log files).
	upDone := make(chan struct{})
	go func() {
		defer close(upDone)
		// farmd*.log: logs written before the rename to Farmchestra.
		logFiles, _ := filepath.Glob(filepath.Join(layout.Logs, "farmd*.log"))
		newer, _ := filepath.Glob(filepath.Join(layout.Logs, "farmchestra*.log"))
		logFiles = append(logFiles, newer...)
		uptime.Run(ctx, log, st, logFiles)
	}()

	var moveTo string
	var after power.Action // set by a soft stop
	var moveMu sync.Mutex
	dataCtl := datadir.NewControl(layout, cfg.MediaDir, absPath(cfgPath), lastMove, func(target string) {
		moveMu.Lock()
		moveTo = target
		moveMu.Unlock()
		log.Info("data folder move requested: stopping", "to", target)
		stop()
	})

	// Database backups: daily copies into <data>/backups, the newest few kept.
	bk := backup.New(log, st, layout.Backups)
	go bk.Run(ctx)

	h := hub.New(log, st)

	// Printer error codes: descriptions from the vendor catalog, levels from farm rules.
	catalog := hms.Load(log, layout.Root)
	rules := map[string]hub.Rule{}
	if list, err := st.HMSRules(ctx); err == nil {
		for _, r := range list {
			rules[r.Code] = hub.Rule{Level: hms.Level(r.Level), Note: r.Note}
		}
	} else {
		log.Error("load hms rules", "err", err)
	}
	active, err := st.ActiveHMS(ctx)
	if err != nil {
		log.Error("load active hms", "err", err)
	}
	h.UseHMS(catalog, rules, active)
	h.LoadChecked(ctx)
	if last, err := st.LastConnectivity(ctx); err == nil {
		h.UseConnectivity(last)
	} else {
		log.Error("load connectivity", "err", err)
	}
	// Printers last recorded online that do not answer after the start were
	// off since it (the last stop did not record them going off).
	go func(started time.Time) {
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Minute):
			h.MarkUnseen(started)
		}
	}(time.Now())
	rawDir := ""
	if cfg.RawLog {
		rawDir = layout.Raw
	}
	// Raw printer messages are kept rawlog.Keep (one file a day per printer).
	go func() {
		for {
			if n := rawlog.Prune(layout.Raw, rawlog.Keep); n > 0 {
				log.Info("old raw printer messages deleted", "files", n)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Hour):
			}
		}
	}()

	// Bambu printers announce themselves over SSDP; the registry is used to learn
	// serial numbers and to find printers again after an IP change.
	registry := bambu.NewRegistry(log)
	go func() {
		if err := registry.Listen(ctx); err != nil {
			log.Warn("bambu discovery disabled", "err", err)
		}
	}()

	// Printer storage (SD card / USB drive / internal memory): periodic scans, browsing, cleanup.
	sm := storage.New(log, h)
	sm.OnRate = func(id string, bps int64) {
		if err := st.SetTransferRate(context.Background(), id, bps); err != nil {
			log.Error("store transfer rate", "err", err)
		}
	}
	go sm.Run(ctx)

	// Camera recording: off by default, on only when a person asks for it.
	rec := recording.New(log, h, st)
	go rec.Run(ctx)

	// The farm's printers live in the database and are managed from the web UI.
	fl := fleet.New(ctx, log, h, st, sm, rec, registry, func(pc printer.Config) (printer.Driver, error) {
		switch pc.Brand {
		case config.BrandKlipper:
			return moonraker.New(pc, log, moonraker.Options{RawDir: rawDir, Identities: st, HostTaken: h.HostTaken}), nil
		case config.BrandBambu:
			return bambu.New(pc, log, bambu.Options{RawDir: rawDir, Registry: registry, Identities: st,
				HostTaken: h.HostTaken}), nil
		case config.BrandMock:
			return mock.New(pc), nil
		}
		return nil, fmt.Errorf("unsupported printer brand %q", pc.Brand)
	})
	if err := importConfigPrinters(ctx, st, cfg, log); err != nil {
		return "", "", err
	}
	list, err := st.ListPrinters(ctx)
	if err != nil {
		return "", "", err
	}
	for _, pc := range list {
		if err := fl.Start(pc); err != nil {
			log.Warn("printer skipped", "printer", pc.ID, "err", err)
		}
	}

	// Print jobs: record them, collect their videos, delete the print file afterwards.
	mediaDir := cfg.MediaDir
	if mediaDir == "" {
		mediaDir = layout.Media
	}
	if err := st.UseMediaDir(ctx, mediaDir); err != nil {
		log.Error("media paths", "err", err)
	}
	tracker := jobs.New(log, h, st, sm, jobs.Options{MediaDir: mediaDir,
		CollectVideos: cfg.AfterPrint.CollectVideos, DeleteFile: cfg.AfterPrint.DeleteFile})
	go tracker.Run(ctx)

	// Print projects: one folder each in <data>/projects.
	library := projects.New(log, layout.Projects, st, groups.Source{Printers: h.Snapshot, Store: st})
	slicers := slicer.Detect(slicer.Paths{BambuStudio: cfg.Slicers.BambuStudio, OrcaSlicer: cfg.Slicers.OrcaSlicer})
	log.Info("slicers", "bambu_studio", slicers.BambuStudio, "orca_slicer", slicers.OrcaSlicer)
	library.UseSlicers(slicers)
	if v, err := st.Setting(ctx, web.SlicerMapKey); err == nil && v != "" {
		var byModel map[string]string
		if json.Unmarshal([]byte(v), &byModel) == nil {
			library.SetSlicerMap(byModel)
		}
	}
	// Slicer presets from OrcaSlicer (the Orca plugin sends them): projects
	// made for one printer model are switched to the others.
	slicerPresets, err := presets.Open(filepath.Join(layout.Root, "presets"))
	if err != nil {
		log.Error("slicer presets", "err", err)
	}
	library.UsePresets(slicerPresets)
	// The filament a Bambu Lab printer reports by its id, named as in Bambu
	// Studio's system presets: a print takes the preset of the spool loaded.
	filamentIDs := presets.FilamentIDs(slicers.BambuStudio)
	library.UseFilamentIDs(filamentIDs)
	log.Info("filament ids", "known", len(filamentIDs))
	// Two-nozzle printers (H2D): the nozzles an AMS feeds on the farm's printers
	// of a model, so that a switched project goes where they reach.
	library.UseAMSNozzles(func(model string) []int { return amsNozzles(h.Snapshot(), model) })
	library.CleanWork()
	go library.RunSlicing(ctx)
	go library.SyncAll(ctx)

	api := web.New(log, h, st, func() any { return registry.All() }, fl, sm, mediaDir, rec, dataCtl)
	api.UseProjects(library)
	api.UsePresets(slicerPresets)
	systemFilaments := presets.SystemFilaments(slicers.BambuStudio)
	api.UseFilaments(systemFilaments)
	// Tasks for the person in the printer room.
	ops := operator.New(log, h, st, fl, systemFilaments)
	go ops.Run(ctx)
	api.UseOperator(ops)
	api.UseManage(manage.New(st))
	sender := launch.NewSender(log, h, fl, library, tracker)
	sender.UseHold(func(ctx context.Context, printerID string) bool {
		m, err := st.ServiceHeld(ctx, store.Today())
		return err == nil && m[printerID] != 0
	})
	printQueue := queue.New(log, st, library, sender, h)
	api.UseQueue(printQueue)
	// Other programs (model generators) send slicer projects and print tasks.
	in := intake.New(log, st, library, printQueue)
	go in.RunCleanup(ctx)
	api.UseIntake(in)
	ffmpeg := camera.FindFFmpeg(cfg.FFmpeg)
	log.Info("cameras", "ffmpeg", ffmpeg)
	cams := camera.New(log, ffmpeg, fl, fl)
	tracker.UseCamera(cams.FreshSnapshot)
	if v, err := st.Setting(ctx, web.CameraLiveKey); err == nil && v != "" {
		var o camera.LiveOptions
		if json.Unmarshal([]byte(v), &o) == nil {
			if err := cams.SetLive(o); err != nil {
				log.Warn("camera live settings", "err", err)
			}
		}
	}
	api.UseCamera(cams)
	// Build plates: which plate is on each printer, read by the printer or the camera.
	plateMgr := plates.New(log, st, h, fl, cams, fl)
	if err := plateMgr.Load(ctx); err != nil {
		log.Error("printer plates", "err", err)
	}
	plateMgr.OnBed = tracker.StillOnBed
	go plateMgr.Run(ctx)
	sender.UsePlates(plateMgr)
	// Chips of the spools: read after a printer was switched on and after a
	// print during which a spool was put in.
	chipMgr := chips.New(log, h, st, fl)
	chipMgr.Busy = func(id string) bool { return sender.Sending(id) || plateMgr.Reading(id) }
	chipMgr.Load(ctx)
	wait := func(ctx context.Context, id string) { chipMgr.Wait(ctx, id, 5*time.Minute) }
	plateMgr.BeforeAuto = wait
	ops.UseChips(wait)
	sender.UseChips(chipMgr.Settle)
	api.UseChips(chipMgr)
	// Filament counted by spool, for spools with a chip.
	spoolMgr := spools.New(log, h, st)
	spoolMgr.UseSlots(api.SpoolSlots(func(id string) bool { return sender.Sending(id) || plateMgr.Reading(id) }))
	leftovers := func(id string) bool { return spoolMgr.LeftoversOn(id, 0, -1) }
	chipMgr.Skip = leftovers
	ops.UsePlanned(spoolMgr.LeftoversOn)
	spoolMgr.Load(ctx)
	go spoolMgr.Run(ctx)
	go chipMgr.Run(ctx)
	api.UseSpools(spoolMgr)
	sender.UseSettings(st.Setting)
	go sender.Run(ctx)
	api.UsePlates(plateMgr)
	api.UseCatalog(catalog)
	api.UseBed(tracker)
	api.UseBackup(bk)
	// Soft stop (Settings > Farm power, the tray's Stop): waits for the work
	// under way, backs the database up, then stops and does the action.
	pm := power.New(log, func(ctx context.Context) error {
		_, err := bk.BackupNow(ctx)
		return err
	}, func(a power.Action) {
		moveMu.Lock()
		after = a
		moveMu.Unlock()
		stop()
	})
	api.UsePower(pm)
	api.UseStop(func() {
		if err := pm.Request(power.StopServer, false); err != nil {
			log.Warn("stop", "err", err)
		}
	}, version)
	srv := &http.Server{Addr: cfg.Listen, Handler: api.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		log.Info("http listening", "addr", cfg.Listen)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("http server", "err", err)
			stop()
		}
	}()

	// More addresses (port 80 by default, so that the address needs no port).
	port := portOf(cfg.Listen)
	var extra []*http.Server
	for _, addr := range cfg.ListenAlso {
		if addr == "" || addr == cfg.Listen {
			continue
		}
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			log.Warn("http not listening on the extra address", "addr", addr, "err", err)
			continue
		}
		es := &http.Server{Handler: srv.Handler, ReadHeaderTimeout: srv.ReadHeaderTimeout}
		extra = append(extra, es)
		if portOf(addr) == 80 {
			port = 80
		}
		go func() {
			log.Info("http listening", "addr", addr)
			if err := es.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Warn("http server on the extra address", "addr", addr, "err", err)
			}
		}()
	}

	if cfg.Hostname != "" {
		url := "http://" + cfg.Hostname + ".local"
		if port != 80 {
			url += ":" + strconv.Itoa(port)
		}
		if shutdown, ips, err := discovery.Advertise(cfg.Hostname, port); err != nil {
			log.Warn("mDNS disabled", "err", err)
		} else {
			defer shutdown()
			log.Info("mDNS advertised", "url", url, "ips", ips)
		}
	}

	<-ctx.Done()
	log.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(sctx)
	for _, es := range extra {
		_ = es.Shutdown(sctx)
	}
	waitStopped(log, layout.Logs, shutdownWait, func() {
		fl.Wait()
		<-upDone
	})
	moveMu.Lock()
	defer moveMu.Unlock()
	return moveTo, after, nil
}

// shutdownWait is how long the stop waits for the printer drivers and the
// other background work to end. With the 5 s for the web server it stays
// under the 30 s of silence after which the tray kills the server (and no
// stacks would be written).
const shutdownWait = 20 * time.Second

// waitStopped runs wait (the end of the background work) for at most limit.
// Work that is still running then is written to a file in the logs folder
// (the stacks of all goroutines, to find what did not stop) and the stop goes
// on: a server that does not stop cannot be restarted by the tray or the
// installer either.
func waitStopped(log *slog.Logger, logsDir string, limit time.Duration, wait func()) bool {
	done := make(chan struct{})
	go func() {
		wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(limit):
	}
	file := filepath.Join(logsDir, "stop-stuck-"+time.Now().Format("20060102-150405")+".txt")
	f, err := os.Create(file)
	if err == nil {
		err = pprof.Lookup("goroutine").WriteTo(f, 2)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		log.Error("stop: background work did not end, stacks not written", "after", limit, "err", err)
	} else {
		log.Error("stop: background work did not end, stopping anyway", "after", limit, "stacks", file)
	}
	return false
}

// portOf is the port of a listen address (80 when it has none).
func portOf(addr string) int {
	if _, p, err := net.SplitHostPort(addr); err == nil {
		if n, err := strconv.Atoi(p); err == nil {
			return n
		}
	}
	return 80
}

func absPath(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}

// importConfigPrinters copies the printers listed in the config file into the
// database once. Afterwards the list is managed from the web UI only.
func importConfigPrinters(ctx context.Context, st *store.Store, cfg *config.Config, log *slog.Logger) error {
	if len(cfg.Printers) == 0 {
		return nil
	}
	done, err := st.Setting(ctx, "config_printers_imported")
	if err != nil {
		return err
	}
	if done == "1" {
		log.Warn("the printers section of the config file is ignored: printers are managed in Settings of the web UI")
		return nil
	}
	for i := range cfg.Printers {
		pc := &cfg.Printers[i]
		if err := st.ResolvePrinter(ctx, pc); err != nil {
			return err
		}
		log.Info("printer imported from the config file", "label", pc.Label, "host", pc.Host)
	}
	return st.SetSetting(ctx, "config_printers_imported", "1")
}

// amsNozzles are the printer extruders an AMS feeds on every printer of the
// model that reports its AMS units (nil when none does).
func amsNozzles(list []printer.Status, model string) []int {
	var common map[int]bool
	for _, p := range list {
		if !projects.SameModel(groups.ModelOf(p), model) || len(p.AMS) == 0 {
			continue
		}
		fed := map[int]bool{}
		for _, u := range p.AMS {
			if u.Extruder >= 0 {
				fed[u.Extruder] = true
			}
		}
		if common == nil {
			common = fed
			continue
		}
		for e := range common {
			if !fed[e] {
				delete(common, e)
			}
		}
	}
	var out []int
	for e := range common {
		out = append(out, e)
	}
	sort.Ints(out)
	return out
}
