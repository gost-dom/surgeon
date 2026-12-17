package surgeon

import (
	"fmt"
	"iter"
	"maps"
	"reflect"
	"slices"
	"strings"
)

type canonicalValue = subGraph
type canonicalValues map[reflect.Type]canonicalValue

func (v canonicalValues) String() string {
	var sb strings.Builder
	sb.WriteString("Canonical values:\n")
	for k, v := range v {
		fmt.Fprintf(&sb, " - %v -> %v", k, v.type_())
	}
	return sb.String()
}

var _ subGraph = structGraph{}
var _ subGraph = pointerGraph{}
var _ subGraph = interfaceGraph{}
var _ subGraph = simpleGraph{}

type subGraph interface {
	type_() reflect.Type
	types() types
	replace(g subGraph, v canonicalValues, embed bool) (subGraph, bool)
	value() reflect.Value
	interfaces() typeset
}

// dependentInterfaces iterates all interfaces a type depends on. The result is
// all the types in its graph except its own type.
func dependentInterfaces(sg subGraph) iter.Seq[reflect.Type] {
	return func(yield func(reflect.Type) bool) {
		for t := range sg.interfaces() {
			if t != sg.type_() {
				if !yield(t) {
					return
				}
			}
		}
	}
}

// simpleGraph represents the graph of values that are are not subject to
// replacement.
type simpleGraph struct {
	t reflect.Type
	v reflect.Value
}

func (g simpleGraph) type_() reflect.Type  { return g.t }
func (g simpleGraph) types() types         { return types{g.t} }
func (g simpleGraph) interfaces() typeset  { return nil }
func (g simpleGraph) String() string       { return "simpleGraph: " + printType(g.t) }
func (g simpleGraph) value() reflect.Value { return g.v }

func (g simpleGraph) replace(
	sg subGraph,
	_ canonicalValues,
	_ bool,
) (subGraph, bool) {
	return g, false
}

type interfaceGraph struct {
	t   reflect.Type
	v   reflect.Value
	sub subGraph
}

func (c subGraphCtor) newInterfaceGraph(
	t reflect.Type,
	cv map[reflect.Type]graphValue,
	v reflect.Value,
) subGraph {
	res := interfaceGraph{t: t, v: v}
	if !v.IsZero() {
		e := v.Elem()
		res.sub = c.buildTypeDependencies(e.Type(), e, cv, c.visitedTypes)
	}
	return res
}

func (g interfaceGraph) type_() reflect.Type { return g.t }
func (g interfaceGraph) interfaces() typeset {
	res := typeset{g.t: struct{}{}}
	if g.sub != nil {
		maps.Copy(res, g.sub.interfaces())
	}
	return res
}

func (g interfaceGraph) String() string       { return "interfaceGraph " + printType(g.t) }
func (g interfaceGraph) value() reflect.Value { return g.v }

func (g interfaceGraph) replace(
	sg subGraph,
	v canonicalValues,
	_ bool,
) (subGraph, bool) {
	if value, ok := v[g.t]; ok {
		// Case 1: This type has been replaced already. Use same value and
		// return that this subgraph was modified
		g = value.(interfaceGraph)
		return g, true
	}
	if g.t == sg.type_() {
		// Case 2: This type is the target of replace. Use the value of the new
		// subgraph, and assume we were modified (client code provided a new value)
		g.sub = sg
		g.v = sg.value()
		return g, true
	}

	// Try to inject into the implementer of the interface. If it indicates a
	// modification, propagate it back.
	replaced, modified := g.sub.replace(sg, v, false)
	if modified {
		g.sub = replaced
		g.v = g.sub.value().Convert(g.t)
		v[g.t] = g
	}
	return g, modified
}

func (g interfaceGraph) types() types {
	if g.sub == nil {
		return types{g.t}
	}
	return append(g.sub.types(), g.t)
}

type pointerGraph struct {
	t   reflect.Type
	v   reflect.Value
	sub subGraph
}

func (g pointerGraph) type_() reflect.Type { return g.t }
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

func (g pointerGraph) replace(
	sg subGraph,
	v canonicalValues,
	embed bool,
) (subGraph, bool) {
	if value, ok := v[g.t]; ok {
		g = value.(pointerGraph)
		return g, true
	}
	if g.t == sg.type_() {
		g.v = sg.value()
		g.sub = sg
		v[g.t] = g
		return g, true
	}
	var modified bool
	g.sub, modified = g.sub.replace(sg, v, embed)
	g.v = reflect.New(g.t.Elem())
	v[g.t] = g
	reflect.Indirect(g.v).Set(g.sub.value())
	return g, modified
}

// subGraphCtor builds the subgraph for a value of a specific type. The type
// need not be the value's actual type, but must be a type the value is
// assignable to. For example, the type may be an interface that the value implements.
//
// Building the subgraph may initialize values in the graph. E.g. nil pointers
// are instantiated to point to a new value. Once a value has been created for a
// pointer, that is the canonical value for that pointer, and other pointers of
// the same type will receive the same pointer value, i.e. they will point to
// the same value.
type subGraphCtor struct {
	visitedTypes []reflect.Type
	scope        graphScopes
}

