package memory_test

import (
	"testing"

	"github.com/andrewheberle/flarefs/pkg/memory"
	"github.com/andrewheberle/flarefs/pkg/nimbus/registry/testsuite"
)

func TestMemoryRegistry(t *testing.T) {
	impl, _ := memory.NewMemoryPathRegistry()

	testsuite.RunTestSuite(t, impl)
}
