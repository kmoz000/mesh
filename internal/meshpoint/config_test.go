package meshpoint

import (
	"strings"
	"testing"
)

func validConfig() Config {
	return Config{Phy: 2, IfName: "wmesh0", MeshID: "wantastic", SAEPassword: "secret", FrequencyMHz: 5745, Forwarding: true}
}

func TestMeshNetworkCommands(t *testing.T) {
	cmds := strings.Join(netCommands(validConfig(), "3"), "\n")
	for _, want := range []string{
		`SET_NETWORK 3 ssid "wantastic"`,
		"SET_NETWORK 3 mode 5",
		"SET_NETWORK 3 frequency 5745",
		"SET_NETWORK 3 key_mgmt SAE",
		"SET_NETWORK 3 ieee80211w 2",
		"SET_NETWORK 3 mesh_fwding 1",
		"ENABLE_NETWORK 3",
	} {
		if !strings.Contains(cmds, want) {
			t.Fatalf("missing %q in:\n%s", want, cmds)
		}
	}
}

func TestMeshValidationAndParsing(t *testing.T) {
	c := validConfig()
	if err := validate(c); err != nil {
		t.Fatal(err)
	}
	c.MeshID = strings.Repeat("x", 33)
	if err := validate(c); err == nil {
		t.Fatal("oversized mesh id accepted")
	}
	c = validConfig()
	c.IfName = "mesh 0"
	if err := validate(c); err == nil {
		t.Fatal("control-command injection in interface name accepted")
	}
	if networkID("17\n") != "17" || networkID("FAIL\n") != "" || networkID("1x") != "" {
		t.Fatal("network id parser accepted malformed reply")
	}
	if !statusActive("wpa_state=COMPLETED\nmode=mesh\n") {
		t.Fatal("active mesh status not recognized")
	}
}

func TestControlQuoteEscapes(t *testing.T) {
	if got := quoteControl(`a"b\c`); got != `"a\"b\\c"` {
		t.Fatalf("quoteControl=%q", got)
	}
}
