package pass

// SecurityEvidence records a source-grounded review verdict. The schema defines its three shapes.
type SecurityEvidence struct {
	Verdict    string            `json:"verdict"`
	Likelihood string            `json:"likelihood,omitempty"`
	Impact     string            `json:"impact,omitempty"`
	Severity   string            `json:"severity,omitempty"`
	Boundary   *SecurityBoundary `json:"boundary,omitempty"`
	UnseenFact string            `json:"unseen_fact,omitempty"`
	OwnerCheck string            `json:"owner_check,omitempty"`
	Reason     string            `json:"reason,omitempty"`
}

type SecurityBoundary struct {
	Actor            string `json:"actor"`
	Input            string `json:"input"`
	Control          string `json:"control"`
	BoundaryCrossed  string `json:"boundary_crossed"`
	AffectedResource string `json:"affected_resource"`
	Result           string `json:"result"`
}

// SecurityPriority projects a validated security evidence level to the P scale.
func SecurityPriority(level string) string {
	switch level {
	case "critical":
		return "P0"
	case "high":
		return "P1"
	case "medium":
		return "P2"
	case "low", "informational":
		return "P3"
	default:
		return ""
	}
}
