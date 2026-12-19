package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/request"
)

type fakeRequests struct {
	err error

	userID, eventID, requestID int64
	ids                        []int64
	decision                   request.Status
}

func sampleRequest() request.Request {
	return request.Request{
		ID: 3, Event: 4, Requester: 7, Status: request.Pending,
		Created: time.Date(2026, 12, 19, 15, 53, 47, 432_000_000, time.UTC),
	}
}

func (f *fakeRequests) Create(_ context.Context, userID, eventID int64) (request.Request, error) {
	f.userID, f.eventID = userID, eventID
	return sampleRequest(), f.err
}

func (f *fakeRequests) ListByUser(_ context.Context, userID int64) ([]request.Request, error) {
	f.userID = userID
	return []request.Request{sampleRequest()}, f.err
}

func (f *fakeRequests) ListByEvent(_ context.Context, userID, eventID int64) ([]request.Request, error) {
	f.userID, f.eventID = userID, eventID
	return []request.Request{sampleRequest()}, f.err
}

func (f *fakeRequests) Cancel(_ context.Context, userID, requestID int64) (request.Request, error) {
	f.userID, f.requestID = userID, requestID
	r := sampleRequest()
	r.Status = request.Canceled
	return r, f.err
}

func (f *fakeRequests) Moderate(_ context.Context, userID, eventID int64, ids []int64, decision request.Status) (request.Result, error) {
	f.userID, f.eventID, f.ids, f.decision = userID, eventID, ids, decision
	confirmed := sampleRequest()
	confirmed.Status = request.Confirmed
	rejected := sampleRequest()
	rejected.ID, rejected.Status = 5, request.Rejected
	return request.Result{Confirmed: []request.Request{confirmed}, Rejected: []request.Request{rejected}}, f.err
}

func TestCreateRequest(t *testing.T) {
	f := newFixture(t, fakePinger{})
	resp := f.do(t, http.MethodPost, "/users/7/requests?eventId=4", "")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201", resp.StatusCode)
	}
	body := decode[map[string]any](t, resp)
	want := map[string]any{
		"id": float64(3), "event": float64(4), "requester": float64(7),
		"created": "2026-12-19T15:53:47.432", "status": "PENDING",
	}
	for k, v := range want {
		if body[k] != v {
			t.Errorf("%s = %v, want %v", k, body[k], v)
		}
	}
	if f.requests.userID != 7 || f.requests.eventID != 4 {
		t.Errorf("service saw user=%d event=%d", f.requests.userID, f.requests.eventID)
	}

	for _, path := range []string{"/users/7/requests", "/users/7/requests?eventId=x", "/users/7/requests?eventId=0", "/users/x/requests?eventId=4"} {
		if resp := f.do(t, http.MethodPost, path, ""); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", path, resp.StatusCode)
		}
	}
}

func TestListRequests(t *testing.T) {
	f := newFixture(t, fakePinger{})
	for _, path := range []string{"/users/7/requests", "/users/7/events/4/requests"} {
		resp := f.do(t, http.MethodGet, path, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status = %d", path, resp.StatusCode)
		}
		if list := decode[[]map[string]any](t, resp); len(list) != 1 || list[0]["id"] != float64(3) {
			t.Errorf("%s: list = %v", path, list)
		}
	}
	if f.requests.userID != 7 || f.requests.eventID != 4 {
		t.Errorf("service saw user=%d event=%d", f.requests.userID, f.requests.eventID)
	}
	if resp := f.do(t, http.MethodGet, "/users/7/events/x/requests", ""); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("bad event id: status = %d", resp.StatusCode)
	}
}

func TestCancelRequest(t *testing.T) {
	f := newFixture(t, fakePinger{})
	resp := f.do(t, http.MethodPatch, "/users/7/requests/3/cancel", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if body := decode[map[string]any](t, resp); body["status"] != "CANCELED" {
		t.Errorf("body = %v", body)
	}
	if f.requests.userID != 7 || f.requests.requestID != 3 {
		t.Errorf("service saw user=%d request=%d", f.requests.userID, f.requests.requestID)
	}
	if resp := f.do(t, http.MethodPatch, "/users/7/requests/x/cancel", ""); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("bad id: status = %d", resp.StatusCode)
	}
}

func TestModerateRequests(t *testing.T) {
	f := newFixture(t, fakePinger{})
	resp := f.do(t, http.MethodPatch, "/users/7/events/4/requests", `{"requestIds":[3,5],"status":"CONFIRMED"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	body := decode[map[string][]map[string]any](t, resp)
	if len(body["confirmedRequests"]) != 1 || body["confirmedRequests"][0]["status"] != "CONFIRMED" ||
		len(body["rejectedRequests"]) != 1 || body["rejectedRequests"][0]["id"] != float64(5) {
		t.Errorf("body = %v", body)
	}
	if f.requests.userID != 7 || f.requests.eventID != 4 || len(f.requests.ids) != 2 || f.requests.decision != request.Confirmed {
		t.Errorf("service saw %+v", f.requests)
	}

	for name, body := range map[string]string{
		"pending status": `{"requestIds":[1],"status":"PENDING"}`,
		"no status":      `{"requestIds":[1]}`,
		"not json":       `{`,
		"unknown field":  `{"requestIds":[1],"status":"CONFIRMED","force":true}`,
	} {
		if resp := f.do(t, http.MethodPatch, "/users/7/events/4/requests", body); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", name, resp.StatusCode)
		}
	}
}

func TestRequestErrorsAreMapped(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want int
	}{
		{apperr.New(apperr.Invalid, "x"), http.StatusBadRequest},
		{apperr.New(apperr.NotFound, "x"), http.StatusNotFound},
		{apperr.New(apperr.Conflict, "x"), http.StatusConflict},
	} {
		f := newFixture(t, fakePinger{})
		f.requests.err = tt.err
		for _, req := range []struct{ method, path, body string }{
			{http.MethodPost, "/users/7/requests?eventId=4", ""},
			{http.MethodGet, "/users/7/requests", ""},
			{http.MethodGet, "/users/7/events/4/requests", ""},
			{http.MethodPatch, "/users/7/requests/3/cancel", ""},
			{http.MethodPatch, "/users/7/events/4/requests", `{"requestIds":[1],"status":"REJECTED"}`},
		} {
			if resp := f.do(t, req.method, req.path, req.body); resp.StatusCode != tt.want {
				t.Errorf("%s %s with %v: status = %d, want %d", req.method, req.path, tt.err, resp.StatusCode, tt.want)
			}
		}
	}
}
