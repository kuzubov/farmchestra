package moonraker

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// The layer the printer reports is not always right: the Creality K2 counts
// every move up of the nozzle (124 of 63 layers). The file being printed says
// where each layer starts, and the printer reports its exact position in the
// file, so the layer is read from there.

// layerIndex is where the layers of one print file start.
type layerIndex struct {
	file    string
	starts  []int64 // byte offset of each layer's start marker
	loading bool
}

// layerMarkers start a new layer in G-code from OrcaSlicer, Bambu Studio,
// Creality Print and PrusaSlicer.
var layerMarkers = [][]byte{[]byte(";LAYER_CHANGE"), []byte("; CHANGE_LAYER")}

// readLayerStarts returns the byte offsets of the layer starts in G-code.
func readLayerStarts(r io.Reader) ([]int64, error) {
	br := bufio.NewReaderSize(r, 1<<16)
	var out []int64
	var pos int64
	for {
		line, err := br.ReadSlice('\n')
		if len(line) > 0 && line[0] == ';' {
			for _, m := range layerMarkers {
				if bytes.HasPrefix(line, m) {
					out = append(out, pos)
					break
				}
			}
		}
		pos += int64(len(line))
		switch err {
		case nil:
		case bufio.ErrBufferFull:
			// A very long line (a thumbnail, a settings block): skip the rest.
			for err == bufio.ErrBufferFull {
				line, err = br.ReadSlice('\n')
				pos += int64(len(line))
			}
			if err == io.EOF {
				return out, nil
			}
			if err != nil {
				return out, err
			}
		case io.EOF:
			return out, nil
		default:
			return out, err
		}
	}
}

// layerAt is the layer (1-based) that the position in the file is in; 0 before the first.
func layerAt(starts []int64, pos int64) int {
	return sort.Search(len(starts), func(i int) bool { return starts[i] > pos })
}

// fixLayers sets the layer from the position in the file once the file has
// been read; until then a layer past the last one is not shown. It starts
// reading a new print's file. Caller holds d.mu.
func (d *Driver) fixLayers(st *printer.Status) {
	if st.File == "" || (st.State != printer.StatePrinting && st.State != printer.StatePaused) {
		return
	}
	ix := &d.layers
	if ix.file == st.File && len(ix.starts) > 0 {
		pos := int64(getFloat(getMap(d.doc, "virtual_sdcard"), "file_position", -1))
		if pos >= 0 {
			st.Layer, st.TotalLayers = layerAt(ix.starts, pos), len(ix.starts)
			return
		}
	}
	if st.Layer > st.TotalLayers {
		st.Layer, st.TotalLayers = 0, 0
	}
	if ix.file != st.File && !ix.loading && d.host != "" {
		*ix = layerIndex{file: st.File, loading: true}
		go d.loadLayers(d.host, st.File)
	}
}

// loadLayers reads the print file from the printer and keeps its layer starts.
func (d *Driver) loadLayers(host, file string) {
	starts, err := d.fetchLayerStarts(host, file)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.layers.file != file {
		return // another print started meanwhile
	}
	d.layers.loading = false
	if err != nil {
		d.log.Warn("layers: read print file", "file", file, "err", err)
		return
	}
	d.layers.starts = starts
	d.log.Info("layers: read print file", "file", file, "layers", len(starts))
}

func (d *Driver) fetchLayerStarts(host, file string) ([]int64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	u := fmt.Sprintf("http://%s:%d/server/files/gcodes/%s", host, defaultPort,
		(&url.URL{Path: strings.TrimPrefix(file, "/")}).EscapedPath())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return readLayerStarts(resp.Body)
}
