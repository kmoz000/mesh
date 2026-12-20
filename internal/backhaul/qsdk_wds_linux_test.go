//go:build linux

package backhaul

import (
	"strings"
	"testing"
)

func TestQSDKBackhaulSTARequiresOwnedRoleReadback(t *testing.T) {
	for _, bad := range []string{"", "get_map", "get_wds", "get_MapBSSType"} {
		calls := 0
		run := func(tool string, args ...string) (string, error) {
			calls++
			if args[0] != "teststa" || ((tool == "driver") != strings.Contains(args[1], "wds")) {
				t.Fatalf("wrong station/tool: %s %v", tool, args)
			}
			if len(args) == 3 {
				return "", nil
			}
			n := "1"
			if args[1] == "get_MapBSSType" {
				n = "128"
			}
			if args[1] == bad {
				n = "0"
			}
			return "teststa  " + args[1] + ":" + n, nil
		}
		err := configureQSDKBackhaulSTA("teststa", "driver", "mesh", run)
		if (err == nil) != (bad == "") || (bad == "" && calls != 6) {
			t.Fatalf("incorrect acceptance for %q after %d calls: %v", bad, calls, err)
		}
	}
}
