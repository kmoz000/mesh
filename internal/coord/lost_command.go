package coord

import (
	"time"

	"wantasticmesh/internal/wmproto"
)

// LostCommandProof is derived only from an authenticated v3 Report from the
// same agent boot as the Ack. Its sequence must advance the agent's Ack-bound
// Report sequence, making that old Ack stale at the agent's directive gate.
// HighestAcceptedID is an explicit gate snapshot, never inferred from a
// missing outcome. The caller must pin the expected boots and exchange.
type LostCommandProof struct {
	Node              wmproto.NodeID
	AgentBoot         wmproto.BootID
	ControllerBoot    wmproto.BootID
	Exchange          wmproto.ExchangeID
	ReportSeq         uint64
	HighestAcceptedID uint64
	TrialActive       bool
	Present           bool
	SeenAt            time.Time
	Verified          bool
}

// LostCommandResolved releases a lost command only after a newer report proves
// it was never accepted and an independent fresh observation still sees the
// original parent. The boot and exchange arguments are pinned when issuing the
// Ack; report data cannot redefine the expected identity.
func LostCommandResolved(now time.Time, pending PendingParentSwitch, ackReportSeq uint64, proof LostCommandProof,
	agentBoot, controllerBoot wmproto.BootID, exchange wmproto.ExchangeID,
	applied map[wmproto.NodeID]AppliedParent, maxAge time.Duration) bool {
	if now.IsZero() || maxAge <= 0 || pending.ID == 0 || pending.Node == (wmproto.NodeID{}) ||
		pending.From == (wmproto.NodeID{}) || pending.To == (wmproto.NodeID{}) ||
		pending.IssuedAt.IsZero() || pending.IssuedAt.After(now) ||
		agentBoot == (wmproto.BootID{}) || controllerBoot == (wmproto.BootID{}) ||
		exchange == (wmproto.ExchangeID{}) || !proof.Verified || !proof.Present ||
		proof.Node != pending.Node || proof.AgentBoot != agentBoot ||
		proof.ControllerBoot != controllerBoot || proof.Exchange != exchange ||
		proof.ReportSeq <= ackReportSeq || ackReportSeq == 0 ||
		proof.HighestAcceptedID >= pending.ID || proof.TrialActive ||
		proof.SeenAt.IsZero() || !proof.SeenAt.After(pending.IssuedAt) ||
		proof.SeenAt.After(now) || now.Sub(proof.SeenAt) > maxAge {
		return false
	}
	cur, ok := applied[pending.Node]
	return ok && freshApplied(cur, now, maxAge) &&
		cur.SeenAt.After(pending.IssuedAt) && cur.Parent == pending.From
}
