package main

import (
	"fmt"
	"os"

	"wantasticmesh/internal/nl80211"
)

func main() {
	c, err := nl80211.Open()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	flags, err := c.WiphyFeatures(2)
	c.Close()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	const vifTxPower = 1 << 9
	fmt.Printf("wiphy=2 feature_flags=0x%08x NL80211_FEATURE_VIF_TXPOWER=0x%08x advertised=%t\n", flags, vifTxPower, flags&vifTxPower != 0)
}
