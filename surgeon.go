package surgeon

import (
	"fmt"
	"reflect"
	"strings"
)

// A Scope identifies if a visited type in an object graph is in scope for
// further dependency analysis.
//
// Typically you want your own types in scopes, excluding std and 3rd party
// libraries.
type Scope interface{ InScope(reflect.Type) bool }

type graphScopes []Scope

func (s graphScopes) inScope(t reflect.Type) bool {
	scopes := []Scope(s)
	if len(scopes) == 0 {
		return true
	}
	if t.Kind() == reflect.Pointer {
		// If the type is a pointer, check if the type pointed to is in scope.
		t = t.Elem()
	}
	for _, s := range scopes {
		if s.InScope(t) {
			return true
		}
	}
	return false
}

// PackagePrefixScope implements a [Scope] that selects all packages with a
// specific prefix. The intended use case it to pass the module package name.
type PackagePrefixScope string

func (s PackagePrefixScope) InScope(t reflect.Type) bool {
	return strings.HasPrefix(t.PkgPath(), string(s))
}

// Set this to true to make surgeon trigger explicit consistency checks and
// debug output.
var DiagnosticsMode bool

// buildGraph builds a graphs for value v and type t being the values real type.
// See also [buildGraphType]
func buildGraph(v any, scopes graphScopes) graph {
	return buildGraphType(v, reflect.TypeOf(v), scopes)
}

// buildGraph creates a graph for value v of type T. See also [buildGraphType]
func buildGraphT[T any](v any, scopes graphScopes) graph {
	return buildGraphType(v, reflect.TypeFor[T](), scopes)
}

// buildGraphType creates a graph for value v of type t. Type t must be a type that
// the value is assignable to, e.g. an interface the value implements.
//
// If type t is v's real type, the graph's instance() value will be v itself.
func buildGraphType(v any, t reflect.Type, scopes graphScopes) graph {
	cv := make(map[reflect.Type]graphValue)
	ctor := subGraphCtor{scope: scopes, visitedTypes: nil}
	subGraph := ctor.buildTypeDependencies(t, reflect.ValueOf(v), cv, nil)
	return graph{
		scope:    scopes,
		subGraph: subGraph,
	}
}

// Analyses a configured object. The resulting [Graph] can be used to
// replace dependencies.
//
// The types that will be analysed can be controlled by the scopes. If scopes
// are used, the visited type must be in scope of all scopes. A typical use case
// it to specify use the [PackagePrefixScope] to specify the root path of your
// package.
//
//	// Full package path: example.com/package/internal/server
//
//	package server
//
//	surgeon.BuildGraph(server, PackagePrefixScope("example.com/package"))
func BuildGraph[T any](instance T, scopes ...Scope) *Graph[T] {
	result := &Graph[T]{
		graph:    buildGraphT[T](instance, graphScopes(scopes)),
		instance: instance,
	}

	return result
}

// builderStrategy controls how some dependencies are build.
//
// The first iteration did not attempt to build the root dependency graph, only
// replace dependencies for tests. It worked from the assumption that nil
// pointer values were an invalid value.
//
// As it was realised that the library could be used to build the real production
// runtime graph, a different strategy was adopted, to initialize nil pointer
// values to zero.
//
// The [defaultBuilderStrategy] represents the original use case, but is not
// used in the code. It is not certain both use cases have any value going
// forward, but allowing client to have control over how the graph is traversed
// does seem to make sense, to the idea of a strategy is kept in code, even if
// not visible to client code.
type builderStrategy interface {
	nilPointer(v reflect.Value, visitedTypes []reflect.Type) (types, subGraph)
}

type defaultBuilderStrategy struct{}

func (s defaultBuilderStrategy) nilPointer(v reflect.Value) types {
	type_ := v.Type()
	panic(fmt.Sprintf("surgeon: nil value: %s", printType(type_)))
}

type initializePointerStrategy[T any] struct {
	graph *Graph[T]
}

func (i initializePointerStrategy[T]) nilPointer(v reflect.Value,
	visitedTypes []reflect.Type,
) (types, subGraph) {
	panic("No longer used")
}

type types []reflect.Type

