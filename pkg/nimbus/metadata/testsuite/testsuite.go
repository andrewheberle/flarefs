package testsuite

import (
	"testing"

	"github.com/andrewheberle/flarefs/pkg/nimbus/metadata"
)

// RunTestManagerImplentation runs a set of standard tests against an implementation of Manager.
func RunTestManagerImplentation(t *testing.T, impl metadata.Manager) {
	t.Run("Missing Item", func(t *testing.T) {
		// Test cases for MethodA
		input := "missing.txt"
		_, found := impl.Has(input)
		if found {
			t.Errorf("Has(%q) got %t, want %t", input, found, false)
		}
	})
}
