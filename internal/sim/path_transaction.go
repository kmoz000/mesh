package sim

import (
	"errors"
	"time"

	"wantasticmesh/internal/coord"
	"wantasticmesh/internal/pathtelemetry"
	"wantasticmesh/internal/wmproto"
)

// PathTransactionSim is a deterministic, device-free model of one serialized
// parent change. It exercises the real planner, scheduler, v3 wire codec and
// directive replay gate. Association and forwarding are explicit test events;
// no radio, route, credential or wall clock is touched.
type PathTransactionSim struct {
	Root, Node  wmproto.NodeID
	Now         time.Time
	Applied     map[wmproto.NodeID]coord.AppliedParent
	LocalParent wmproto.NodeID
	BSS         map[wmproto.NodeID]PathSimBSS
	Policy      coord.SwitchSchedulePolicy

	ControllerBoot wmproto.BootID
	AgentBoot      wmproto.BootID
	Exchange       wmproto.ExchangeID
	Gate           wmproto.DirectiveGate

	controllerCodec *wmproto.Codec
	agentCodec      *wmproto.Codec
	controllerSeq   uint64
	agentSeq        uint64
	nextID          uint64
	pending         *coord.PendingParentSwitch
	trial           *pathSimTrial
	outcome         wmproto.PathOutcome
	lastOutcome     *coord.ParentSwitchOutcome
	lastReportSeq   uint64
	ackBoundSeq     uint64
	lastProof       *coord.LostCommandProof
}

type PathSimBSS struct {
	BSSID        [6]byte
	Radio        uint8
	FrequencyMHz uint16
}

type PathTransactionConfig struct {
	Root, Node, CurrentParent wmproto.NodeID
	Now                       time.Time
	Applied                   map[wmproto.NodeID]coord.AppliedParent
	BSS                       map[wmproto.NodeID]PathSimBSS
	Policy                    coord.SwitchSchedulePolicy
}

type pathSimTrial struct {
	from, to   wmproto.NodeID
	deadline   time.Time
	associated bool
}

var (
	ErrPathSimState   = errors.New("sim: invalid path transaction state")
	ErrPathSimExpired = errors.New("sim: path transaction deadline expired")
)

var pathSimNetwork = wmproto.NetworkID{'P', 'A', 'T', 'H', 'S', 'I', 'M', '1'}

// NewPathTransactionSim creates a reproducible virtual-time session. The fixed
// test key is deliberately synthetic and must never be used on a device.
func NewPathTransactionSim(c PathTransactionConfig) (*PathTransactionSim, error) {
	if c.Root == (wmproto.NodeID{}) || c.Node == (wmproto.NodeID{}) ||
		c.Node == c.Root || c.CurrentParent == (wmproto.NodeID{}) ||
		c.Now.IsZero() || c.Policy.MaxAge <= 0 ||
		c.Policy.TrialTimeout <= 0 || c.Policy.TrialTimeout > time.Minute {
		return nil, ErrPathSimState
	}
	var key [wmproto.KeySize]byte
	for i := range key {
		key[i] = byte(i + 1)
	}
	controllerCodec, err := wmproto.NewCodec(pathSimNetwork, 7, key[:])
	if err != nil {
		return nil, err
	}
	agentCodec, err := wmproto.NewCodec(pathSimNetwork, 7, key[:])
	if err != nil {
		return nil, err
	}
	var session [wmproto.KeySize]byte
	for i := range session {
		session[i] = byte(255 - i)
	}
	controllerCodec.SetSession(session)
	agentCodec.SetSession(session)
	a := make(map[wmproto.NodeID]coord.AppliedParent, len(c.Applied))
	for id, state := range c.Applied {
		a[id] = state
	}
	bss := make(map[wmproto.NodeID]PathSimBSS, len(c.BSS))
	for id, identity := range c.BSS {
		bss[id] = identity
	}
	return &PathTransactionSim{
		Root: c.Root, Node: c.Node, Now: c.Now, Applied: a,
		LocalParent: c.CurrentParent, BSS: bss, Policy: c.Policy,
		ControllerBoot: wmproto.BootID{1}, AgentBoot: wmproto.BootID{2},
		Exchange:        wmproto.ExchangeID{3},
		controllerCodec: controllerCodec, agentCodec: agentCodec,
		controllerSeq: 20, agentSeq: 7, nextID: 1,
	}, nil
}

