// Package openapitest checks the services against their OpenAPI documents.
// It is meant for tests only.
package openapitest

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"
)

// Contract is a loaded and validated OpenAPI document.
type Contract struct {
	doc    *openapi3.T
	router routers.Router
}

// Load parses and validates the document.
func Load(t *testing.T, data []byte) *Contract {
	t.Helper()
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromData(data)
	if err != nil {
		t.Fatalf("load OpenAPI document: %v", err)
	}
	if err := doc.Validate(loader.Context); err != nil {
		t.Fatalf("OpenAPI document is not valid: %v", err)
	}
	// Tests talk to servers on random ports.
	doc.Servers = nil
	router, err := legacy.NewRouter(doc)
	if err != nil {
		t.Fatalf("build router: %v", err)
	}
	return &Contract{doc: doc, router: router}
}

// Operations lists the documented operations as "METHOD /path/{param}".
func (c *Contract) Operations() []string {
	var ops []string
	for path, item := range c.doc.Paths.Map() {
		for method := range item.Operations() {
			ops = append(ops, method+" "+path)
		}
	}
	slices.Sort(ops)
	return ops
}

// CheckRoutes fails when the document and the router disagree: every route
// must be documented and every documented operation must exist. The extra
// operations are served outside the router being checked.
func (c *Contract) CheckRoutes(t *testing.T, patterns, extra []string) {
	t.Helper()
	want := slices.Concat(patterns, extra)
	slices.Sort(want)
	got := c.Operations()
	for _, op := range got {
		if !slices.Contains(want, op) {
			t.Errorf("%q is documented but not served", op)
		}
	}
	for _, op := range want {
		if !slices.Contains(got, op) {
			t.Errorf("%q is served but not documented", op)
		}
	}
	for _, op := range got {
		method, path, _ := strings.Cut(op, " ")
		item := c.doc.Paths.Find(path)
		o := item.GetOperation(method)
		if o.OperationID == "" || o.Summary == "" {
			t.Errorf("%q needs an operationId and a summary", op)
		}
	}
}

// CheckResponse validates a response against the document. A request that
// matches no documented route is reported, unless the status is 404 or 405.
func (c *Contract) CheckResponse(t *testing.T, req *http.Request, status int, header http.Header, body []byte) {
	t.Helper()
	route, params, err := c.router.FindRoute(req)
	if err != nil {
		if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
			return
		}
		t.Errorf("%s %s is not in the OpenAPI document: %v", req.Method, req.URL.Path, err)
		return
	}
	in := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{
			Request:    req,
			PathParams: params,
			Route:      route,
		},
		Status: status,
		Header: header,
		Body:   io.NopCloser(bytes.NewReader(body)),
	}
	if err := openapi3filter.ValidateResponse(context.Background(), in); err != nil {
		t.Errorf("%s %s -> %d does not match the OpenAPI document: %v\nbody: %s",
			req.Method, req.URL.Path, status, err, body)
	}
}

// Wrap returns a handler that serves h and checks every response it writes
// against the document. Failures are reported on t.
func (c *Contract) Wrap(t *testing.T, h http.Handler) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &recorder{header: http.Header{}, status: http.StatusOK}
		h.ServeHTTP(rec, r)

		for k, v := range rec.header {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.status)
		_, _ = w.Write(rec.body.Bytes())

		c.CheckResponse(t, r, rec.status, rec.header, rec.body.Bytes())
	})
}

type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *recorder) Header() http.Header         { return r.header }
func (r *recorder) WriteHeader(status int)      { r.status = status }
func (r *recorder) Write(p []byte) (int, error) { return r.body.Write(p) }

// CheckPaging fails when a list that is paged with "from" cannot also be paged
// with a cursor, or does not say where the next cursor comes from.
func (c *Contract) CheckPaging(t *testing.T) {
	t.Helper()
	for path, item := range c.doc.Paths.Map() {
		for method, op := range item.Operations() {
			hasQuery := func(name string) bool {
				for _, p := range op.Parameters {
					if p.Value != nil && p.Value.In == openapi3.ParameterInQuery && p.Value.Name == name {
						return true
					}
				}
				return false
			}
			if !hasQuery("from") {
				continue
			}
			if !hasQuery("cursor") {
				t.Errorf("%s %s has from but no cursor", method, path)
			}
			ok := op.Responses.Status(http.StatusOK)
			if ok == nil || ok.Value == nil || ok.Value.Headers["X-Next-Cursor"] == nil {
				t.Errorf("%s %s does not describe the X-Next-Cursor header of its 200 response", method, path)
			}
		}
	}
}

// RequiresAuth reports whether the document asks for credentials on the
// operation, given as "METHOD /path/{param}". It fails the test if the
// operation is not documented.
func (c *Contract) RequiresAuth(t *testing.T, operation string) bool {
	t.Helper()
	method, path, _ := strings.Cut(operation, " ")
	item := c.doc.Paths.Find(path)
	if item == nil || item.GetOperation(method) == nil {
		t.Fatalf("%s is not documented", operation)
	}
	security := c.doc.Security
	if op := item.GetOperation(method); op.Security != nil {
		security = *op.Security
	}
	return len(security) > 0
}

// HasResponse reports whether the operation, given as "METHOD /path/{param}",
// documents a response with the status code.
func (c *Contract) HasResponse(t *testing.T, operation string, code int) bool {
	t.Helper()
	method, path, _ := strings.Cut(operation, " ")
	item := c.doc.Paths.Find(path)
	if item == nil || item.GetOperation(method) == nil {
		t.Fatalf("%s is not documented", operation)
	}
	return item.GetOperation(method).Responses.Status(code) != nil
}