// Builds the dependency graph, and potentially initializes objects.
// - v is object being iterated for the dependency graph
// - initValue is the value that should be initialized (if enabled).
// - visitedTypes is for troubleshooting the code only.
//
// The result is all types that the value depends on directly or indirectly. The
// same type can have multiple entries, if a value has multiple paths to that
// dependency. A likely example would be a database connection pool.
func (g subGraphCtor) buildTypeDependencies(
	t reflect.Type,
	v reflect.Value,
	cv map[reflect.Type]graphValue,
	visitedTypes []reflect.Type,
) subGraph {
	assertNoCyclicDeps(t, visitedTypes)
	g.visitedTypes = append(visitedTypes, t)

	switch t.Kind() {
	case reflect.Interface:
		if t != v.Type() {
			v = v.Convert(t)
		}
		return g.newInterfaceGraph(t, cv, v)
	case reflect.Pointer:
		return g.newPointerGraph(t, cv, v)
	case reflect.Struct:
		return g.newStructGraph(t, cv, v)
	default:
		return simpleGraph{t, v}
	}
}

func (c subGraphCtor) newPointerGraph(
	t reflect.Type,
	cv map[reflect.Type]graphValue,
	v reflect.Value,
) subGraph {
	res := pointerGraph{t: t, v: v}
	isZero := v.IsZero()
	if isZero {
		if existing, ok := cv[t]; ok {
			v.Set(existing.value)
			cv[t] = graphValue{v, false}
		} else {
			v.Set(reflect.New(t.Elem()))
		}
	}
	e := v.Elem()
	res.sub = c.buildTypeDependencies(e.Type(), e, cv, c.visitedTypes)
	if isZero {
		if init, ok := v.Interface().(Initer); ok && !cv[t].initialized {
			init.Init()
		}
		cv[t] = graphValue{v, true}
	}
	return res
}

type structGraph struct {
	t      reflect.Type
	v      reflect.Value
	fields []structFieldGraph
	intfs  typeset
	tps    map[reflect.Type][]int
}

func (g structGraph) type_() reflect.Type { return g.t }

func (g *structGraph) cacheTypes() {
	g.intfs = make(typeset)
	g.tps = make(map[reflect.Type][]int)
	for _, f := range g.fields {
		maps.Copy(g.intfs, f.interfaces())
	}
	for i, f := range g.fields {
		for _, t := range f.types() {
			if !slices.Contains(g.tps[t], i) {
				g.tps[t] = append(g.tps[t], i)
			}
		}
	}
}

func (g structGraph) interfaces() typeset {
	return g.intfs
}

type structFieldGraph struct {
	t     reflect.Type
	field reflect.StructField
	sub   subGraph
	intfs typeset
	tps   types
}

func (g structFieldGraph) interfaces() typeset { return g.intfs }
func (g structFieldGraph) types() types        { return g.tps }

func (g *structFieldGraph) cacheTypes() {
	g.intfs = make(typeset)
	maps.Copy(g.intfs, g.sub.interfaces())
	g.tps = slices.Clone(g.sub.types())
}

func (g structFieldGraph) replace(
	objCopy reflect.Value,
	sg subGraph,
	v canonicalValues,
) structFieldGraph {
	var modified bool
	if g.field.Type == sg.type_() {
		g.sub = sg
		modified = true
	} else {
		g.sub, modified = g.sub.replace(sg, v, g.field.Anonymous)
	}
	if modified {
		objCopy.FieldByIndex(g.field.Index).Set(g.sub.value())
	}
	g.cacheTypes()
	return g
}

func (g structGraph) value() reflect.Value { return g.v }
func (g structGraph) String() string       { return "Struct: " + printType(g.t) }

func (g structGraph) types() types {
	res := types{g.t}
	for _, f := range g.fields {
		res = append(res, f.sub.types()...)
	}
	return res
}

func (g structGraph) replace(
	sg subGraph,
	v canonicalValues,
	embed bool,
) (subGraph, bool) {
	if value, ok := v[g.t]; ok {
		g = value.(structGraph)
		return g, true
	}
	// Find indexes of the struct fields that have a dependency to the type we
	t := sg.type_()
	fieldIndexes := g.tps[t]
	if len(fieldIndexes) == 0 {
		// This struct has no dependencies to the replaced type.
		return g, false
	}

	g.fields = slices.Clone(g.fields)
	g.v = g.copyStruct()
	for _, i := range g.tps[t] {
		g.fields[i] = g.fields[i].replace(g.v, sg, v)
	}
	if !embed {
		if i, ok := g.v.Addr().Interface().(Initer); ok {
			i.Init()
		}
	}
	g.cacheTypes()
	v[g.t] = g
	return g, true
}

func (g structGraph) copyStruct() reflect.Value {
	v := reflect.Indirect(reflect.New(g.t))
	v.Set(g.v)
	return v
}

func (c subGraphCtor) newStructGraph(
	t reflect.Type,
	cv map[reflect.Type]graphValue,
	v reflect.Value,
) subGraph {
	res := structGraph{t: t, v: v}
	for f, fieldValue := range c.inScopeFields(v) {
		subGraph := c.buildTypeDependencies(
			fieldValue.Type(), fieldValue, cv,
			c.visitedTypes,
		)
		sf := structFieldGraph{t: t, field: f, sub: subGraph}
		sf.cacheTypes()
		res.fields = append(res.fields, sf)
	}
	res.cacheTypes()
	return res
}

func (g subGraphCtor) inScopeFields(v reflect.Value) iter.Seq2[reflect.StructField, reflect.Value] {
	t := v.Type()
	return func(yield func(reflect.StructField, reflect.Value) bool) {
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			if !g.inScope(f.Type) {
				continue
			}
			if !yield(f, v.Field(i)) {
				return
			}
		}
	}
}

func (g subGraphCtor) inScope(t reflect.Type) bool {
	return g.scope.inScope(t)
}