// Pending returns the current transaction without giving callers a mutable
// pointer to the scheduler's state.
func (s *PathTransactionSim) Pending() (coord.PendingParentSwitch, bool) {
	if s.pending == nil {
		return coord.PendingParentSwitch{}, false
	}
	return *s.pending, true
}

// Propose computes fresh parent choices and asks the applied-tree scheduler
// for the next safe single-node transaction. A pending or timed-out trial
// remains a barrier until its outcome is reconciled.
func (s *PathTransactionSim) Propose(edges []coord.PathEdge) coord.ScheduleStatus {
	if s == nil {
		return coord.ScheduleInvalidInput
	}
	current := make(map[wmproto.NodeID]coord.ParentState, len(s.Applied))
	for id, state := range s.Applied {
		current[id] = coord.ParentState{Parent: state.Parent, SwitchedAt: state.SwitchedAt}
	}
	choices := coord.PlanParents(s.Root, s.Now, edges, current,
		coord.ParentPolicy{MaxAge: s.Policy.MaxAge, MinGain: 1, HoldDown: s.Policy.HoldDown})
	intent, status := coord.NextParentSwitch(s.Root, s.Now, s.Now, choices, edges,
		s.Applied, s.pending, s.nextID, s.Policy)
	if status == coord.ScheduleReady {
		if intent.Node != s.Node {
			return coord.ScheduleNoEligibleProposal
		}
		s.pending = &intent
		s.nextID++
	}
	return status
}

// IssueAck encodes an authenticated v3 Ack for the pending directive. Calling
// it again models a controller retransmission with a new nonce and the same
// directive ID. Dropping the returned bytes models a lost command.
func (s *PathTransactionSim) IssueAck() ([]byte, error) {
	if s == nil || s.pending == nil {
		return nil, ErrPathSimState
	}
	identity, ok := s.BSS[s.pending.To]
	if !ok {
		return nil, ErrPathSimState
	}
	seconds := uint16((s.Policy.TrialTimeout + time.Second - 1) / time.Second)
	a := wmproto.AckBodyV3{
		AckBody:      wmproto.AckBody{AgentBoot: s.AgentBoot, ReportSeq: s.agentSeq},
		HasDirective: true,
		Directive: wmproto.PathDirective{
			ID: s.pending.ID, TargetNode: s.pending.To, TargetBSSID: identity.BSSID,
			Radio: identity.Radio, FrequencyMHz: identity.FrequencyMHz, TrialSeconds: seconds,
		},
	}
	body, err := wmproto.AppendAckV3(nil, &a)
	if err != nil {
		return nil, err
	}
	s.controllerSeq++
	s.ackBoundSeq = s.agentSeq
	h := wmproto.Header{Type: wmproto.Ack, Network: pathSimNetwork, Sender: s.Root,
		Boot: s.ControllerBoot, Exchange: s.Exchange, Sequence: s.controllerSeq, KeyID: 7}
	var wire [wmproto.MaxDatagram]byte
	n, err := s.controllerCodec.EncodeV3(wire[:], h, body, wmproto.MaxVersion)
	if err != nil {
		return nil, err
	}
	return append([]byte(nil), wire[:n]...), nil
}

