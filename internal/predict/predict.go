package predict

// Predictor combines rule-based detection with the optional NN model.
// A failing rule has priority. A degrading rule is a minimum severity that
// an optional model may raise after it sees the full feature window.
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
//  3. A failing rule returns immediately.
//  4. If a model is loaded, run the NN and take the greater severity.
//  5. Without a model, return the rule verdict.
func (p *Predictor) Assess(ring []Observation) Assessment {
	n := len(ring)
	if n == 0 {
		return Assessment{} // healthy, no data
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

	return p.assessWithRules(ring, CheckRules(cur, prev, p.MaxTXRate))
}

// AssessMeasured keeps the V1 neural input but applies deterministic rate
// collapse to the full-width, presence-checked measurement.
func (p *Predictor) AssessMeasured(ring []Observation, txRate100Kbps uint32, hasTXRate bool, maxTXRate100Kbps uint32) Assessment {
	if len(ring) == 0 {
		return Assessment{}
	}
	cur := ring[len(ring)-1]
	if cur.TXRateKbps > p.MaxTXRate {
		p.MaxTXRate = cur.TXRateKbps
	}
	prev := cur
	if len(ring) >= 2 {
		prev = ring[len(ring)-2]
	}
	return p.assessWithRules(ring, CheckRulesWithTXRate(cur, prev, txRate100Kbps, hasTXRate, maxTXRate100Kbps))
}

func (p *Predictor) assessWithRules(ring []Observation, rules RuleResult) Assessment {
	a := Assessment{Rules: rules}

	if a.Rules.Severity == SeverityFailing {
		// A severe deterministic fault must not be hidden by the model.
		a.Class = a.Rules.Severity
		return a
	}

	a.Class = a.Rules.Severity
	if p.Model != nil {
		features := Extract(ring)
		a.Logits = p.Model.Forward(features)
		a.NNUsed = true
		if predicted := Argmax(a.Logits); predicted > a.Class {
			a.Class = predicted
		}
	}

	return a
}
