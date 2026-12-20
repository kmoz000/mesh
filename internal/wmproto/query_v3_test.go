package wmproto

import "testing"

func TestQueryV3ExactParentProofAndZeroAbsent(t *testing.T) {
	q := QueryBodyV3{QueryBody: QueryBody{AgentBoot: BootID{1}, AgentSeq: 4},
		HasParentProof: true, ParentBSSID: [6]byte{2, 1, 2, 3, 4, 5},
		StationMAC: [6]byte{2, 6, 7, 8, 9, 10}}
	body, err := AppendQueryV3(nil, &q)
	if err != nil || len(body) != QueryBodySizeV3 {
		t.Fatalf("append: %v len %d", err, len(body))
	}
	var got QueryBodyV3
	if err := ParseQueryV3(body, &got); err != nil || got != q {
		t.Fatalf("parse: %+v %v", got, err)
	}
	body[QueryBodySize] = 0
	if err := ParseQueryV3(body, &got); err != ErrBody {
		t.Fatalf("absent request with latent MAC accepted: %v", err)
	}
	q.HasParentProof = false
	if _, err := AppendQueryV3(nil, &q); err != ErrBody {
		t.Fatalf("latent MAC encoded: %v", err)
	}
}

func TestQueryV3RejectsMalformedProofIdentity(t *testing.T) {
	q := QueryBodyV3{QueryBody: QueryBody{AgentBoot: BootID{1}, AgentSeq: 4},
		HasParentProof: true, ParentBSSID: [6]byte{3, 1, 2, 3, 4, 5},
		StationMAC: [6]byte{2, 6, 7, 8, 9, 10}}
	if _, err := AppendQueryV3(nil, &q); err != ErrBody {
		t.Fatalf("multicast BSSID encoded: %v", err)
	}
}
