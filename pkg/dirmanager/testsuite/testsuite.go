package testsuite

import (
	"testing"

	"github.com/andrewheberle/flarefs/pkg/chunked"
	"github.com/andrewheberle/flarefs/pkg/dirmanager"
)

// RunTestSuite runs a set of standard tests against an implementation of dirmanager.Manager
func RunTestSuite(t *testing.T, impl dirmanager.Manager) {
	t.Helper()

	t.Run("Root", func(t *testing.T) {
		name := "/"
		node, err := impl.Get(name)
		if err != nil {
			t.Errorf("Get(%q) got %q, want %s", name, err, "nil")
			return
		}

		if !node.IsDir() {
			t.Errorf("Get(%q).IsDir() got false, want true", name)
		}
	})

	t.Run("Create file", func(t *testing.T) {
		name := "/item"
		chunks := make([]chunked.Chunk, 0)
		err := impl.Create(name, chunks)
		if err != nil {
			t.Errorf("Create(%q, %v) got %v, want %s", name, chunks, err, "nil")
			return
		}
	})
}
