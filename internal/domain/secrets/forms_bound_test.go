package secrets

import (
	"fmt"
	"strings"
	"testing"
)

// PEM text up to the size bound stays within the form bound, so a certificate
// chain is not refused.
func TestPEMTextUpToTheSizeBoundFitsTheFormBound(t *testing.T) {
	var chain strings.Builder
	for line := 0; chain.Len()+65 <= MaxSecretBytes; line++ {
		fmt.Fprintf(&chain, "%04d%s\n", line, strings.Repeat("A", 60))
	}
	if forms := Forms(chain.String()); len(forms) > MaxForms {
		t.Fatalf("%d forms exceed the bound %d", len(forms), MaxForms)
	}
}
