package surgeon

import (
	"reflect"
	"slices"
	"strings"
)

/* -------- sort helper functions -------- */

func iterateTypesSorted[T any](types map[reflect.Type]T) []kv[reflect.Type, T] {
	keys := make([]reflect.Type, 0, len(types))
	for k := range types {
		keys = append(keys, k)
	}
	slices.SortFunc(
		keys,
		func(x, y reflect.Type) int { return strings.Compare(printType(x), printType(y)) },
	)
	res := make([]kv[reflect.Type, T], len(keys))
	for i, k := range keys {
		res[i] = kv[reflect.Type, T]{k, types[k]}
	}
	return res
}
