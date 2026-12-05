package httpkit

import "net/http"

// IdentityResolver maps an HTTP request to an authenticated principal.
type IdentityResolver func(*http.Request) (string, bool)

// Authenticator applies an injected identity policy to handlers that need a
// principal. Applications own credential lookup; the HTTP module owns the
// common reject-or-dispatch lifecycle.
type Authenticator struct {
	Resolve      IdentityResolver
	Unauthorized http.HandlerFunc
}

func (a Authenticator) Wrap(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.Resolve != nil {
			if identity, ok := a.Resolve(r); ok && identity != "" {
				next(w, r, identity)
				return
			}
		}
		if a.Unauthorized != nil {
			a.Unauthorized(w, r)
			return
		}
		WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
	}
}
