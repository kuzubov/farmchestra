// Package camera shows what the printer cameras see: a single snapshot
// (one JPEG, for a busy network) or a live view (MJPEG that a browser shows
// in an <img>, until it closes the connection).
//
// Sources, found per printer:
//   - Bambu H2/X1 series: RTSPS on port 322 (H.264), decoded with ffmpeg.
//   - Bambu A/P series: a TLS stream of JPEG frames on port 6000.
//   - Klipper (Creality): the webcams Moonraker lists (snapshot and MJPEG URLs),
//     or else the WebRTC camera of the K2 series (port 8000), decoded with ffmpeg.
//
// A printer with a chamber light that is off gets it switched on while its
// camera is read, and off again afterwards (see lights.go).
//
// The access code is part of the RTSP URL given to ffmpeg; it is never logged.
package camera

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// Errors of camera access.
var (
	ErrNoCamera = errors.New("no camera the farm can show was found on this printer")
	ErrNoFFmpeg = errors.New("ffmpeg is not installed on the server (needed for this camera)")
	ErrBusy     = errors.New("too many live views are open: close one first")
	ErrNotFound = errors.New("printer not found")
)

// Configs gives the connection details of a printer.
type Configs interface {
	Config(id string) (printer.Config, bool)
}

// Source kinds.
const (
	kindRTSP = "rtsps"      // Bambu port 322
	kindJPEG = "bambu-jpeg" // Bambu port 6000
	kindHTTP = "http"       // Moonraker webcam URLs
	kindRTC  = "creality"   // Creality K2 WebRTC (port 8000)
)

type source struct {
	kind     string
	snapshot string // http: snapshot URL
	stream   string // http: MJPEG stream URL
	host     string // printer address the source was found at
	at       time.Time
}

type shot struct {
	jpeg []byte
	at   time.Time
}

// MaxLive is how many live views may be open at once (each costs a decoder
// on the server and bandwidth on the printer); the camera wall shows up to
// this many printers live.
const MaxLive = 8

// shotFresh is how long a snapshot is served again to other viewers.
const shotFresh = 2 * time.Second

// Manager reads the printer cameras.
type Manager struct {
	log     *slog.Logger
	ffmpeg  string
	configs Configs

	lights Lights // nil = do not touch the lights

	mu      sync.Mutex
	sources map[string]source
	shots   map[string]shot
	live    int
	shotMu  map[string]*sync.Mutex // one snapshot at a time per printer
	lit     map[string]*lightUse
	feeds   map[string]*feed // port 6000 camera readers
	opts    LiveOptions
}

// LiveOptions is how the live view of decoded cameras (RTSP, WebRTC) is made:
// at most Width pixels wide (0 = as the camera sends it), FPS frames a second.
// Cameras that send pictures themselves (Bambu port 6000, Moonraker MJPEG)
// are passed on as they come.
type LiveOptions struct {
	Width int `json:"width"`
	FPS   int `json:"fps"`
}

// DefaultLive is the live view unless set otherwise.
var DefaultLive = LiveOptions{Width: 1280, FPS: 8}

// Valid widths and frame rates of the live view.
var (
	LiveWidths = []int{640, 960, 1280, 1920, 0}
	maxFPS     = 30
)

// Check tells whether the options can be used.
func (o LiveOptions) Check() error {
	ok := false
	for _, w := range LiveWidths {
		ok = ok || w == o.Width
	}
	if !ok {
		return fmt.Errorf("width must be one of %v (0 = as the camera sends it)", LiveWidths)
	}
	if o.FPS < 1 || o.FPS > maxFPS {
		return fmt.Errorf("frames a second must be 1 to %d", maxFPS)
	}
	return nil
}

// SetLive sets how live views are made from now on.
func (m *Manager) SetLive(o LiveOptions) error {
	if err := o.Check(); err != nil {
		return err
	}
	m.mu.Lock()
	m.opts = o
	m.mu.Unlock()
	return nil
}

