package ptmp

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var ErrNoInterfaces = errors.New("ptmp: no hostapd AP interfaces found")

// Interface identifies one hostapd-controlled AP interface.
type Interface struct {
	Name   string
	Socket string
}

func wanted(name string, allow map[string]bool) bool {
	return len(allow) == 0 || allow[name]
}

// Discover finds AP control sockets without assuming ath*/wlan* naming.
func Discover(root string, names []string) ([]Interface, error) {
	if root == "" {
		root = "/"
	}
	allow := make(map[string]bool, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name != "" {
			allow[name] = true
		}
	}
	runDir := filepath.Join(root, "var", "run")
	dirs, err := os.ReadDir(runDir)
	if err != nil {
		return nil, err
	}
	var out []Interface
	found := make(map[string]bool)
	for _, dir := range dirs {
		if !dir.IsDir() || (dir.Name() != "hostapd" && !strings.HasPrefix(dir.Name(), "hostapd-")) {
			continue
		}
		base := filepath.Join(runDir, dir.Name())
		entries, readErr := os.ReadDir(base)
		if readErr != nil {
			continue
		}
		for _, ent := range entries {
			name := ent.Name()
			if !wanted(name, allow) || name == "global" || len(name) > 15 || strings.ContainsAny(name, " \t\r\n") {
				continue
			}
			info, infoErr := ent.Info()
			if infoErr != nil || info.Mode()&os.ModeSocket == 0 {
				continue
			}
			if found[name] {
				continue
			}
			found[name] = true
			out = append(out, Interface{Name: name, Socket: filepath.Join(base, name)})
		}
	}
	for name := range allow {
		if !found[name] {
			return nil, fmt.Errorf("ptmp: requested AP interface %q has no hostapd socket", name)
		}
	}
	if len(out) == 0 {
		return nil, ErrNoInterfaces
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
