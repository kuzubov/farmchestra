package launch

import (
	"bufio"
	"fmt"
	"io"
	"regexp"
	"strconv"

	"github.com/kuzubov/farmchestra/internal/printer"
)

// Creality printers with a CFS take tool N (T0, T1, ...) from CFS slot N+1 of
// box 1, slot 1 of box 2 is T4, and so on. A file sliced for filament 1 in
// slot 1 is sent with its tool numbers changed to the slots that hold the
// matching filament, so spools never have to be moved around.

// toolRe matches a tool change line: "T0", "T3 ; comment".
var toolRe = regexp.MustCompile(`^T(\d+)(\s*(;.*)?)$`)

// cfsTool is the tool number of a CFS slot.
func cfsTool(t *printer.TrayRef) int { return t.Unit*4 + t.Slot }

// ToolMap gives the new tool number for each filament (index = filament - 1);
// nil when nothing changes.
func ToolMap(mapping []*printer.TrayRef) map[int]int {
	out := map[int]int{}
	changed := false
	for i, t := range mapping {
		if t == nil || t.Unit < 0 {
			continue
		}
		out[i] = cfsTool(t)
		changed = changed || out[i] != i
	}
	if !changed {
		return nil
	}
	return out
}

// RemapTools copies G-code from r to w with the tool changes renumbered.
// It returns how many lines were changed.
func RemapTools(w io.Writer, r io.Reader, tools map[int]int) (int, error) {
	br := bufio.NewReaderSize(r, 1<<20)
	bw := bufio.NewWriterSize(w, 1<<20)
	n := 0
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			body, eol := line, ""
			for len(body) > 0 && (body[len(body)-1] == '\n' || body[len(body)-1] == '\r') {
				eol = body[len(body)-1:] + eol
				body = body[:len(body)-1]
			}
			if m := toolRe.FindStringSubmatch(body); m != nil {
				if from, perr := strconv.Atoi(m[1]); perr == nil {
					if to, ok := tools[from]; ok && to != from {
						body = fmt.Sprintf("T%d%s", to, m[2])
						n++
					}
				}
			}
			if _, werr := bw.WriteString(body + eol); werr != nil {
				return n, werr
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return n, err
		}
	}
	return n, bw.Flush()
}
