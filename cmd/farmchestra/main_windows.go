// Command farmchestra starts the Farmchestra server (farmchestra-server) and sits in the Windows
// notification area next to the clock. Its icon shows the server state:
// green = running, amber = starting or stopping, grey = stopped, red = the
// server process runs but does not answer. The menu opens the web pages and
// starts, restarts or stops the server. A server that stops by itself (a
// crash: no "farmchestra.stopped" mark from a clean stop) is started again, at most
// maxRestarts times in restartWindow; its output is kept in server-crash-*.log.
//
// farmchestra -shortcut puts a "Farmchestra" shortcut on the desktop;
// farmchestra -autostart on|off makes Windows start the tray at sign-in or not
// (also the "Start with Windows" menu item).
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"fyne.io/systray"

	"github.com/kuzubov/farmchestra/internal/config"
)

const appTitle = "Farmchestra"

// serverExe is the server program the tray starts, next to the tray.
const serverExe = "farmchestra-server.exe"

type state int

const (
	stStopped state = iota
	stStarting
	stRunning
	stStopping
	stNoAnswer
)

func (s state) String() string {
	return [...]string{"stopped", "starting", "running", "stopping", "not answering"}[s]
}

func main() {
	cfgFlag := flag.String("config", "", "server config file (default: config.yaml next to this program, one folder up, or the per-user one)")
	farmdFlag := flag.String("server", "", "server program (default: "+serverExe+" next to this program)")
	noStart := flag.Bool("nostart", false, "do not start the server when the tray starts")
	shortcut := flag.Bool("shortcut", false, "put a Farmchestra shortcut on the desktop and quit")
	autostart := flag.String("autostart", "", "on or off: start the tray with Windows (at sign-in) or not, then quit")
	stopAll := flag.Bool("stop", false, "close every running tray and stop the server cleanly, then quit (used by the installer)")
	flag.Parse()

	exe, err := os.Executable()
	if err != nil {
		tell(appTitle, err.Error())
		return
	}
	dir := filepath.Dir(exe)
	c := &ctl{farmd: *farmdFlag, cfgPath: *cfgFlag}
	if c.farmd == "" {
		c.farmd = filepath.Join(dir, serverExe)
	}
	if a, err := filepath.Abs(c.farmd); err == nil {
		c.farmd = a
	}
	if c.cfgPath == "" {
		c.cfgPath = config.Locate(dir)
	}
	if a, err := filepath.Abs(c.cfgPath); err == nil {
		c.cfgPath = a
	}
	// The command Windows runs at sign-in: this program with the same
	// config and server it was given.
	c.autoCmd = winQuote(exe)
	if *cfgFlag != "" {
		c.autoCmd += " -config " + winQuote(c.cfgPath)
	}
	if *farmdFlag != "" {
		c.autoCmd += " -server " + winQuote(c.farmd)
	}

	if *stopAll {
		c.base = baseURL(":8080")
		if cfg, err := config.Load(c.cfgPath); err == nil {
			c.base = baseURL(cfg.Listen)
		}
		c.stopEverything()
		return
	}

	if *autostart != "" {
		if err := setAutostart(*autostart == "on", c.autoCmd); err != nil {
			tell(appTitle, "Start with Windows not changed: "+err.Error())
		}
		return
	}

	if *shortcut {
		var args string
		if *cfgFlag != "" {
			args = "-config " + winQuote(c.cfgPath)
		}
		path, err := createShortcut(exe, exe, args)
		if err != nil {
			tell(appTitle, "Shortcut not created: "+err.Error())
			return
		}
		tell(appTitle, "Shortcut created: "+path)
		return
	}

	if _, err := config.EnsureDefault(c.cfgPath); err != nil {
		tell(appTitle, "Config file not made: "+err.Error())
		return
	}
	migrateAutostart(c.autoCmd)
	cfg, err := config.Load(c.cfgPath)
	if err != nil {
		tell(appTitle, "Config file not read: "+err.Error())
		return
	}
	c.base = baseURL(cfg.Listen)

	if !singleInstance() {
		// The tray already runs: start the server if it is down, else open
		// the web page.
		if c.up() {
			openShell(c.base + "/")
		} else if len(c.serverProcesses()) == 0 {
			if err := c.launch(); err != nil {
				tell(appTitle, "The server did not start: "+err.Error())
			}
		}
		return
	}

	systray.Run(func() { c.ready(!*noStart) }, nil)
}

