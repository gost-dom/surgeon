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
	t   reflect.Type
	sub subGraph
}

func (g pointerGraph) types() types {
	if g.sub == nil {
		return types{g.t}
	}
	return append(g.sub.types(), g.t)
}

type interfaceGraph struct {
	t   reflect.Type
	sub subGraph
}

func (g interfaceGraph) types() types {
	if g.sub == nil {
		return types{g.t}
	}
	return append(g.sub.types(), g.t)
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
		_, res.sub = c.g.buildTypeDependencies(e, c.s, c.visitedTypes)
	}
	return res.types(), res
}

func (c ctor) newPointerGraph(t reflect.Type, v reflect.Value) (types, subGraph) {
	res := pointerGraph{t: t}
	if !v.IsZero() {
		e := v.Elem()
		_, res.sub = c.g.buildTypeDependencies(e, c.s, c.visitedTypes)
	} else {
		types := c.s.nilPointer(v, c.visitedTypes)
		return types, res
	}
	return res.types(), res
}

type structGraph struct {
	deps types
}

func (g structGraph) types() types { return g.deps }

func (c ctor) newStructGraph(t reflect.Type, v reflect.Value) (types, subGraph) {
	var res structGraph
	typeDependencies := newGraphDependency()
	for f, fieldValue := range c.g.inScopeFields(v) {
		fieldDependencies, _ := c.g.buildTypeDependencies(
			fieldValue,
			c.s,
			c.visitedTypes,
		)
		res.deps.append(fieldDependencies...)
		for _, depType := range fieldDependencies {
			typeDependencies.append(depType, f)
		}
	}
	c.g.dependencies.set(t, typeDependencies)
	res.deps.append(t)
	return res.types(), res
}
