package surgeon

import (
	"errors"
	"fmt"
	"iter"
	"reflect"
	"slices"
	"strings"
)

type graphValue struct {
	value       reflect.Value
	initialized bool
}

type graph struct {
	t reflect.Type
	// scopes define which types should be analysed in the graph. Generally you
	// want to add your root scope.
	scopes   []Scope
	subGraph subGraph
	v        []graph
}

// typeset is a set of types, i.e. either a type is in the set or not.
type typeset map[reflect.Type]struct{}

// The Graph is the result of analysing a real object graph.
type Graph[T any] struct {
	graph
	instance T
}

func (g *graph) interfaces() typeset {
	return g.subGraph.interfaces()
}

func (g *graph) inScope(t reflect.Type) bool {
	if len(g.scopes) == 0 {
		return true
	}
	if t.Kind() == reflect.Pointer {
		// If the type is a pointer, check if the type pointed to is in scope.
		t = t.Elem()
	}
	for _, s := range g.scopes {
		if s.InScope(t) {
			return true
		}
	}
	return false
}

// Provide provides a dependency that can be used by a later dependency. This
// differs from Inject which requires the value to match a dependency in the
// graph. Also, anything injected with Inject will only be injected into
// existing objects in the graph, not future object.
func (g *Graph[T]) Provide(v any) {
	g.inject(v, false)
	sg := buildGraph(v, reflect.TypeOf(v), g.scopes)
	for i, provided := range g.v {
		sg.new_inject(provided.subGraph)
		if provided.new_inject(sg.subGraph) {
			g.v[i] = provided
		}
	}
	g.v = append(g.v, sg)
}

// Builds the dependency graph, and potentially initializes objects.
// - v is object being iterated for the dependency graph
// - initValue is the value that should be initialized (if enabled).
// - visitedTypes is for troubleshooting the code only.
//
// The result is all types that the value depends on directly or indirectly. The
// same type can have multiple entries, if a value has multiple paths to that
// dependency. A likely example would be a database connection pool.
func (g *graph) buildTypeDependencies(
	t reflect.Type,
	v reflect.Value,
	cv map[reflect.Type]graphValue,
	visitedTypes []reflect.Type,
) subGraph {
	assertNoCyclicDeps(t, visitedTypes)
	visitedTypes = append(visitedTypes, t)
	ctor := ctor{g: g, visitedTypes: visitedTypes}

	switch t.Kind() {
	case reflect.Interface:
		if t != v.Type() {
			v = v.Convert(t)
		}
		return ctor.newInterfaceGraph(t, cv, v)
	case reflect.Pointer:
		return ctor.newPointerGraph(t, cv, v)
	case reflect.Struct:
		return ctor.newStructGraph(t, cv, v)
	default:
		return simpleGraph{t, v}
	}
}

func (g *Graph[T]) Instance() T {
	return g.instance
}

func (g *graph) replace(newValue reflect.Value, type_ reflect.Type,
) reflect.Value {
	newValueGraph := buildGraph(newValue.Interface(), type_, g.scopes)
	val, modified := g.new_replace(newValueGraph.subGraph)
	if !modified {
		msg := fmt.Sprintf(
			"surgeon: replacing type %s: no dependency in the graph",
			printType(type_),
		)
		panic(msg)
	}
	return val
}

// func (g *graph) provide (sg subGraph)  {
// 	g.new_inject(sg)
// 	for i, provided := range g.v {
// 		cv := make(canonicalValues)
// 		sg.inject(provided.value().Interface(), false)
// 		g.v[i], _ = provided.replace(sg.subGraph, cv, false)
// 	}
// 	g.v = append(g.v, sg.subGraph)
// }

func (g *graph) new_replace(newGraph subGraph) (reflect.Value, bool) {
	cv := make(canonicalValues)

	for intf := range newGraph.interfaces() {
		if intf == newGraph.type_() {
			continue
		}
		for _, v := range g.v {
			if newSG, ok := convertTo(v.subGraph, intf); ok {
				newGraph, _ = newGraph.replace(newSG, cv, false)
			}
		}
	}
	sg, modified := g.subGraph.replace(newGraph, cv, false)
	g.subGraph = sg
	return sg.value(), modified
}

func convertTo(sg subGraph, t reflect.Type) (subGraph, bool) {
	sgt := sg.type_()
	if sgt == t {
		return sg, true
	}
	if !sgt.AssignableTo(t) {
		return nil, false
	}
	if t.Kind() == reflect.Interface {
		return interfaceGraph{t: t, v: sg.value().Convert(t), sub: sg}, true
	} else {
		return nil, false
	}
}

