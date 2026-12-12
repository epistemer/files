package filestest_test

import (
	"testing"

	"github.com/epistemer/files"
	"github.com/epistemer/files/filestest"
)

func TestMemory(t *testing.T) {
	filestest.TestStore(t, func(*testing.T) files.Store { return filestest.NewMemory() })
}
