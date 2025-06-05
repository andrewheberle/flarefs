package testsuite

import (
	"errors"
	"testing"

	"github.com/andrewheberle/flarefs/pkg/nimbus/registry"
)

// RunTestSuite runs a set of standard tests against an implementation of Registry.
func RunTestSuite(t *testing.T, impl registry.Registry) {
	t.Helper()

	t.Run("Root", func(t *testing.T) {
		input := "/"
		if _, err := impl.Get(input); err != nil {
			t.Errorf("Get(%q) got %q, want %s", input, err, "nil")
			return
		}
	})

	t.Run("Missing Path", func(t *testing.T) {
		input := "/missing"
		if _, err := impl.Get(input); !errors.Is(err, registry.ErrNotFound) {
			t.Errorf("Get(%q) got %q, want %q", input, err, registry.ErrNotFound)
		}
	})

	t.Run("Create / directory", func(t *testing.T) {
		input := "/"
		if err := impl.Create(input); !errors.Is(err, registry.ErrExists) {
			t.Errorf("Create(%q) got %q, want %q", input, err, registry.ErrExists)
		}
	})

	t.Run("Add /missing directory", func(t *testing.T) {
		input := "/missing"
		if err := impl.Create(input); err != nil {
			t.Errorf("Create(%q) got %q, want %s", input, err, "nil")
			return
		}
	})

	t.Run("Add /second directory", func(t *testing.T) {
		input := "/second"
		if err := impl.Create(input); err != nil {
			t.Errorf("Create(%q) got %q, want %s", input, err, "nil")
			return
		}
	})

	t.Run("Add /missing/subdir directory", func(t *testing.T) {
		input := "/missing/subdir"
		if err := impl.Create(input); err != nil {
			t.Errorf("Create(%q) got %q, want %s", input, err, "nil")
			return
		}
	})

	t.Run("Newly created path", func(t *testing.T) {
		input := "/missing"
		if _, err := impl.Get(input); err != nil {
			t.Errorf("Get(%q) got %q, want %s", input, err, "nil")
		}
	})

	t.Run("Newly created subdir", func(t *testing.T) {
		input := "/missing/subdir"
		if _, err := impl.Get(input); err != nil {
			t.Errorf("Get(%q) got %q, want %s", input, err, "nil")
		}
	})

	t.Run("Missing parent path", func(t *testing.T) {
		input := "/missinginvalid/child"
		if err := impl.Create(input); !errors.Is(err, registry.ErrParentNotFound) {
			t.Errorf("Get(%q) got %q, want %q", input, err, registry.ErrParentNotFound)
		}
	})

	t.Run("Delete missing", func(t *testing.T) {
		input := "/anothermissing"
		if err := impl.Delete(input); !errors.Is(err, registry.ErrNotFound) {
			t.Errorf("Get(%q) got %q, want %q", input, err, registry.ErrNotFound)
		}
	})

	t.Run("Delete dir with subdir", func(t *testing.T) {
		input := "/missing"
		if err := impl.Delete(input); err != nil {
			t.Errorf("Delete(%q) got %q, want %s", input, err, "nil")
		}
	})

	t.Run("Newly deleted subdir", func(t *testing.T) {
		input := "/missing/subdir"
		if _, err := impl.Get(input); !errors.Is(err, registry.ErrNotFound) {
			t.Errorf("Get(%q) got %q, want %q", input, err, registry.ErrNotFound)
		}
	})

	t.Run("Get remaining path", func(t *testing.T) {
		input := "/second"
		if _, err := impl.Get(input); err != nil {
			t.Errorf("Get(%q) got %q, want %s", input, err, "nil")
		}
	})

	// ... and so on for all methods and expected behaviors
}