// baseURL is the server address on this computer for a listen address.
func baseURL(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		host, port = "", "80"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

// ctl runs the server and keeps the tray in step with it.
type ctl struct {
	farmd   string
	cfgPath string
	base    string
	autoCmd string // what Windows runs at sign-in when "Start with Windows" is on

	mu        sync.Mutex
	st        state
	busy      bool      // a start, stop or restart is under way
	version   string    // reported by the running server
	downSince time.Time // when the running process stopped answering

	// Restart after a crash: keepUp is set while the server is meant to run
	// (started, or found running) and cleared by a stop that was asked for.
	keepUp     bool
	downPolls  int         // checks in a row that found no server process
	restarts   []time.Time // automatic restarts in the last restartWindow
	lastCrash  time.Time
	crashDay   string // the day crashCount counts
	crashCount int

	mStatus, mOpen, mMonitor, mStart, mRestart, mStop, mLogs, mAuto, mQuit, mStopQuit *systray.MenuItem
	icons                                                                             map[state][]byte
}

var client = &http.Client{Timeout: 2 * time.Second}

// A server that stops by itself this many times within the window is not
// started again: something is wrong that a restart does not fix.
const (
	maxRestarts   = 5
	restartWindow = 10 * time.Minute
	keepCrashLogs = 10
)

func (c *ctl) ready(start bool) {
	c.icons = map[state][]byte{
		stStopped:  encodeICO(colorStopped, trayIconSizes),
		stStarting: encodeICO(colorBusy, trayIconSizes),
		stStopping: encodeICO(colorBusy, trayIconSizes),
		stRunning:  encodeICO(colorRunning, trayIconSizes),
		stNoAnswer: encodeICO(colorNoAnswer, trayIconSizes),
	}
	systray.SetTitle(appTitle)
	c.mStatus = systray.AddMenuItem("Server: checking...", "")
	c.mStatus.Disable()
	systray.AddSeparator()
	c.mOpen = systray.AddMenuItem("Open Farmchestra", "Open the farm web page in the browser")
	c.mMonitor = systray.AddMenuItem("Open wall monitor", "Open the wall monitor page in the browser")
	systray.AddSeparator()
	c.mStart = systray.AddMenuItem("Start server", "")
	c.mRestart = systray.AddMenuItem("Restart server", "")
	c.mStop = systray.AddMenuItem("Stop server", "")
	systray.AddSeparator()
	c.mLogs = systray.AddMenuItem("Open logs folder", "The server log is farmchestra.log in this folder")
	c.mAuto = systray.AddMenuItemCheckbox("Start with Windows", "Start the tray and the server when you sign in to Windows", autostartOn())
	systray.AddSeparator()
	c.mQuit = systray.AddMenuItem("Close tray (server keeps running)", "")
	c.mStopQuit = systray.AddMenuItem("Stop server and close tray", "")

	c.refresh()
	c.mu.Lock()
	c.keepUp = c.st != stStopped
	c.mu.Unlock()
	go c.menuLoop()
	go c.watch()
	if start && c.current() == stStopped {
		go c.start()
	}
}

func (c *ctl) menuLoop() {
	for {
		select {
		case <-c.mOpen.ClickedCh:
			openShell(c.base + "/")
		case <-c.mMonitor.ClickedCh:
			openShell(c.base + "/monitor/")
		case <-c.mStart.ClickedCh:
			go c.start()
		case <-c.mRestart.ClickedCh:
			go c.restart()
		case <-c.mStop.ClickedCh:
			if ask(appTitle, "Stop the farm server?\n\nPrints already running go on, but the farm stops "+
				"following them, the web pages and the wall monitor stop working until it is started again.") {
				go c.stop()
			}
		case <-c.mLogs.ClickedCh:
			c.openLogs()
		case <-c.mAuto.ClickedCh:
			on := !autostartOn()
			if err := setAutostart(on, c.autoCmd); err != nil {
				tell(appTitle, "Start with Windows not changed: "+err.Error())
			}
			if autostartOn() {
				c.mAuto.Check()
			} else {
				c.mAuto.Uncheck()
			}
		case <-c.mQuit.ClickedCh:
			systray.Quit()
			return
		case <-c.mStopQuit.ClickedCh:
			if ask(appTitle, "Stop the farm server and close the tray?\n\nPrints already running go on, "+
				"but the farm stops following them until it is started again.") {
				c.stop()
				systray.Quit()
				return
			}
		}
	}
}

// watch checks the server every 2 seconds.
func (c *ctl) watch() {
	for {
		time.Sleep(2 * time.Second)
		c.refresh()
	}
}

// refresh reads the server state (unless an action is under way, which sets
// the state itself) and updates the tray.
func (c *ctl) refresh() {
	c.mu.Lock()
	busy := c.busy
	c.mu.Unlock()
	if !busy {
		up := c.up()
		alive := len(c.serverProcesses()) > 0
		c.mu.Lock()
		switch {
		case up:
			c.st, c.downSince = stRunning, time.Time{}
		case !alive:
			c.st, c.downSince = stStopped, time.Time{}
		default:
			// The process runs without answering: it is starting (also when
			// it restarts itself after a data folder move) or stuck.
			if c.downSince.IsZero() {
				c.downSince = time.Now()
			}
			if time.Since(c.downSince) < 45*time.Second {
				c.st = stStarting
			} else {
				c.st = stNoAnswer
			}
		}
		if c.st == stRunning {
			c.keepUp = true // also when started by someone else: watch it
		}
		crashed := false
		if c.st == stStopped && c.keepUp {
			c.downPolls++
			if c.downPolls >= 2 {
				c.downPolls = 0
				if c.stopAsked() {
					c.keepUp = false // stopped on purpose (web, API, console)
				} else {
					crashed = true
					c.busy = true
				}
			}
		} else {
			c.downPolls = 0
		}
		c.mu.Unlock()
		if crashed {
			go c.recoverCrash()
		}
	}
	c.show()
}

// stopAsked reports whether the server stopped because it was asked to: it
// leaves a mark next to the config file then.
func (c *ctl) stopAsked() bool {
	_, err := os.Stat(filepath.Join(filepath.Dir(c.cfgPath), "farmchestra.stopped"))
	return err == nil
}

// recoverCrash starts a server that went away by itself, unless it keeps
// doing so.
func (c *ctl) recoverCrash() {
	now := time.Now()
	c.saveCrashLog(now)
	c.mu.Lock()
	recent := c.restarts[:0]
	for _, t := range c.restarts {
		if now.Sub(t) < restartWindow {
			recent = append(recent, t)
		}
	}
	c.restarts = recent
	giveUp := len(c.restarts) >= maxRestarts
	if giveUp {
		c.keepUp = false
	} else {
		c.restarts = append(c.restarts, now)
		c.lastCrash = now
		if day := now.Format("2006-01-02"); day != c.crashDay {
			c.crashDay, c.crashCount = day, 0
		}
		c.crashCount++
	}
	c.mu.Unlock()
	if giveUp {
		c.set(stStopped, false)
		tell(appTitle, fmt.Sprintf("The farm server stopped by itself %d times in %d minutes and is not "+
			"started again.\n\nThe crash logs (server-crash-*.log) are in this folder:\n%s",
			maxRestarts+1, int(restartWindow.Minutes()), c.consoleDir()))
		return
	}
	c.startServer(true)
}

// saveCrashLog keeps what the stopped server wrote (its errors and the end
// of its output), before the next start writes over it.
func (c *ctl) saveCrashLog(at time.Time) {
	dir := c.consoleDir()
	errOut, _ := os.ReadFile(filepath.Join(dir, "server.err.log"))
	out, _ := os.ReadFile(filepath.Join(dir, "server.out.log"))
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	if len(lines) > 100 {
		lines = lines[len(lines)-100:]
	}
	text := "Farmchestra server stopped by itself, found at " + at.Format("2006-01-02 15:04:05") + "\n\n" +
		"--- error output ---\n" + string(errOut) + "\n--- end of the output ---\n" + strings.Join(lines, "\n") + "\n"
	_ = os.WriteFile(filepath.Join(dir, "server-crash-"+at.Format("20060102-150405")+".log"), []byte(text), 0o644)
	old, _ := filepath.Glob(filepath.Join(dir, "server-crash-*.log"))
	sort.Strings(old) // the names sort by time
	for len(old) > keepCrashLogs {
		_ = os.Remove(old[0])
		old = old[1:]
	}
}

func (c *ctl) current() state {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.st
}

func (c *ctl) set(s state, busy bool) {
	c.mu.Lock()
	c.st, c.busy = s, busy
	c.mu.Unlock()
	c.show()
}

// show puts the state into the icon, the tooltip and the menu.
func (c *ctl) show() {
	c.mu.Lock()
	st, busy, ver := c.st, c.busy, c.version
	var crashes string
	if c.crashCount > 0 && c.crashDay == time.Now().Format("2006-01-02") {
		crashes = fmt.Sprintf("restarted after a crash at %s (%d today)", c.lastCrash.Format("15:04"), c.crashCount)
	}
	c.mu.Unlock()
	systray.SetIcon(c.icons[st])
	text := "Server: " + st.String()
	if st == stRunning && ver != "" {
		text += " (" + ver + ")"
	}
	tip := appTitle + " - " + text + "\n" + c.base
	if crashes != "" {
		tip += "\n" + crashes
		text += " - " + crashes
	}
	systray.SetTooltip(tip)
	c.mStatus.SetTitle(text)
	enable := func(m *systray.MenuItem, on bool) {
		if on {
			m.Enable()
		} else {
			m.Disable()
		}
	}
	enable(c.mOpen, st == stRunning)
	enable(c.mMonitor, st == stRunning)
	enable(c.mStart, !busy && st == stStopped)
	enable(c.mRestart, !busy && st != stStopped)
	enable(c.mStop, !busy && st != stStopped)
	enable(c.mStopQuit, !busy)
}

// up reports whether the server answers.
func (c *ctl) up() bool {
	resp, err := client.Get(c.base + "/api/server/health")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var h struct {
		Version string `json:"version"`
	}
	if resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&h) == nil {
		c.mu.Lock()
		c.version = h.Version
		c.mu.Unlock()
	}
	return true // any answer: the server is up
}

