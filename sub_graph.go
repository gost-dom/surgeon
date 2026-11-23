package surgeon

import (
	"fmt"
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
}

type emptyGraph struct{}

func (g emptyGraph) types() types            { return nil }
func (g emptyGraph) deps() graphDependencies { return graphDependencies{} }

func (g emptyGraph) replace(
	_ reflect.Type,
	sg subGraph,
	_ bool,
) (subGraph, bool) {
	return sg, false
}

func (g emptyGraph) value() reflect.Value { return reflect.ValueOf(nil) }

type interfaceGraph struct {
	t   reflect.Type
	v   reflect.Value
	sub subGraph
}
type pointerGraph struct {
	t   reflect.Type
	v   reflect.Value
	sub subGraph
}

func (g interfaceGraph) String() string { return "interfaceGraph " + printType(g.t) }

func (g interfaceGraph) value() reflect.Value {
	return g.v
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

func (g interfaceGraph) replace(t reflect.Type, v subGraph, _ bool) (subGraph, bool) {
	var modified bool
	fmt.Println("Replace interface", printType(g.t), printType(t))
	fmt.Printf(" - With: %s\n", v)
	if g.t == t {
		fmt.Println("Hello")
		// g.v.Set(v)
		g.sub = v
		g.v = g.sub.value()
		return g, false
	}

	g.sub, modified = g.sub.replace(t, v, false)
	g.v = g.sub.value()
	// g.v.Set(g.sub.value())
	fmt.Println("Go for it!!!")
	// reflect.Indirect(g.v).Set(g.sub.value())
	return g, modified
}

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

func (g pointerGraph) replace(t reflect.Type, v subGraph, embed bool) (subGraph, bool) {
	fmt.Println("Replace pointer", printType(g.t), printType(t))
	fmt.Printf(" - With: %s\n", v)

	if g.t == t {
		g.v = v.value()
		g.sub = v
		return g, false
	}
	var modified bool
	g.sub, modified = g.sub.replace(t, v, embed)
	g.v = reflect.New(g.t.Elem())
	reflect.Indirect(g.v).Set(g.sub.value())
	return g, modified
}

type ctor struct {
	g            *graph
	visitedTypes []reflect.Type
}

func (c ctor) newInterfaceGraph(t reflect.Type, v reflect.Value) subGraph {
	fmt.Println("Build interface type", printType(t))
	res := interfaceGraph{t: t, v: v}
	if !v.IsZero() {
		e := v.Elem()
		res.sub = c.g.buildTypeDependencies(e, c.visitedTypes)
	}
	return res
}

func (c ctor) newPointerGraph(t reflect.Type, v reflect.Value) subGraph {
	fmt.Println("Build pointer type", printType(t))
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
	res.sub = c.g.buildTypeDependencies(e, c.visitedTypes)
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

type structFieldGraph struct {
	t        reflect.Type
	field    reflect.StructField
	subGraph subGraph
}

func (g structFieldGraph) replace(
	objCopy reflect.Value,
	t reflect.Type,
	sg subGraph,
) structFieldGraph {
	fmt.Printf("Replace struct Field %s.%s (%s)\n", g.t, g.field.Name, printType(t))
	fmt.Printf(" - Has: %s\n", g.subGraph)
	fmt.Printf(" - With: %s\n", sg)
	fmt.Printf(" - New value: %T %+v\n", sg.value().Interface(), sg.value().Interface())
	// g.subGraph = sg
	if g.field.Type == t {
		fmt.Println("   - Same type!")
		// g.v = sg.value()
		g.subGraph = sg
		// g.v.Set(sg.value())
	} else {
		fmt.Println("   - Not same type!")
		g.subGraph, _ = g.subGraph.replace(t, sg, g.field.Anonymous)
	}
	objCopy.FieldByIndex(g.field.Index).Set(g.subGraph.value())
	// g.v.Set(sg.value())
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
		// typeDeps.append(
	}
	deps.set(g.t, typeDeps)
	return deps
}

func (g structGraph) replace(t reflect.Type, v subGraph, embed bool) (subGraph, bool) {
	fmt.Println("Replace struct", printType(g.t), printType(t))
	fmt.Printf(" - With graph: %s\n", v)
	var modified bool
	res := g
	res.fields = slices.Clone(res.fields)
	// deps := g.deps().get(g.t)

	objCopyPtr := reflect.New(g.t)
	objCopy := reflect.Indirect(objCopyPtr)
	objCopy.Set(g.v)
	// fieldsToUpdate := slices.Clone(deps.get(t))
	for i, f := range res.fields {
		if slices.Contains(f.subGraph.types(), t) {
			// for _, field := range fieldsToUpdate {
			// 	if field.Name == f.field.Name {
			res.fields[i] = f.replace(objCopy, t, v)
			// 		continue out
			// 	}
			// }
			modified = true
		}
	}
	// if !modified {
	// 	panic("Foobar")
	// }
	res.v = objCopy
	// for _, f := range slices.Clone(deps.get(t)) {
	// 	if slices.Contains(handledFields, f.Name) {
	// 		continue
	// 	}
	// 	fieldValue := objCopy.FieldByIndex(f.Index)
	// 	handledFields = append(handledFields, f.Name)
	// 	if f.Type == t {
	// 		fieldValue.Set(v)
	// 	} else {
	// 	}
	// }
	if modified && !embed {
		if i, ok := objCopyPtr.Interface().(Initer); ok {
			i.Init()
		}
	}
	return res, modified
}

func (c ctor) newStructGraph(t reflect.Type, v reflect.Value) subGraph {
	fmt.Println("New struct type", printType(t))
	res := structGraph{t: t, v: v}
	typeDependencies := newGraphDependency()
	for f, fieldValue := range c.g.inScopeFields(v) {
		fmt.Printf("Build field %s.%s\n", t.Name(), f.Name)
		subGraph := c.g.buildTypeDependencies(
			fieldValue,
			c.visitedTypes,
		)
		res.fields = append(res.fields, structFieldGraph{t, f, subGraph})
		for _, depType := range subGraph.types() {
			typeDependencies.append(depType, f)
		}
		fmt.Printf("Field complete %s.%s - %s\n", t.Name(), f.Name, subGraph)
	}
	// c.g.dependencies.set(t, typeDependencies)
	return res
}