// DeliverAck authenticates, parses and replay-checks one Ack datagram. It
// begins a virtual local trial only after exact target identity is validated.
func (s *PathTransactionSim) DeliverAck(wire []byte) error {
	if s == nil {
		return ErrPathSimState
	}
	h, body, err := s.agentCodec.Decode(wire, s.Root)
	if err != nil {
		return err
	}
	var a wmproto.AckBodyV3
	if err := wmproto.ParseAckV3(body, &a); err != nil {
		return err
	}
	d, err := s.Gate.Accept(h, a, s.AgentBoot, s.agentSeq, s.Exchange)
	if err != nil {
		return err
	}
	if s.pending == nil || s.trial != nil || d.ID != s.pending.ID ||
		d.TargetNode != s.pending.To ||
		d.TrialSeconds == 0 || s.Now.After(s.pending.Deadline) {
		return ErrPathSimState
	}
	identity, ok := s.BSS[d.TargetNode]
	if !ok || identity.BSSID != d.TargetBSSID ||
		identity.Radio != d.Radio || identity.FrequencyMHz != d.FrequencyMHz {
		return ErrPathSimState
	}
	s.trial = &pathSimTrial{from: s.LocalParent, to: d.TargetNode,
		deadline: s.Now.Add(time.Duration(d.TrialSeconds) * time.Second)}
	return nil
}

// Associate models the agent's own STA reaching the target BSSID. It is not
// a forwarding success and cannot commit the trial by itself.
func (s *PathTransactionSim) Associate() error {
	if s == nil || s.trial == nil || !s.Now.Before(s.trial.deadline) {
		return ErrPathSimExpired
	}
	s.LocalParent = s.trial.to
	s.trial.associated = true
	return nil
}

// VerifyForwarding models an independent source-bound data-path check. A
// positive result commits only an associated trial before its deadline.
func (s *PathTransactionSim) VerifyForwarding(ok bool) error {
	if s == nil || s.trial == nil || !s.Now.Before(s.trial.deadline) {
		return ErrPathSimExpired
	}
	if !ok {
		return nil
	}
	if !s.trial.associated {
		return ErrPathSimState
	}
	s.outcome = wmproto.PathOutcome{ID: s.pending.ID, Status: wmproto.PathOutcomeApplied,
		ObservedBSSID: s.BSS[s.trial.to].BSSID}
	s.trial = nil
	return nil
}

// Advance moves virtual time. An uncommitted trial restores the old parent at
// its local deadline even if the controller is disconnected.
func (s *PathTransactionSim) Advance(to time.Time) error {
	if s == nil || to.Before(s.Now) {
		return ErrPathSimState
	}
	s.Now = to
	if s.trial != nil && !to.Before(s.trial.deadline) {
		s.LocalParent = s.trial.from
		s.outcome = wmproto.PathOutcome{ID: s.pending.ID, Status: wmproto.PathOutcomeRolledBack,
			ObservedBSSID: s.BSS[s.trial.from].BSSID}
		s.trial = nil
	}
	return nil
}

// ObserveApplied supplies an independent observation of the current parent.
// It deliberately does not infer applied state from a self-reported outcome.
func (s *PathTransactionSim) ObserveApplied(parent wmproto.NodeID, verified bool) {
	if s == nil {
		return
	}
	state := s.Applied[s.Node]
	if state.Parent != parent {
		state.SwitchedAt = s.Now
	}
	state.Parent, state.SeenAt, state.Verified = parent, s.Now, verified
	s.Applied[s.Node] = state
	s.reconcile()
}

// IssueOutcomeReport emits the latest local outcome in an authenticated v3
// Report. A duplicate report can be delivered twice; a retransmission uses a
// new Report sequence while retaining the same outcome ID.
func (s *PathTransactionSim) IssueOutcomeReport() ([]byte, error) {
	if s == nil || s.outcome == (wmproto.PathOutcome{}) {
		return nil, ErrPathSimState
	}
	return s.IssueStateReport()
}

// IssueStateReport advances the agent Report sequence and carries an explicit
// directive-gate snapshot even when there is no outcome. A dropped wire still
// advances the local Ack binding, so an older Ack is rejected on arrival.
func (s *PathTransactionSim) IssueStateReport() ([]byte, error) {
	if s == nil {
		return nil, ErrPathSimState
	}
	rb := wmproto.ReportBody{Outcome: s.outcome}
	extras, err := pathtelemetry.Append(nil, pathtelemetry.Extras{DirectiveState: pathtelemetry.DirectiveState{
		Present: true, HighestAcceptedID: s.Gate.LastID, TrialActive: s.trial != nil,
	}})
	if err != nil {
		return nil, err
	}
	rb.NumExtras = copy(rb.Extras[:], extras)
	body, err := wmproto.AppendReportV3(nil, &rb)
	if err != nil {
		return nil, err
	}
	s.agentSeq++
	h := wmproto.Header{Type: wmproto.Report, Network: pathSimNetwork,
		Sender: s.Node, Boot: s.AgentBoot, Exchange: s.Exchange,
		Sequence: s.agentSeq, LeaseSeconds: wmproto.ReportLease, KeyID: 7}
	var wire [wmproto.MaxDatagram]byte
	n, err := s.agentCodec.EncodeV3(wire[:], h, body, wmproto.MaxVersion)
	if err != nil {
		return nil, err
	}
	return append([]byte(nil), wire[:n]...), nil
}

