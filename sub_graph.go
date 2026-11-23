package surgeon

import (
	"reflect"
)

var _ subGraph = structGraph{}
var _ subGraph = interfaceGraph{}
var _ subGraph = pointerGraph{}
var _ subGraph = emptyGraph{}

type subGraph interface {
	types() types
}

type emptyGraph struct{}

func (g emptyGraph) types() types { return nil }

type pointerGraph struct {
	t    reflect.Type
	deps types
	sub  subGraph
}

func (g pointerGraph) types() types {
	return append(g.deps, g.t)
}

type interfaceGraph struct {
	t    reflect.Type
	deps types
	sub  subGraph
}

func (g interfaceGraph) types() types {
	return append(g.deps, g.t)
}

type ctor struct {
	g            *graph
	s            builderStrategy
	visitedTypes []reflect.Type
}

func (c ctor) newInterfaceGraph(t reflect.Type, v reflect.Value) (types, subGraph) {
	res := interfaceGraph{t: t}
	if !v.IsZero() {
		e := v.Elem()
		res.deps, res.sub = c.g.buildTypeDependencies(e, c.s, c.visitedTypes)
	}
	return res.types(), res
}

func (c ctor) newPointerGraph(t reflect.Type, v reflect.Value) (types, subGraph) {
	res := pointerGraph{t: t}
	if !v.IsZero() {
		e := v.Elem()
		res.deps, res.sub = c.g.buildTypeDependencies(e, c.s, c.visitedTypes)
	} else {
		types := c.s.nilPointer(v, c.visitedTypes)
		return types, res
	}
	return res.types(), res
}

type structGraph struct{}

func (g structGraph) types() types { return nil }

func (ctor) newStructGraph(t reflect.Type, v reflect.Value) (types, subGraph) {
	return nil, structGraph{}
}
