package routedclient

import (
	"errors"
	"net/netip"
	"testing"
	"time"
)

type memoryStore struct {
	intent Intent
	has    bool
	fail   bool
}

func (s *memoryStore) Load() (Intent, bool, error) { return s.intent, s.has, nil }
func (s *memoryStore) Save(i Intent) error {
	if s.fail {
		return errors.New("disk failure")
	}
	s.intent, s.has = i, true
	return nil
}
func (s *memoryStore) Clear() error { s.has = false; return nil }

type memoryOps struct {
	states       map[Object]ObjectState
	failAdd      Object
	failAfterAdd bool
	adds, dels   []Object
}

func (o *memoryOps) State(_ Plan, _ string, object Object) (ObjectState, error) {
	return o.states[object], nil
}
func (o *memoryOps) Add(_ Plan, _ string, object Object) error {
	o.adds = append(o.adds, object)
	if object == o.failAdd && !o.failAfterAdd {
		return errors.New("add failure")
	}
	o.states[object] = Owned
	if object == o.failAdd && o.failAfterAdd {
		return errors.New("add reported failure after mutation")
	}
	return nil
}
func (o *memoryOps) Remove(_ Plan, _ string, object Object) error {
	o.dels = append(o.dels, object)
	o.states[object] = Absent
	return nil
}

func newLifecycleTest(t *testing.T, role Role) (*Manager, *memoryOps, *memoryStore, time.Time, Evidence) {
	t.Helper()
	store := &memoryStore{}
	ops := &memoryOps{states: map[Object]ObjectState{}, failAdd: 255}
	m, err := NewManager(role, "node42", 3*time.Second, ops, store)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 29, 16, 0, 0, 0, time.UTC)
	return m, ops, store, now, fixture(now)
}

func TestLifecycleEnableIdempotentAndStaleWithdraw(t *testing.T) {
	for _, role := range []Role{Root, Relay} {
		t.Run(string(role), func(t *testing.T) {
			m, ops, store, now, evidence := newLifecycleTest(t, role)
			if err := m.Reconcile(now, evidence); err != nil {
				t.Fatal(err)
			}
			count := len(ops.adds)
			if count != len(m.objects()) || !store.has {
				t.Fatalf("not installed: %+v %+v", ops, store)
			}
			if err := m.Reconcile(now, evidence); err != nil || len(ops.adds) != count {
				t.Fatalf("idempotent readback: %v %+v", err, ops.adds)
			}
			if err := m.Reconcile(now.Add(4*time.Second), evidence); !errors.Is(err, ErrUnqualified) {
				t.Fatalf("stale evidence: %v", err)
			}
			if store.has || len(ops.dels) != count {
				t.Fatalf("stale path remained: %+v %+v", ops, store)
			}
		})
	}
}

func TestLifecycleRollbackPartialMutationAndForeignOwnership(t *testing.T) {
	m, ops, store, now, evidence := newLifecycleTest(t, Relay)
	ops.failAdd, ops.failAfterAdd = InboundRule, true
	if err := m.Reconcile(now, evidence); err == nil {
		t.Fatal("partial mutation accepted")
	}
	if store.has || ops.states[OutboundRule] != Absent || ops.states[InboundRule] != Absent {
		t.Fatalf("rollback incomplete: %+v %+v", ops, store)
	}
	ops.failAdd = 255
	ops.states[InboundRule] = Foreign
	if err := m.Reconcile(now, evidence); !errors.Is(err, ErrConflict) || len(ops.adds) != 2 {
		t.Fatalf("foreign rule not rejected before mutation: %v %+v", err, ops)
	}
}

func TestLifecycleDriftAndChangedPlanWithdraw(t *testing.T) {
	m, ops, store, now, evidence := newLifecycleTest(t, Root)
	if err := m.Reconcile(now, evidence); err != nil {
		t.Fatal(err)
	}
	ops.states[ReturnRoute] = Absent
	if err := m.Reconcile(now, evidence); !errors.Is(err, ErrDrift) || store.has {
		t.Fatalf("missing owned route did not fail closed: %v", err)
	}
	if err := m.Reconcile(now, evidence); err != nil {
		t.Fatal(err)
	}
	evidence.RelayLAN = netip.MustParsePrefix("192.168.202.0/24")
	evidence.RelayDHCPServes = evidence.RelayLAN
	evidence.RelayGateway = netip.MustParseAddr("192.168.202.1")
	if err := m.Reconcile(now, evidence); !errors.Is(err, ErrDrift) || store.has || ops.states[ReturnRoute] != Absent {
		t.Fatalf("changed plan did not withdraw: %v %+v", err, ops)
	}
}

func TestLifecycleStoreFailureAndWrongOwner(t *testing.T) {
	m, ops, store, now, evidence := newLifecycleTest(t, Root)
	store.fail = true
	if err := m.Reconcile(now, evidence); err == nil || len(ops.adds) != 0 {
		t.Fatalf("mutated without durable intent: %v", err)
	}
	store.fail = false
	store.intent, store.has = Intent{Role: Root, Owner: "someoneelse"}, true
	if err := m.Withdraw(); !errors.Is(err, ErrConflict) || len(ops.dels) != 0 {
		t.Fatalf("removed foreign ownership: %v", err)
	}
}
