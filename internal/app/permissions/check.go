package permissions

// What the report says about localhost for a check that loses its network.
const (
	LocalhostPrivate     = "private"
	LocalhostUnavailable = "unavailable"
)

// Check is what one test_command Gate is held to (F3.9f requirement 12): by its
// own confinement: required, by the node's enforced policy, or by both.
type Check struct {
	// Required says that the check has confinement: required.
	Required bool `json:"required"`
	// Held says that this machine can hold the limits below, so that the check
	// runs under them. A run whose check is not held does not start.
	Held bool `json:"held"`
	// Network, Writes and Credentials are the limits asked for.
	Network     bool `json:"network"`
	Writes      bool `json:"writes"`
	Credentials bool `json:"credentials"`
	// Localhost is set for a held check without a network.
	Localhost string `json:"localhost,omitempty"`
	// Code and Message say why the machine cannot hold the check; they are those
	// of the finding that would stop the run. A preview that had no answer in
	// time says so here, with W_CONFINEMENT_NOT_CHECKED, and lists no finding.
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

// SetCheck records check on the node with this ID, if the report lists it.
func (r *Report) SetCheck(nodeID string, check Check) {
	for i := range r.Nodes {
		if r.Nodes[i].ID == nodeID {
			r.Nodes[i].Check = &check
		}
	}
}
