package backhaul

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestProtectedFTSAEPairFromHwsimBSS(t *testing.T) {
	source, err := os.ReadFile("testdata/hwsim-ft-source.bss")
	if err != nil {
		t.Fatal(err)
	}
	target, err := os.ReadFile("testdata/hwsim-ft-target.bss")
	if err != nil {
		t.Fatal(err)
	}
	a := [6]byte{2, 0, 0, 0, 0, 0}
	b := [6]byte{2, 0, 0, 0, 1, 0}
	s, q := string(source), string(target)
	valid := func(source, target string) bool {
		return ProtectedFTSAEPair(source, target, a, b, "vlab-roam", 2*time.Minute)
	}
	if !valid(s, q) {
		t.Fatal("rejected real FT-SAE/PMF/MDIE BSS pair")
	}
	for name, detail := range map[string]string{
		"other mobility domain": strings.ReplaceAll(q, "36034d5300", "36034d5400"),
		"SAE instead of FT-SAE": strings.ReplaceAll(q, "000fac09", "000fac08"),
		"PMF optional":          strings.ReplaceAll(q, "000fac09cc00", "000fac098000"),
		"stale BSS":             strings.Replace(q, "age=", "age=9999\nignored=", 1),
		"wrong BSSID":           strings.Replace(q, "bssid=02:00:00:00:01:00", "bssid=02:00:00:00:03:00", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if valid(s, detail) {
				t.Fatal("accepted incompatible target")
			}
		})
	}
}
