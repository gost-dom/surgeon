package surgeon

import (
	"errors"
	"reflect"
	"slices"
)

// The Graph is the result of analysing a real object graph.
type Graph[T any] struct {
	graph
	instance T
}

// Provide provides a value for a dependency in the graph. Provided values are
// remembered, so the order in which dependencies are provided doesn't matter.
// When a new value is provided, previously provided values are checked if they
// fulfill a dependency of the new value prior to injecting the new value into
// the graph.
func (g *Graph[T]) Provide(v any) {
	g.inject(v, false)
	sg := buildGraphNoType(v, g.scopes)
	for i, provided := range g.provided {
		sg.injectGraph(provided)
		if provided.injectGraph(sg) {
			g.provided[i] = provided
		}
	}
	g.provided = append(g.provided, sg)
}

func (g *Graph[T]) Instance() T {
	return g.instance
}

func (g *Graph[T]) clone() *Graph[T] {
	return &Graph[T]{
		graph{
			g.scopes,
			g.subGraph,
			slices.Clone(g.provided),
		},
		g.instance,
	}
}

// Inject injects a dependency into an existing graph. This is a mutating
// operation. Dependencies are replaced in the same was as ReplaceAll
//
// The intended use is building the object graph at application startup. When
// replacing dependencies in testing, use Replace or ReplaceAll
//
// deprecated: Use Provide instead.
func (g *Graph[T]) Inject(instance any) {
	g.inject(instance, true)
}

func (g *Graph[T]) inject(instance any, requireKnown bool) {
	g.graph.inject(instance, requireKnown)
	g.instance = g.graph.instance().(T)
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
	if !g.InScope(t) {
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