func (c *ctl) serverProcesses() []uint32 {
	return findProcessesAt(c.farmd)
}

// launch starts the server hidden, its console output into consoleDir.
func (c *ctl) launch() error {
	if _, err := os.Stat(c.farmd); err != nil {
		return fmt.Errorf("server program not found: %s", c.farmd)
	}
	dir := c.consoleDir()
	stdout, err := os.Create(filepath.Join(dir, "server.out.log"))
	if err != nil {
		return err
	}
	defer stdout.Close()
	stderr, err := os.Create(filepath.Join(dir, "server.err.log"))
	if err != nil {
		return err
	}
	defer stderr.Close()
	cmd := exec.Command(c.farmd, "-config", c.cfgPath)
	cmd.Dir = filepath.Dir(c.cfgPath)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := startHidden(cmd); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// start starts the server when asked (menu, tray start).
func (c *ctl) start() {
	c.mu.Lock()
	c.restarts = nil
	c.mu.Unlock()
	c.startServer(false)
}

// startServer starts the server and waits until it answers. After a crash
// (auto) a failure says nothing: the next check tries again, up to the
// restart limit. A failed start that was asked for is not retried.
func (c *ctl) startServer(auto bool) {
	c.mu.Lock()
	c.keepUp = true
	c.mu.Unlock()
	c.set(stStarting, true)
	if c.up() {
		c.set(stRunning, false)
		return
	}
	_ = os.Remove(filepath.Join(filepath.Dir(c.cfgPath), "farmchestra.stopped"))
	failed := func(msg string) {
		if !auto {
			c.mu.Lock()
			c.keepUp = false
			c.mu.Unlock()
		}
		c.set(stStopped, false)
		if !auto {
			tell(appTitle, msg)
		}
	}
	if err := c.launch(); err != nil {
		failed("The server did not start: " + err.Error())
		return
	}
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(time.Second)
		if c.up() {
			c.set(stRunning, false)
			return
		}
		if len(c.serverProcesses()) == 0 {
			failed("The server stopped right after the start.\n\n" + c.errTail())
			return
		}
	}
	c.mu.Lock()
	c.busy = false
	c.mu.Unlock()
	c.refresh()
}

