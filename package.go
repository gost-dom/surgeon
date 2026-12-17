// Package surgeon provides dependency injection and replacement during tests.
//
// In application startup code, surgeon can help build a graph of dependencies;
// making it easy to provide valid implementations where objects in the graph
// depend on interface types.
//
// During testing, the graph that has already been created can be used to easily
// replace some of the real implementations with test doubles.
//
// # Dependency Injection
//
// At application startup, surgeon helps build a graph of static dependencies.
// For example, this skeleton web application has a root HTTP handler, but
// composed of multiple components, each handling a subroute. Authentication
// routes are coupled to an interface, not a real implementation.
//
//	type RootHandler struct {
//		*http.ServeMux
//		Auth AuthHandler
//	}
//
//	func (h *RootHandler) Init() {
//		h.ServeMux = http.NewServeMux()
//		h.ServeMux.Handle("/auth/", h.Auth)
//	}
//
//	type LoginUseCase interface {
//		VerifyCredentials(context.Context, string, string) (User, error)
//	}
//
//	type AuthHandler struct {
//		*http.ServeMux
//		Login LoginUseCase
//	}
//
// At application startup, we can provide the actual values
//
//	func CreateRootGraph() *surgeon.Graph[RootHandler] {
//		var rootHandler RootHandler
//		g := surgeon.BuildGraph(&rootHandler)
//		g = surgeon.Provide(g, RealLoginUseCase{})
//		return g
//	}
//
//	func main() {
//		g := CreateRootGraph()
//		http.ListenAndServe(":8080", g.Instance())
//	}
//
// Surgeon will build a new object graph where the actual AuthHandler is
// replaced by the provided implementation. It will call Init() on any part of
// the graph that have dependencies injected during startup.
//
// # Dependency replacement in tests
//
// The module was named after how it surgically replaces depencies in tests.
// This is particularly useful when testing the outer boundaries of the
// application, e.g. HTTP handlers in a web application.
//
// Example, when testing login behaviour, the resulting behaviour may be the
// result of a collaboration between multiple components, middlewares and
// request handlers. Testing individual components will become detached from the
// behaviour we want to verify.
//
// The philosophy of surgeon is to test the web layer as a whole, but be able to
// replace underlying dependencies. Testing login behaviour in the web layer
// should verify the web layer implementation decoupled from the implementation
// of how passwords are validated, and users are persisted. An example:
//
//	package web_test
//
//	var graph *surgeon.Graph[web.RootHandler]
//
//	func TestLogin(t *testing.T) {
//		mockUseCase := newMockUseCase()
//		mockUseCase.addValidUse("jd@example.com", "secret_password")
//		g := surgeon.Replace[web.LoginUseCase](graph, mockUseCase)
//		w := httptest.NewResponseRecorder()
//		r := newRequestWithForm(map[string]string{
//			"username": "jd@example.com",
//			"password": "secret_password",
//		})
//		g.Instance().ServeHTTP(w, r)
//		assertResponseIsSuccess(t, w)
//	}
//
//	func init() {
//		graph = web.CreateRootGraph()
//	}
//
// Note that the root graph is only constructed once. The surgery will, unlike
// actual surgery, not affect the original graph, but a partial clone.
//
// The branches of the dependency tree that isn't affected by surgery will be
// shared between clones, only parents of the replaced components will be
// rebuild, and have their Init() functions called.
//
// # Don't use for testing domain logic.
//
// Surgeon wasn't intended for testing domain logic. E.g., the former example,
// tests of the actual LoginuseCase, performing credential validation, should
// just use that type directly. Such types typically have simple dependencies
// easy to control in test code; using surgeon for these cases would add
// unnecessary complexity to tests.
package surgeon
