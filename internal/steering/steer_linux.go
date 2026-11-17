//go:build linux

package steering

import "time"

// Commander is satisfied by hostapd.Conn (and by test doubles). It sends one
// command over the control socket and expects "OK" back.
type Commander interface {
	RequestOK(cmd string, timeout time.Duration) error
}

// Steer issues a BSS_TM_REQ to the hostapd interface behind conn, asking the
// station in req to transition. The command is built from req.Command().
func Steer(conn Commander, req Request) error {
	return conn.RequestOK(req.Command(), 3*time.Second)
}