// stop asks the server to stop cleanly; when it does not, it is ended.
func (c *ctl) stop() {
	c.mu.Lock()
	c.keepUp = false
	c.mu.Unlock()
	c.set(stStopping, true)
	resp, err := client.Post(c.base+"/api/server/stop", "application/json", strings.NewReader("{}"))
	asked := err == nil && resp.StatusCode == http.StatusOK
	if resp != nil {
		resp.Body.Close()
	}
	// A soft stop waits for the work under way (a print being sent, videos
	// being moved): wait as long as the server answers, and kill it only when
	// it has not answered for a while (or did not take the request).
	quiet := 2 * time.Second
	if asked {
		quiet = 30 * time.Second
	}
	lastAnswer := time.Now()
	for len(c.serverProcesses()) > 0 && time.Since(lastAnswer) < quiet {
		time.Sleep(300 * time.Millisecond)
		if asked && c.up() {
			lastAnswer = time.Now()
		}
	}
	for _, id := range c.serverProcesses() {
		_ = killProcess(id)
	}
	time.Sleep(500 * time.Millisecond)
	c.set(stStopped, false)
}

// stopEverything closes the other trays (so none starts the server again),
// then stops the server like the menu does, without a tray of its own.
func (c *ctl) stopEverything() {
	// Only this copy's tray and server: another copy of Farmchestra on the
	// computer (in another folder) keeps running.
	self := uint32(os.Getpid())
	if exe, err := os.Executable(); err == nil {
		for _, id := range findProcessesAt(exe) {
			if id != self {
				_ = killProcess(id)
			}
		}
	}
	if len(c.serverProcesses()) == 0 {
		return
	}
	resp, err := client.Post(c.base+"/api/server/stop", "application/json", strings.NewReader("{}"))
	asked := err == nil && resp.StatusCode == http.StatusOK
	if resp != nil {
		resp.Body.Close()
	}
	quiet := 2 * time.Second
	if asked {
		quiet = 30 * time.Second
	}
	lastAnswer := time.Now()
	for len(c.serverProcesses()) > 0 && time.Since(lastAnswer) < quiet {
		time.Sleep(300 * time.Millisecond)
		if asked && c.up() {
			lastAnswer = time.Now()
		}
	}
	for _, id := range c.serverProcesses() {
		_ = killProcess(id)
	}
}

