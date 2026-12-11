package datadir

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// Listing is one level of the server's folder tree, for picking a folder.
type Listing struct {
	Path    string   `json:"path"`   // "" = the list of disks (Windows) or "/"
	Parent  string   `json:"parent"` // "" at the top
	Folders []string `json:"folders"`
}

// Browse lists the sub-folders of path; an empty path lists the disks.
func Browse(path string) (Listing, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		if runtime.GOOS == "windows" {
			out := Listing{Folders: []string{}}
			for c := 'A'; c <= 'Z'; c++ {
				d := string(c) + `:\`
				if _, err := os.Stat(d); err == nil {
					out.Folders = append(out.Folders, d)
				}
			}
			return out, nil
		}
		path = "/"
	}
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" && len(path) == 2 && path[1] == ':' {
		path += `\`
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return Listing{}, err
	}
	out := Listing{Path: path, Folders: []string{}}
	if parent := filepath.Dir(path); parent != path {
		out.Parent = parent
	} else if runtime.GOOS == "windows" {
		out.Parent = "" // a disk root: up goes to the disk list
	}
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "$") {
			continue
		}
		if runtime.GOOS == "windows" && (strings.EqualFold(name, "System Volume Information") || strings.EqualFold(name, "Recovery")) {
			continue
		}
		out.Folders = append(out.Folders, name)
	}
	sort.Slice(out.Folders, func(i, j int) bool { return strings.ToLower(out.Folders[i]) < strings.ToLower(out.Folders[j]) })
	return out, nil
}
