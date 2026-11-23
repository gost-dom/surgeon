package surgeon_test

import (
	"testing"

	"github.com/gost-dom/surgeon"
	"github.com/stretchr/testify/assert"
)

// Tests relating to builder capabilities of Surgeon

type AerClient1 struct {
	Aer Aer
}

type AerClient2 struct {
	Aer Aer
}

type TypeWithMultipleVersionsOfSameInterface struct {
	AerClient1 *AerClient1
	AerClient2 *AerClient2
}

type RootWithMultipleVersionsOfSameInterface struct {
	Type *TypeWithMultipleVersionsOfSameInterface
}

func TestBuildMultiplePathsToSameInterface(t *testing.T) {
	var root RootWithMultipleVersionsOfSameInterface
	surgeon.DiagnosticsMode = true
	g := surgeon.BuildGraph(
		&root,
		// surgeon.ScopeFunc(func(t reflect.Type) bool { return t != reflect.TypeFor[RealA]() }),
	)
	g = surgeon.Replace[Aer](g, RealA{})
	assert.NoError(t, g.Validate())
	assert.Equal(t, "Real A", g.Instance().Type.AerClient1.Aer.A())
	assert.Equal(t, "Real A", g.Instance().Type.AerClient2.Aer.A())
}
