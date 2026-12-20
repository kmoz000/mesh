// control-peer is a one-exchange fixture for the vlab OpenWrt namespace B.
package main

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"syscall"
	"time"

	"wantasticmesh/internal/controller"
	"wantasticmesh/internal/ieee1905"
	"wantasticmesh/internal/transport"
	"wantasticmesh/internal/wmproto"
)

var group = [6]byte{3, 0x57, 0x4d, 0x53, 0x48, 1}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	host, err := os.Hostname()
	if err != nil || host != "wm-B" || len(os.Args) != 3 || (os.Args[1] != "test-client" && os.Args[1] != "b-outside") {
		return fmt.Errorf("expected the isolated vlab peer and its two fixture paths")
	}
	dst, err := net.ParseMAC(os.Args[2])
	if err != nil || len(dst) != 6 {
		return fmt.Errorf("invalid fixture destination")
	}
	tx, err := net.InterfaceByName(os.Args[1])
	if err != nil {
		return err
	}
	inside, err := net.InterfaceByName("test-client")
	if err != nil {
		return err
	}
	r, _, err := transport.ListenRawIface(transport.EtherType, inside.Index, transport.RawOptions{})
	if err != nil {
		return err
	}
	defer r.Close()
	if err = r.JoinMulticast(group, inside.Index); err != nil {
		return err
	}

	c, err := controller.New(wmproto.NetworkID{0x57, 0x4d, 0x53, 0x48, 1, 2, 3, 4}, wmproto.NodeID{0xc0, 15: 1}, nil)
	if err != nil {
		return err
	}
	id := wmproto.NodeID{0xa0, 15: 2}
	if err = c.AddAgent(id, 1, bytes.Repeat([]byte{0x6a}, 32)); err != nil {
		return err
	}
	query, err := nextVerdict(c, r, id, wmproto.VerdictProbe)
	if err != nil {
		return err
	}
	if len(query) <= 5 || query[5] != byte(wmproto.Query) {
		return fmt.Errorf("controller did not produce a probe Query")
	}
	w, err := transport.ListenRaw(transport.EtherType)
	if err != nil {
		return err
	}
	defer w.Close()
	target := transport.Addr{Ifindex: int32(tx.Index), MAC: [6]byte(dst)}
	if err = w.SendTo(target, query); err != nil {
		return err
	}

	d, err := transport.ListenRaw(ieee1905.EtherType)
	if err != nil {
		return err
	}
	defer d.Close()
	// A complete, single-fragment Topology Discovery from this interface.
	body := []byte{0, 0, 0, 0, 0, 1, 0, ieee1905.FlagLastFragment}
	for _, t := range []byte{ieee1905.TLVALMAC, ieee1905.TLVInterface} {
		body = append(body, t, 0, 6)
		body = append(body, tx.HardwareAddr...)
	}
	body = append(body, ieee1905.TLVEnd, 0, 0)
	target.MAC = [6]byte{1, 0x80, 0xc2, 0, 0, 0x13}
	if err = d.SendTo(target, body); err != nil {
		return err
	}
	fmt.Printf("sent=live_signed_query,topology_discovery interface=%s peer_al=%x\n", tx.Name, []byte(tx.HardwareAddr))
	if tx.Name == "test-client" {
		if _, err := nextVerdict(c, r, id, wmproto.VerdictPinned); err != nil {
			return err
		}
		fmt.Println("agent_echo=authenticated")
	}
	return nil
}

func nextVerdict(c *controller.Controller, r *transport.Raw, id wmproto.NodeID, want wmproto.Verdict) ([]byte, error) {
	var in, out [wmproto.MaxDatagram]byte
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); {
		n, _, _, _, err := r.Recv(in[:])
		if err == syscall.EAGAIN {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if err != 0 {
			return nil, err
		}
		sender, v, answer, e := c.HandleInbound(in[:n], out[:], time.Now())
		if e == nil && sender == id && v == want {
			return answer, nil
		}
	}
	return nil, fmt.Errorf("timed out waiting for controller verdict %v", want)
}