// Live options in use.
func (m *Manager) LiveOptions() LiveOptions {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.opts
}

// New creates the camera manager; ffmpeg is the path of ffmpeg ("" = none).
// lights (may be nil) lets the manager light the chamber while it reads a camera.
func New(log *slog.Logger, ffmpeg string, configs Configs, lights Lights) *Manager {
	return &Manager{log: log, ffmpeg: ffmpeg, configs: configs, lights: lights, sources: map[string]source{},
		shots: map[string]shot{}, shotMu: map[string]*sync.Mutex{}, lit: map[string]*lightUse{}, feeds: map[string]*feed{}, opts: DefaultLive}
}

// FindFFmpeg returns the configured ffmpeg, or the one on PATH or in the usual
// install folders; "" when there is none.
func FindFFmpeg(configured string) string {
	if configured != "" {
		if _, err := os.Stat(configured); err == nil {
			return configured
		}
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p
	}
	var dirs []string
	if d := os.Getenv("LOCALAPPDATA"); d != "" {
		dirs = append(dirs, filepath.Join(d, "Programs", "ffmpeg", "bin"))
	}
	pf := os.Getenv("ProgramFiles")
	if pf == "" {
		pf = `C:\Program Files`
	}
	dirs = append(dirs, filepath.Join(pf, "ffmpeg", "bin"), `C:\ffmpeg\bin`)
	for _, d := range dirs {
		p := filepath.Join(d, "ffmpeg.exe")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// FFmpeg is the ffmpeg in use ("" = none).
func (m *Manager) FFmpeg() string { return m.ffmpeg }

func reachable(ctx context.Context, host string, port int) bool {
	d := net.Dialer{Timeout: 2 * time.Second}
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, fmt.Sprint(port)))
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// sourceOf finds (and remembers for a while) how to read a printer's camera.
func (m *Manager) sourceOf(ctx context.Context, cfg printer.Config) (source, error) {
	m.mu.Lock()
	s, ok := m.sources[cfg.ID]
	m.mu.Unlock()
	if ok && s.host == cfg.Host && time.Since(s.at) < 10*time.Minute {
		return s, nil
	}
	switch {
	case cfg.Brand == "bambu" && reachable(ctx, cfg.Host, 322):
		s = source{kind: kindRTSP}
	case cfg.Brand == "bambu" && reachable(ctx, cfg.Host, 6000):
		s = source{kind: kindJPEG}
	case cfg.Brand == "klipper":
		var err error
		if s, err = moonrakerWebcam(ctx, cfg.Host); err != nil {
			if !reachable(ctx, cfg.Host, 8000) {
				return source{}, err
			}
			s = source{kind: kindRTC, stream: crealityURL(cfg.Host)}
		}
	default:
		return source{}, ErrNoCamera
	}
	s.host, s.at = cfg.Host, time.Now()
	m.mu.Lock()
	m.sources[cfg.ID] = s
	m.mu.Unlock()
	return s, nil
}

// moonrakerWebcam reads the first webcam Moonraker knows.
func moonrakerWebcam(ctx context.Context, host string) (source, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://%s:7125/server/webcams/list", host), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return source{}, fmt.Errorf("%w (%v)", ErrNoCamera, err)
	}
	defer resp.Body.Close()
	var body struct {
		Result struct {
			Webcams []struct {
				Name        string `json:"name"`
				Enabled     *bool  `json:"enabled"`
				SnapshotURL string `json:"snapshot_url"`
				StreamURL   string `json:"stream_url"`
			} `json:"webcams"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return source{}, fmt.Errorf("%w (%v)", ErrNoCamera, err)
	}
	base := &url.URL{Scheme: "http", Host: host, Path: "/"}
	abs := func(u string) string {
		if u == "" {
			return ""
		}
		r, err := base.Parse(u)
		if err != nil {
			return ""
		}
		return r.String()
	}
	for _, w := range body.Result.Webcams {
		if w.Enabled != nil && !*w.Enabled {
			continue
		}
		s := source{kind: kindHTTP, snapshot: abs(w.SnapshotURL), stream: abs(w.StreamURL)}
		if s.snapshot != "" || s.stream != "" {
			return s, nil
		}
	}
	return source{}, ErrNoCamera
}

func (m *Manager) config(id string) (printer.Config, error) {
	cfg, ok := m.configs.Config(id)
	if !ok {
		return cfg, ErrNotFound
	}
	return cfg, nil
}

func rtspURL(cfg printer.Config) string {
	u := url.URL{Scheme: "rtsps", User: url.UserPassword("bblp", cfg.AccessCode), Host: cfg.Host + ":322",
		Path: "/streaming/live/1"}
	return u.String()
}

// scrub removes the access code from a message.
func scrub(msg string, cfg printer.Config) string {
	if cfg.AccessCode == "" {
		return msg
	}
	return strings.ReplaceAll(msg, cfg.AccessCode, "***")
}

// Snapshot returns one JPEG from the printer's camera (shared with other
// viewers for a moment, so many open pages do not load the printer).
func (m *Manager) Snapshot(ctx context.Context, id string) ([]byte, time.Time, error) {
	m.mu.Lock()
	lock := m.shotMu[id]
	if lock == nil {
		lock = &sync.Mutex{}
		m.shotMu[id] = lock
	}
	m.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()
	m.mu.Lock()
	if s, ok := m.shots[id]; ok && time.Since(s.at) < shotFresh {
		m.mu.Unlock()
		return s.jpeg, s.at, nil
	}
	m.mu.Unlock()

	cfg, err := m.config(id)
	if err != nil {
		return nil, time.Time{}, err
	}
	src, err := m.sourceOf(ctx, cfg)
	if err != nil {
		return nil, time.Time{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	release := m.useLight(ctx, id)
	defer release()
	var jpeg []byte
	switch src.kind {
	case kindRTSP, kindRTC:
		jpeg, err = m.ffmpegSnapshot(ctx, cfg, src)
	case kindJPEG:
		jpeg, err = m.feedSnapshot(ctx, cfg)
	case kindHTTP:
		jpeg, err = httpSnapshot(ctx, src)
	}
	if err == nil && len(jpeg) == 0 {
		err = errors.New("the camera sent no picture")
	}
	if err != nil {
		m.forget(id)
		return nil, time.Time{}, err
	}
	at := time.Now()
	m.mu.Lock()
	m.shots[id] = shot{jpeg: jpeg, at: at}
	m.mu.Unlock()
	return jpeg, at, nil
}

// FreshSnapshot is Snapshot without the picture shared a moment ago: the
// picture is taken now (after the bed or the light has just changed).
func (m *Manager) FreshSnapshot(ctx context.Context, id string) ([]byte, time.Time, error) {
	m.mu.Lock()
	delete(m.shots, id)
	m.mu.Unlock()
	return m.Snapshot(ctx, id)
}

// forget drops the remembered source after a failure, so it is looked up again.
func (m *Manager) forget(id string) {
	m.mu.Lock()
	delete(m.sources, id)
	m.mu.Unlock()
}

// ffmpegInput is the ffmpeg input of a decoded camera; for WebRTC the video
// comes on stdin, fed by the returned function (nil otherwise).
func ffmpegInput(cfg printer.Config, src source) ([]string, func(context.Context, io.WriteCloser)) {
	if src.kind == kindRTC {
		feed := func(ctx context.Context, w io.WriteCloser) {
			_ = crealityH264(ctx, src.stream, w)
			w.Close()
		}
		return []string{"-fflags", "nobuffer", "-flags", "low_delay", "-use_wallclock_as_timestamps", "1",
			"-f", "h264", "-i", "pipe:0"}, feed
	}
	return []string{"-rtsp_transport", "tcp", "-tls_verify", "0", "-i", rtspURL(cfg)}, nil
}

// ffmpegCmd prepares ffmpeg reading the camera; start the feed (if any) with
// the returned function after cmd.Start.
func (m *Manager) ffmpegCmd(ctx context.Context, cfg printer.Config, src source, output ...string) (*exec.Cmd, func(), error) {
	in, feed := ffmpegInput(cfg, src)
	args := append([]string{"-hide_banner", "-loglevel", "error"}, in...)
	cmd := exec.CommandContext(ctx, m.ffmpeg, append(args, output...)...)
	hideWindow(cmd)
	start := func() {}
	if feed != nil {
		w, err := cmd.StdinPipe()
		if err != nil {
			return nil, nil, err
		}
		start = func() { go feed(ctx, w) }
	}
	return cmd, start, nil
}

func (m *Manager) ffmpegSnapshot(ctx context.Context, cfg printer.Config, src source) ([]byte, error) {
	if m.ffmpeg == "" {
		return nil, ErrNoFFmpeg
	}
	cmd, feed, err := m.ffmpegCmd(ctx, cfg, src, "-frames:v", "1", "-q:v", "3", "-f", "image2", "-c:v", "mjpeg", "pipe:1")
	if err != nil {
		return nil, err
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	feed()
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("camera: no picture in time")
		}
		return nil, fmt.Errorf("camera: %s", scrub(strings.TrimSpace(lastLine(errb.String(), err.Error())), cfg))
	}
	return out.Bytes(), nil
}

func lastLine(s, fallback string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	lines := strings.Split(s, "\n")
	return lines[len(lines)-1]
}

func httpSnapshot(ctx context.Context, src source) ([]byte, error) {
	if src.snapshot == "" {
		return nil, ErrNoCamera
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, src.snapshot, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("camera: %s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 20<<20))
}

// readJPEGStream reads the JPEG frames of a Bambu A/P series camera (port 6000)
// and hands each to fn until fn returns false or ctx ends.
func readJPEGStream(ctx context.Context, cfg printer.Config, fn func([]byte) bool) error {
	// The camera is slow to answer, more so right after an earlier connection.
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: 12 * time.Second},
		Config: &tls.Config{InsecureSkipVerify: true}} //nolint:gosec // the printer has a self-signed certificate
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(cfg.Host, "6000"))
	if err != nil {
		return fmt.Errorf("camera: %v", err)
	}
	defer c.Close()
	go func() {
		<-ctx.Done()
		c.Close()
	}()
	auth := make([]byte, 80)
	binary.LittleEndian.PutUint32(auth[0:], 0x40)
	binary.LittleEndian.PutUint32(auth[4:], 0x3000)
	copy(auth[16:48], "bblp")
	copy(auth[48:80], cfg.AccessCode)
	if _, err := c.Write(auth); err != nil {
		return fmt.Errorf("camera: %v", err)
	}
	head := make([]byte, 16)
	for {
		if _, err := io.ReadFull(c, head); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("camera: %v", err)
		}
		n := binary.LittleEndian.Uint32(head[0:4])
		if n == 0 || n > 8<<20 {
			return errors.New("camera: bad frame")
		}
		frame := make([]byte, n)
		if _, err := io.ReadFull(c, frame); err != nil {
			return fmt.Errorf("camera: %v", err)
		}
		if len(frame) < 4 || frame[0] != 0xFF || frame[1] != 0xD8 {
			return errors.New("camera: the printer did not send a picture (wrong access code?)")
		}
		if !fn(frame) {
			return nil
		}
	}
}

// Live writes a live view of the printer's camera to w as MJPEG
// (multipart/x-mixed-replace) until ctx ends (the viewer closes it).
func (m *Manager) Live(ctx context.Context, id string, w http.ResponseWriter) error {
	cfg, err := m.config(id)
	if err != nil {
		return err
	}
	src, err := m.sourceOf(ctx, cfg)
	if err != nil {
		return err
	}
	if (src.kind == kindRTSP || src.kind == kindRTC) && m.ffmpeg == "" {
		return ErrNoFFmpeg
	}
	m.mu.Lock()
	if m.live >= MaxLive {
		m.mu.Unlock()
		return ErrBusy
	}
	m.live++
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.live--
		m.mu.Unlock()
	}()
	m.log.Info("camera live view", "printer", id, "source", src.kind)
	defer m.log.Info("camera live view closed", "printer", id)
	release := m.useLight(ctx, id)
	defer release()

	switch src.kind {
	case kindRTSP, kindRTC:
		return m.ffmpegLive(ctx, cfg, src, w)
	case kindJPEG:
		return m.feedLive(ctx, cfg, w)
	default:
		return proxyStream(ctx, src, w)
	}
}

const boundary = "frame"

// mjpeg writes JPEG frames as a multipart/x-mixed-replace stream.
type mjpeg struct {
	w  http.ResponseWriter
	mw *multipart.Writer
}

func newMJPEG(w http.ResponseWriter) *mjpeg {
	mw := multipart.NewWriter(w)
	_ = mw.SetBoundary(boundary)
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary="+boundary)
	w.Header().Set("Cache-Control", "no-store")
	return &mjpeg{w: w, mw: mw}
}

func (m *mjpeg) frame(jpeg []byte) error {
	h := textproto.MIMEHeader{}
	h.Set("Content-Type", "image/jpeg")
	h.Set("Content-Length", fmt.Sprint(len(jpeg)))
	part, err := m.mw.CreatePart(h)
	if err != nil {
		return err
	}
	if _, err := part.Write(jpeg); err != nil {
		return err
	}
	if f, ok := m.w.(http.Flusher); ok {
		f.Flush()
	}
	return nil
}

// ffmpegLive decodes the camera video and writes it as MJPEG, as the live
// options say (frames a second, width).
func (m *Manager) ffmpegLive(ctx context.Context, cfg printer.Config, src source, w http.ResponseWriter) error {
	o := m.LiveOptions()
	// FPS is a ceiling: frames are dropped above it, never repeated below it
	// (the K2 camera sends about 13 a second).
	out := []string{"-an", "-fpsmax", fmt.Sprint(o.FPS)}
	if o.Width > 0 {
		out = append(out, "-vf", fmt.Sprintf("scale='min(%d,iw)':-2", o.Width))
	}
	out = append(out, "-q:v", "5", "-f", "mpjpeg", "-boundary_tag", boundary, "pipe:1")
	cmd, feed, err := m.ffmpegCmd(ctx, cfg, src, out...)
	if err != nil {
		return err
	}
	var errb bytes.Buffer
	cmd.Stderr = &errb
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	feed()
	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary="+boundary)
	w.Header().Set("Cache-Control", "no-store")
	buf := make([]byte, 64<<10)
	wrote := false
	for {
		n, rerr := stdout.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				break // the viewer went away
			}
			wrote = true
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
		if rerr != nil {
			break
		}
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if !wrote && ctx.Err() == nil {
		return fmt.Errorf("camera: %s", scrub(lastLine(errb.String(), "no picture"), cfg))
	}
	return nil
}

// proxyStream passes a Moonraker MJPEG stream through.
func proxyStream(ctx context.Context, src source, w http.ResponseWriter) error {
	if src.stream == "" {
		return ErrNoCamera
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, src.stream, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	ct := resp.Header.Get("Content-Type")
	if mt, _, _ := mime.ParseMediaType(ct); resp.StatusCode != http.StatusOK || !strings.HasPrefix(mt, "multipart/") {
		return fmt.Errorf("%w: the camera stream is not MJPEG (%s)", ErrNoCamera, ct)
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-store")
	buf := make([]byte, 64<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return nil
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
		if rerr != nil {
			return nil
		}
	}
}
