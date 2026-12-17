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

// Provide provides a value for a dependency in the graph.
//
// Provide is a mutating operation, intended to be used on the root dependency
// graph during app startup. Tests should never call Provide, they should use
// [Replace] or [ReplaceAll] to replace dependencies in a copy of the graph.
func (g *Graph[T]) Provide(v any) {
	g.graph.provide(v)
	g.updateInstance()
}

func (g *Graph[T]) updateInstance() {
	g.instance = g.graph.instance().(T)
}

func (g *Graph[T]) Instance() T {
	return g.instance
}

func (g *Graph[T]) clone() *Graph[T] {
	return &Graph[T]{
		graph{
			g.scope,
			g.subGraph,
			slices.Clone(g.provided),
		},
		g.instance,
	}
}

// Provide injects a dependency into an existing graph. This is a mutating
// operation. Dependencies are replaced in the same way as ReplaceAll
//
// The intended use is building the object graph at application startup. When
// replacing dependencies in testing, use Replace or ReplaceAll
//
// deprecated: Use Provide instead. Inject is
func (g *Graph[T]) Inject(instance any) {
	g.inject(instance, true)
}

func (g *Graph[T]) inject(instance any, requireKnown bool) {
	g.graph.inject(instance, requireKnown)
	g.updateInstance()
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
// not modified during the lifetime of the application, so any uninitialized
// value is assumed to be a useless dependency; and trated as an invalid graph.
//
// The assumption is not completely valid; there are use cases where nil values
// are reasonable. These scenarios have not been fully explored.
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
				errs = append(errs, UninitializedFieldError{
					Type:  t,
					Field: f,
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