func (g *Graph[T]) clone() *Graph[T] {
	return &Graph[T]{
		graph{
			reflect.TypeFor[T](),
			g.scopes,
			g.subGraph,
			slices.Clone(g.v),
		},
		g.instance,
	}
}

// Inject injects a dependency into an existing graph. This is a mutating
// operation. Dependencies are replaced in the same was as ReplaceAll
//
// The intended use is building the object graph at application startup. When
// replacing dependencies in testing, use Replace or ReplaceAll
func (g *Graph[T]) Inject(instance any) {
	g.inject(instance, true)
	g.instance = g.subGraph.value().Interface().(T)
}

func (g *Graph[T]) inject(instance any, requireKnown bool) {
	g.graph.inject(instance, requireKnown)
	g.instance = g.subGraph.value().Interface().(T)
}

func (g *graph) new_inject(sg subGraph) (modified bool) {
	for i := range g.interfaces() {
		if newSG, ok := convertTo(sg, i); ok {
			_, ok := g.new_replace(newSG)
			modified = modified || ok
		}
	}
	return
}

func (g *graph) inject(instance any, requireKnown bool) {
	t := reflect.TypeOf(instance)
	sg := buildGraph(instance, t, g.scopes).subGraph
	modified := g.new_inject(sg)
	if requireKnown && !modified {
		t := sg.type_()
		panic(
			fmt.Sprintf(
				"surgeon: Graph.Inject: Instance of type %s does not implement an interface in the dependency graph of %s (has this already been replaced in this graph?)",
				printType(t),
				printType(g.t),
			),
		)
	}
}

// Replace replaces a single dependency of the graph, and returns a partial
// clone. Any object in the graph that doesn't have a dependency is untouched,
// other objects are duplicated, and reinitialized.
//
// The intended use is for testing, where each test case needs its own clone for
// test isolation.
func (g *Graph[T]) ReplaceAll(instance any) *Graph[T] {
	res := g.clone()
	res.Inject(instance)
	return res
}

// Validate checks that the graph is fully initialized.
//
// The intended use case is that the graph itself consists of objects that are
// not modified during the lifetime of the application. For this reason, it's
// assumed that values in the graph should not be nil. As such, any nil pointer
// or interface will result in an invalid graph.
//
// There is a reasonable use case for nil values, when part of the graph is used
// in different executables, e.g., a web server and CLI for the same application
// may reuse parts of the graph. This scenario has not been explored.
//
// Please submit an issue if you have this use case (the solution would be to
// identify an interface where an object in the graph can tell if it's valid or
// not, and non-vil values is reduced to the _default_ behaviour)
func (g *Graph[T]) Validate() error {
	return errors.Join(g.validate(reflect.ValueOf(g.instance))...)
}

func (g *Graph[T]) validate(v reflect.Value) []error {
	t := v.Type()
	if !g.inScope(t) {
		return nil
	}
	switch t.Kind() {
	case reflect.Interface:
		return nil
	case reflect.Pointer:
		return g.validate(v.Elem())
	case reflect.Struct:
	default:
		return nil
	}

	n := t.NumField()
	errs := make([]error, 0, n)
	for f, fv := range g.inScopeFields(v) {
		switch f.Type.Kind() {
		case reflect.Interface, reflect.Pointer:
			if fv.IsZero() {
				errs = append(errs, IncompleteGraphError{
					str: t,
					f:   f,
				})
			} else {
				e := g.validate(fv.Elem())
				errs = append(errs, e...)
			}
		case reflect.Struct:
			e := g.validate(fv)
			errs = append(errs, e...)
		}

	}
	return errs
}

// inScopeFields return an iterator to visit all struct fields that are
// applicable for processing by Surgeon. These fields must be
//   - Exported
//   - Have a type that is in scope, if scopes are supplied.
func (g *graph) inScopeFields(v reflect.Value) iter.Seq2[reflect.StructField, reflect.Value] {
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

func assertNoCyclicDeps(t reflect.Type, visited types) {
	if slices.Contains(visited, t) {
		names := make([]string, len(visited)+1)
		for i, t := range visited {
			names[i] = printType(t)
		}
		names[len(visited)] = t.Name()
		panic("surgeon: cyclic dependencies in graph: " + strings.Join(names, ", "))
	}
}