func (t *types) append(types ...reflect.Type) {
	if t == nil {
		panic("Appending to nil")
	}
	for _, type_ := range types {
		*t = append(*t, type_)
	}
}

func (t types) String() string {
	names := make([]string, len(t))
	for i, typ := range t {
		names[i] = printType(typ)
	}
	return strings.Join(names, ", ")
}

func isPointer(t reflect.Type) bool { return t.Kind() == reflect.Pointer }

type debugInfo struct {
	Type reflect.Type
}

// Initer is the interface for an Init() function. A type in the dependency
// graph that implement interface Initer will have its Init function called when
// cloned.
//
// A use case is when replacing a "use case" that a router/ServeMux calls. When cloning
// the type with the router, the router will still be configured to call methods
// on the source instance; not the new clone. The Init function should create a
// new router/ServeMux, setting up the routes, pointing to methods on the new
// cloned instance.
type Initer interface{ Init() }

func printTypeT[T any]() string {
	return printType(reflect.TypeFor[T]())
}

func printType(t reflect.Type) string {
	if isPointer(t) {
		return "*" + printType(t.Elem())
	}
	return fmt.Sprintf("%s (%s)", t.Name(), t.PkgPath())
}

type kv[T any, U any] struct {
	k T
	v U
}

func Debug[T any](a *Graph[T]) string {
	var b strings.Builder
	b.WriteString("Registered types:\n")
	b.WriteString("Registered interfaces:\n")
	for t := range a.interfaces() {
		fmt.Fprintf(&b, "- %s\n", printType(t))
	}
	return b.String()
}

// Replace replaces a single dependency of type V in graph g. It returns a new
// graph, leaving g unmodified.
//
// Replace is safe to use in tests, as each test gets their own copy of the
// graph, facilitating isolation.
//
// Panics if V is not an interface type, or V is not a dependency in the
// dependency graph. Only dependencies of type V are replaced even if the
// provided instance implements more than one interface in the graph. To replace
// all dependencies that the instance implementd, use [ReplaceAll]
//
// # Initialization of new dependencies
//
// All values in the graph with with direct or indirect dependency to a value of
// type V will be initialized if they implement interface [Initer]. I.e., all
// parents if the replaced dependency, but unmodified branches in the graph will
// be left alone.
func Replace[V any, T any](g *Graph[T], instance V) *Graph[T] {
	res := g.clone()
	newValueGraph := buildGraphT[V](instance, g.scope).subGraph
	_, modified := res.replace(newValueGraph)
	if !modified {
		msg := fmt.Sprintf(
			"surgeon: replacing type %s: no dependency in the graph",
			printTypeT[V](),
		)
		panic(msg)
	}
	res.updateInstance()
	return res
}

// RepalceAll works like [Replace] except that it replaces all interface
// dependencies that the provided instance implements. Panics if the instance
// does not implement any interface dependency in the the graph
func ReplaceAll[T any](g *Graph[T], instance any) (res *Graph[T]) {
	res = g.clone()
	res.Inject(instance)
	return res
}

// Provide provides a new dependency in graph. It calls [*Graph.Provide] on a
// clone of the graph, leaving the original graph unmodified.
func Provide[T any](g *Graph[T], instance any) *Graph[T] {
	res := g.clone()
	res.Provide(instance)
	return res
}

// UninitializedFieldError is the error representing a field of a specific type
// has not been initialized while validating a graph.
type UninitializedFieldError struct {
	Type  reflect.Type
	Field reflect.StructField
}

func (e UninitializedFieldError) Error() string {
	return fmt.Sprintf("uninitialized field: %s - type: %s", e.Field.Name, e.Type.Name())
}

var _ error = IncompleteGraphError(nil)

// IncompleteGraphError is the error returned from [*Graph.Validate] when the
// graph is imcomplete. The underlying type is []error to have flexibility in
// refactoring without breaking compatibility. In reality; all values are of
// type [UninitializedFieldError] as this is the only thing being validated
// currently.
type IncompleteGraphError []error

func (e IncompleteGraphError) Error() string {
	var sb strings.Builder
	for _, err := range e.Unwrap() {
		sb.WriteString(err.Error())
		sb.WriteString("\n")
	}
	return sb.String()
}

func (e IncompleteGraphError) Unwrap() []error { return ([]error)(e) }
