package predict

// Predictor combines rule-based detection with the optional NN model.
// When rules fire, their severity takes precedence. The NN is consulted
// only when rules report healthy and a model is loaded.
type Predictor struct {
	Model     *MLP   // nil = rules-only mode (no weights loaded)
	MaxTXRate uint16 // max observed TX rate (100 kbps units) for normalization
}

// Assessment holds the combined prediction for one link.
type Assessment struct {
	Class  uint8      // 0=healthy, 1=degrading, 2=failing
	Rules  RuleResult // which deterministic rules fired
	NNUsed bool       // true if the NN was consulted
	Logits [3]int32   // raw NN output (zero if NN was not used)
}

// Assess evaluates link quality from a ring of observations.
// ring[len(ring)-1] is the newest sample.
//
// Flow:
//  1. Update MaxTXRate from the newest observation.
//  2. Run the rule-based detector on the two most recent samples.
//  3. If rules fire (severity > 0), return their verdict.
//  4. If a model is loaded and rules say healthy, run the NN.
//  5. The NN's argmax class is the final verdict.
func (p *Predictor) Assess(ring []Observation) Assessment {
	var a Assessment

	n := len(ring)
	if n == 0 {
		return a // healthy, no data
	}

	cur := ring[n-1]

	// Update running maximum TX rate.
	if cur.TXRateKbps > p.MaxTXRate {
		p.MaxTXRate = cur.TXRateKbps
	}

	// Determine the previous observation for rules.
	var prev Observation
	if n >= 2 {
		prev = ring[n-2]
	} else {
		prev = cur // single sample: previous = current (no deltas)
	}

	// Run rules.
	a.Rules = CheckRules(cur, prev, p.MaxTXRate)

	if a.Rules.Severity > 0 {
		// Rules fired — their severity is the verdict.
		a.Class = a.Rules.Severity
		return a
	}

	// Rules say healthy. Consult the NN if available.
	if p.Model != nil {
		features := Extract(ring)
		a.Logits = p.Model.Forward(features)
		a.NNUsed = true
		a.Class = Argmax(a.Logits)
	}

	return a
}
