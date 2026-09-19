package typesafe

import "net/http"

// Meta reports HTTP metadata about a response from the API. It reaches a caller
// on a result; an unsuccessful response carries the same facts on an
// [*APIError].
type Meta struct {
	// RequestID is the x-typesafe-request-id header, or "" when absent. Quote
	// it in bug reports: it identifies the request in the service's own logs.
	RequestID string
	// Status is the HTTP response status code, which for a result is 2xx.
	Status int
	// Header holds the HTTP response headers.
	Header http.Header
	// Body is the raw response body. The typed fields of a result drop any
	// property this SDK does not model, and this is where to find one: a model
	// attribute added after this release, for instance.
	Body []byte
}

// describe names a response in an error about its content. An answer this
// package cannot read is the one case where a caller has nothing to report but
// the identifier, so every such error carries it.
func (m Meta) describe() string {
	if m.RequestID == "" {
		return "the response"
	}
	return "response " + m.RequestID
}

func (m Meta) decode(out any) error {
	if len(m.Body) == 0 {
		return nil
	}
	return decodeJSON(m.Body, out)
}

// apiError reports a non-2xx response as the error it is. It lives here rather
// than at the call site so that a response and the error made from it cannot
// drift apart.
func (m Meta) apiError() *APIError {
	return &APIError{
		Status:    m.Status,
		Header:    m.Header,
		Body:      parseBody(m.Body),
		RequestID: m.RequestID,
	}
}
