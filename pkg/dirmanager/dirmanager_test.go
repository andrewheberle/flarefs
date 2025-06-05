package dirmanager_test

import (
	"testing"

	"github.com/andrewheberle/flarefs/pkg/dirmanager"
	"github.com/andrewheberle/flarefs/pkg/dirmanager/testsuite"
)

func TestNewMemoryManager(t *testing.T) {
	impl := dirmanager.NewMemoryManager()
	testsuite.RunTestSuite(t, impl)
}
