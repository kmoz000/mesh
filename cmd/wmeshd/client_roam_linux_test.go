//go:build linux

package main

import "testing"

func TestClientBTMReadback(t *testing.T) {
	for _, v := range []string{"04004a02014000400001", "05000f00000000400040000000"} {
		if !clientSupportsBTM("flags=[AUTH][ASSOC][AUTHORIZED][MFP]\next_capab=" + v + "\n") {
			t.Fatal("lost observed BTM", v)
		}
	}
	for _, row := range []string{"", "ext_capab=0400", "ext_capab=040002", "ext_capab=xx", "ext_capab=04004a\next_capab=04004a"} {
		if clientSupportsBTM(row) {
			t.Fatal("accepted", row)
		}
	}
}
