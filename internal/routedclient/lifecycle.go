package routedclient

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"time"
)

// Role is the local half of a routed-client path. Each node owns only its
// local objects; a controller must coordinate the two halves separately.
type Role string

const (
	Root  Role = "root"
	Relay Role = "relay"
)

type Object uint8

const (
	ReturnRoute Object = iota
	OutboundRule
	InboundRule
)

type ObjectState uint8

const (
	Absent ObjectState = iota
	Owned
	Foreign
)

// Ops must report Foreign for a conflicting root route. Remove must match the
// owner's route protocol/metric or firewall comment and never remove by prefix
// or interface alone. It must work after a daemon restart.
type Ops interface {
	State(Plan, string, Object) (ObjectState, error)
	Add(Plan, string, Object) error
	Remove(Plan, string, Object) error
}

// IntentStore is durable ownership proof. Save must be atomic and completed
// before the first kernel mutation. Clear happens only after verified removal.
type IntentStore interface {
	Load() (Intent, bool, error)
	Save(Intent) error
	Clear() error
}

type Intent struct {
	Role  Role   `json:"role"`
	Owner string `json:"owner"`
	Plan  Plan   `json:"plan"`
}

type Manager struct {
	role   Role
	owner  string
	maxAge time.Duration
	ops    Ops
	store  IntentStore
}

var ownerName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,24}$`)
var ErrDrift = errors.New("routedclient: owned path drifted; withdrawn")
var ErrConflict = errors.New("routedclient: conflicting or foreign path object")

func NewManager(role Role, owner string, maxAge time.Duration, ops Ops, store IntentStore) (*Manager, error) {
	if (role != Root && role != Relay) || !ownerName.MatchString(owner) || maxAge <= 0 ||
		maxAge > time.Minute || ops == nil || store == nil {
		return nil, errors.New("routedclient: valid role, owner, bounded evidence age, ops and store required")
	}
	return &Manager{role: role, owner: owner, maxAge: maxAge, ops: ops, store: store}, nil
}

func (m *Manager) objects() []Object {
	if m.role == Root {
		return []Object{ReturnRoute}
	}
	return []Object{OutboundRule, InboundRule}
}

// Reconcile is opt-in. The caller must supply independent current evidence;
// desired configuration and a previous successful tick are not evidence. A
// stale or changed plan withdraws the local path and returns an error.
func (m *Manager) Reconcile(now time.Time, evidence Evidence) error {
	if m == nil {
		return errors.New("routedclient: nil manager")
	}
	plan, qualificationErr := Build(now, m.maxAge, evidence)
	prior, exists, err := m.store.Load()
	if err != nil {
		return fmt.Errorf("routedclient: read ownership: %w", err)
	}
	if qualificationErr != nil {
		if exists {
			return errors.Join(qualificationErr, m.withdraw(prior))
		}
		return qualificationErr
	}
	want := Intent{Role: m.role, Owner: m.owner, Plan: plan}
	if exists {
		if prior.Role != m.role || prior.Owner != m.owner || !reflect.DeepEqual(prior.Plan, plan) {
			return errors.Join(ErrDrift, m.withdraw(prior))
		}
		for _, object := range m.objects() {
			state, err := m.ops.State(plan, m.owner, object)
			if err != nil || state != Owned {
				return errors.Join(ErrDrift, err, m.withdraw(prior))
			}
		}
		return nil
	}
	for _, object := range m.objects() {
		state, err := m.ops.State(plan, m.owner, object)
		if err != nil {
			return err
		}
		if state != Absent {
			return ErrConflict
		}
	}
	if err := m.store.Save(want); err != nil {
		return fmt.Errorf("routedclient: save ownership intent: %w", err)
	}
	for _, object := range m.objects() {
		if err := m.ops.Add(plan, m.owner, object); err != nil {
			return errors.Join(fmt.Errorf("routedclient: add %d: %w", object, err), m.withdraw(want))
		}
		state, err := m.ops.State(plan, m.owner, object)
		if err != nil || state != Owned {
			return errors.Join(fmt.Errorf("routedclient: add %d not verified: state=%d err=%v", object, state, err), m.withdraw(want))
		}
	}
	return nil
}

// Withdraw removes only objects carrying this manager's exact owner tag.
func (m *Manager) Withdraw() error {
	if m == nil {
		return errors.New("routedclient: nil manager")
	}
	intent, exists, err := m.store.Load()
	if err != nil || !exists {
		return err
	}
	return m.withdraw(intent)
}

func (m *Manager) withdraw(intent Intent) error {
	if intent.Role != m.role || intent.Owner != m.owner {
		return ErrConflict // never delete another manager's objects
	}
	var failures []error
	objects := m.objects()
	for i := len(objects) - 1; i >= 0; i-- {
		object := objects[i]
		state, err := m.ops.State(intent.Plan, intent.Owner, object)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if state == Foreign {
			failures = append(failures, ErrConflict)
			continue
		}
		if state == Owned {
			if err := m.ops.Remove(intent.Plan, intent.Owner, object); err != nil {
				failures = append(failures, err)
				continue
			}
			if state, err = m.ops.State(intent.Plan, intent.Owner, object); err != nil || state != Absent {
				failures = append(failures, fmt.Errorf("routedclient: removal of %d unverified: state=%d err=%v", object, state, err))
			}
		}
	}
	if len(failures) != 0 {
		return errors.Join(failures...)
	}
	return m.store.Clear()
}