func (c *ctl) restart() {
	c.stop()
	c.start()
}

// errTail is the end of the server's error output, for a failed start.
func (c *ctl) errTail() string {
	b, _ := os.ReadFile(filepath.Join(c.consoleDir(), "server.err.log"))
	if len(b) == 0 {
		b, _ = os.ReadFile(filepath.Join(c.consoleDir(), "server.out.log"))
	}
	s := strings.TrimSpace(string(b))
	if len(s) > 800 {
		s = "..." + s[len(s)-800:]
	}
	if s == "" {
		return "No output: see the logs folder."
	}
	return s
}

func (c *ctl) openLogs() {
	cfg, err := config.Load(c.cfgPath)
	if err != nil {
		tell(appTitle, err.Error())
		return
	}
	openShell(filepath.Join(cfg.DataDir, "logs"))
}

// consoleDir holds the server's console output and crash logs: next to the
// config file, never in the data folder (files held open there block moving
// it) and never next to the program (Program Files is not writable).
func (c *ctl) consoleDir() string {
	d := filepath.Join(filepath.Dir(c.cfgPath), "console")
	_ = os.MkdirAll(d, 0o755)
	return d
}

// winQuote puts a path in double quotes for a Windows command line
// (backslashes stay single; paths cannot hold double quotes).
func winQuote(s string) string { return `"` + s + `"` }
