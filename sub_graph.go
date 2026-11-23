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

func (c ctor) newInterfaceGraph(t reflect.Type, v reflect.Value) subGraph {
	res := interfaceGraph{t: t}
	if !v.IsZero() {
		e := v.Elem()
		_, res.sub = c.g.buildTypeDependencies(e, c.s, c.visitedTypes)
	}
	return res
}

func (c ctor) newPointerGraph(t reflect.Type, v reflect.Value) subGraph {
	res := pointerGraph{t: t}
	isZero := v.IsZero()
	if isZero {
		if existing, ok := c.g.values[t]; ok {
			v.Set(existing.value)
			c.g.values[t] = graphValue{v, false}
		} else {
			v.Set(reflect.New(t.Elem()))
		}
	}
	e := v.Elem()
	_, res.sub = c.g.buildTypeDependencies(e, c.s, c.visitedTypes)
	if isZero {
		if init, ok := v.Interface().(Initer); ok && !c.g.values[t].initialized {
			init.Init()
		}
		c.g.values[t] = graphValue{v, true}
	}
	return res
}

type structGraph struct {
	t      reflect.Type
	fields []structFieldGraph
}

type structFieldGraph struct {
	field    reflect.StructField
	subGraph subGraph
}

func (g structGraph) types() types {
	res := types{g.t}
	for _, f := range g.fields {
		res = append(res, f.subGraph.types()...)
	}
	return res
}

func (c ctor) newStructGraph(t reflect.Type, v reflect.Value) subGraph {
	res := structGraph{t: t}
	typeDependencies := newGraphDependency()
	for f, fieldValue := range c.g.inScopeFields(v) {
		_, subGraph := c.g.buildTypeDependencies(
			fieldValue,
			c.s,
			c.visitedTypes,
		)
		res.fields = append(res.fields, structFieldGraph{f, subGraph})
		for _, depType := range subGraph.types() {
			typeDependencies.append(depType, f)
		}
	}
	c.g.dependencies.set(t, typeDependencies)
	return res
}