// DeliverOutcomeReport authenticates and parses the Report, rejects replayed
// sequences, and maps the observed BSSID back to an unambiguous trusted node.
func (s *PathTransactionSim) DeliverOutcomeReport(wire []byte) error {
	return s.DeliverStateReport(wire)
}

// DeliverStateReport accepts only a new authenticated same-boot report. A
// state snapshot can prove a command was never accepted; an outcome still
// requires independent applied-state evidence before reconciliation.
func (s *PathTransactionSim) DeliverStateReport(wire []byte) error {
	if s == nil {
		return ErrPathSimState
	}
	h, body, err := s.controllerCodec.Decode(wire, s.Node)
	if err != nil {
		return err
	}
	if h.Type != wmproto.Report || h.WireVersion != wmproto.MaxVersion ||
		h.Boot != s.AgentBoot || h.Exchange != s.Exchange ||
		h.Sequence <= s.lastReportSeq {
		return wmproto.ErrReplay
	}
	var rb wmproto.ReportBody
	if err := wmproto.ParseReport(body, &rb, h.WireVersion); err != nil {
		return err
	}
	var extras pathtelemetry.Extras
	if err := pathtelemetry.Parse(rb.Extras[:rb.NumExtras], &extras); err != nil {
		return err
	}
	s.lastReportSeq = h.Sequence
	if extras.DirectiveState.Present {
		s.lastProof = &coord.LostCommandProof{Node: s.Node, AgentBoot: h.Boot,
			ControllerBoot: s.ControllerBoot, Exchange: h.Exchange,
			ReportSeq:         h.Sequence,
			HighestAcceptedID: extras.DirectiveState.HighestAcceptedID,
			TrialActive:       extras.DirectiveState.TrialActive, Present: true,
			SeenAt: s.Now, Verified: true}
	}
	if rb.Outcome.ID == 0 {
		s.reconcile()
		return nil
	}
	if rb.Outcome.Status != wmproto.PathOutcomeApplied &&
		rb.Outcome.Status != wmproto.PathOutcomeRolledBack {
		return ErrPathSimState
	}
	var parent wmproto.NodeID
	for id, identity := range s.BSS {
		if identity.BSSID == rb.Outcome.ObservedBSSID {
			if parent != (wmproto.NodeID{}) {
				return ErrPathSimState // ambiguous BSSID owner
			}
			parent = id
		}
	}
	if parent == (wmproto.NodeID{}) {
		return ErrPathSimState
	}
	s.lastOutcome = &coord.ParentSwitchOutcome{
		ID: rb.Outcome.ID, Node: s.Node, ObservedParent: parent,
		SeenAt: s.Now, Verified: true,
	}
	s.reconcile()
	return nil
}

func (s *PathTransactionSim) reconcile() {
	if s.pending == nil {
		return
	}
	resolved := s.lastOutcome != nil && coord.ParentSwitchResolved(s.Now, *s.pending, *s.lastOutcome, s.Applied, s.Policy.MaxAge)
	if !resolved && s.lastProof != nil {
		resolved = coord.LostCommandResolved(s.Now, *s.pending, s.ackBoundSeq, *s.lastProof,
			s.AgentBoot, s.ControllerBoot, s.Exchange, s.Applied, s.Policy.MaxAge)
	}
	if resolved {
		s.pending = nil
		s.lastOutcome = nil
		s.lastProof = nil
	}
}
