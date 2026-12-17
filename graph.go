package surgeon

import (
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

// typeset is a set of types, i.e. either a type is in the set or not.
type typeset map[reflect.Type]struct{}

type graph struct {
	// scopes define which types should be analysed in the graph. Generally you
	// want to add your root scope.
	scopes   []Scope
	subGraph subGraph
	provided []graph
}

func (g graph) type_() reflect.Type { return g.subGraph.type_() }
func (g graph) instance() any       { return g.subGraph.value().Interface() }

func (g *graph) interfaces() typeset {
	return g.subGraph.interfaces()
}

func (g *graph) InScope(t reflect.Type) bool {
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

func (g *graph) buildTypeDependencies(
	t reflect.Type,
	v reflect.Value,
	cv map[reflect.Type]graphValue,
) subGraph {
	ctor := ctor{scope: g, visitedTypes: nil}
	return ctor.buildTypeDependencies(t, v, cv, nil)
}

func (g *graph) fillDependencyWithProvided(newGraph subGraph) subGraph {
	cv := make(canonicalValues)

	for intf := range dependentInterfaces(newGraph) {
		for _, v := range g.provided {
			if newSG, ok := convertTo(v.subGraph, intf); ok {
				newGraph, _ = newGraph.replace(newSG, cv, false)
			}
		}
	}
	return newGraph
}

func (g *graph) replace(newGraph subGraph) (reflect.Value, bool) {
	cv := make(canonicalValues)
	newGraph = g.fillDependencyWithProvided(newGraph)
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

func (g *graph) injectGraph(sg graph) (modified bool) {
	for i := range g.interfaces() {
		if newSG, ok := convertTo(sg.subGraph, i); ok {
			_, ok := g.replace(newSG)
			modified = modified || ok
		}
	}
	return
}

func (g *graph) inject(instance any, requireKnown bool) {
	sg := buildGraphNoType(instance, g.scopes)
	modified := g.injectGraph(sg)
	if requireKnown && !modified {
		t := sg.type_()
		gt := g.subGraph.type_()
		panic(
			fmt.Sprintf(
				"surgeon: Graph.Inject: Instance of type %s does not implement an interface in the dependency graph of %s (has this already been replaced in this graph?)",
				printType(t),
				printType(gt),
			),
		)
	}
}

func (g *graph) provide(v any) {
	sg := buildGraphNoType(v, g.scopes)
	// g.inject(v, false)
	g.injectGraph(sg)
	for i, provided := range g.provided {
		sg.injectGraph(provided)
		if provided.injectGraph(sg) {
			g.provided[i] = provided
		}
	}
	g.provided = append(g.provided, sg)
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
			if !g.InScope(f.Type) {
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
