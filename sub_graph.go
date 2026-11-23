package surgeon

import (
	"maps"
	"reflect"
	"slices"
)

var _ subGraph = structGraph{}
var _ subGraph = pointerGraph{}
var _ subGraph = interfaceGraph{}
var _ subGraph = emptyGraph{}

type subGraph interface {
	types() types
	deps() graphDependencies
	replace(t reflect.Type, g subGraph, embed bool) (subGraph, bool)
	value() reflect.Value
	interfaces() typeset
}

type emptyGraph struct {
	v reflect.Value
	t reflect.Type
}

func (g emptyGraph) types() types            { return types{g.t} }
func (g emptyGraph) deps() graphDependencies { return graphDependencies{} }
func (g emptyGraph) interfaces() typeset     { return nil }
func (g emptyGraph) String() string          { return "empty" }
func (g emptyGraph) value() reflect.Value    { return g.v }

func (g emptyGraph) replace(
	_ reflect.Type,
	sg subGraph,
	_ bool,
) (subGraph, bool) {
	return sg, false
}

type interfaceGraph struct {
	t   reflect.Type
	v   reflect.Value
	sub subGraph
}

func (c ctor) newInterfaceGraph(t reflect.Type, v reflect.Value) subGraph {
	res := interfaceGraph{t: t, v: v}
	if !v.IsZero() {
		e := v.Elem()
		res.sub = c.g.buildTypeDependencies(e.Type(), e, c.visitedTypes)
	}
	return res
}

func (g interfaceGraph) interfaces() typeset {
	res := typeset{g.t: struct{}{}}
	if g.sub != nil {
		maps.Copy(res, g.sub.interfaces())
	}
	return res
}

func (g interfaceGraph) String() string       { return "interfaceGraph " + printType(g.t) }
func (g interfaceGraph) value() reflect.Value { return g.v }

func (g interfaceGraph) replace(t reflect.Type, v subGraph, _ bool) (subGraph, bool) {
	var modified bool
	if g.t == t {
		g.sub = v
		g.v = v.value()
		return g, false
	}

	g.sub, modified = g.sub.replace(t, v, false)
	g.v = g.sub.value().Convert(g.t)
	return g, modified
}

func (g interfaceGraph) types() types {
	if g.sub == nil {
		return types{g.t}
	}
	return append(g.sub.types(), g.t)
}

func (g interfaceGraph) deps() graphDependencies {
	if g.sub == nil {
		return graphDependencies{}
	}
	return g.sub.deps()
}

type pointerGraph struct {
	t   reflect.Type
	v   reflect.Value
	sub subGraph
}

func (g pointerGraph) interfaces() typeset { return g.sub.interfaces() }

func (g pointerGraph) String() string { return "pointerGraph " + printType(g.t) }

func (g pointerGraph) value() reflect.Value {
	return g.v
}

func (g pointerGraph) types() types {
	if g.sub == nil {
		return types{g.t}
	}
	return append(g.sub.types(), g.t)
}

func (g pointerGraph) deps() graphDependencies {
	if g.sub == nil {
		return graphDependencies{}
	}
	return g.sub.deps()
}

func (g pointerGraph) replace(t reflect.Type, sg subGraph, embed bool) (subGraph, bool) {
	if g.t == t {
		g.v = sg.value()
		g.sub = sg
		return g, false
	}
	var modified bool
	g.sub, modified = g.sub.replace(t, sg, embed)
	g.v = reflect.New(g.t.Elem())
	reflect.Indirect(g.v).Set(g.sub.value())
	return g, modified
}

type ctor struct {
	g            *graph
	visitedTypes []reflect.Type
}

func (c ctor) newPointerGraph(t reflect.Type, v reflect.Value) subGraph {
	res := pointerGraph{t: t, v: v}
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
	res.sub = c.g.buildTypeDependencies(e.Type(), e, c.visitedTypes)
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
	v      reflect.Value
	fields []structFieldGraph
}

func (g structGraph) interfaces() typeset {
	res := make(typeset)
	for _, f := range g.fields {
		maps.Copy(res, f.interfaces())
	}
	return res
}

type structFieldGraph struct {
	t        reflect.Type
	field    reflect.StructField
	subGraph subGraph
}

func (g structFieldGraph) interfaces() typeset {
	return g.subGraph.interfaces()
}

func (g structFieldGraph) replace(
	objCopy reflect.Value,
	t reflect.Type,
	sg subGraph,
) structFieldGraph {
	if g.field.Type == t {
		g.subGraph = sg
	} else {
		g.subGraph, _ = g.subGraph.replace(t, sg, g.field.Anonymous)
	}
	objCopy.FieldByIndex(g.field.Index).Set(g.subGraph.value())
	return g
}

func (g structGraph) value() reflect.Value { return g.v }
func (g structGraph) String() string       { return "Struct: " + printType(g.t) }

func (g structGraph) types() types {
	res := types{g.t}
	for _, f := range g.fields {
		res = append(res, f.subGraph.types()...)
	}
	return res
}

func (g structGraph) deps() graphDependencies {
	deps := newGraphDependencies()
	typeDeps := newGraphDependency()
	for _, f := range g.fields {
		deps.merge(f.subGraph.deps())
		for _, t := range f.subGraph.types() {
			typeDeps.append(t, f.field)
		}
	}
	deps.set(g.t, typeDeps)
	return deps
}

func (g structGraph) replace(t reflect.Type, v subGraph, embed bool) (subGraph, bool) {
	var modified bool
	res := g
	res.fields = slices.Clone(res.fields)

	objCopyPtr := reflect.New(g.t)
	objCopy := reflect.Indirect(objCopyPtr)
	objCopy.Set(g.v)
	for i, f := range res.fields {
		if slices.Contains(f.subGraph.types(), t) {
			res.fields[i] = f.replace(objCopy, t, v)
			modified = true
		}
	}
	res.v = objCopy
	if modified && !embed {
		if i, ok := objCopyPtr.Interface().(Initer); ok {
			i.Init()
		}
	}
	return res, modified
}

func (c ctor) newStructGraph(t reflect.Type, v reflect.Value) subGraph {
	res := structGraph{t: t, v: v}
	typeDependencies := newGraphDependency()
	for f, fieldValue := range c.g.inScopeFields(v) {
		subGraph := c.g.buildTypeDependencies(
			fieldValue.Type(), fieldValue,
			c.visitedTypes,
		)
		res.fields = append(res.fields, structFieldGraph{t, f, subGraph})
		for _, depType := range subGraph.types() {
			typeDependencies.append(depType, f)
		}
	}
	// c.g.dependencies.set(t, typeDependencies)
	return res
}
