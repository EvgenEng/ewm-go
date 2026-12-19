package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/category"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
)

type fakeEvents struct {
	err error

	userID, eventID int64
	input           event.NewInput
	patch           event.Patch
	userAction      event.UserAction
	adminAction     event.AdminAction
	filter          event.AdminFilter
	publicFilter    event.PublicFilter
	sortBy          event.Sort
	visit           event.Visit
	page            paging.Page
}

var sampleDate = time.Date(2031, 5, 1, 18, 30, 0, 0, time.UTC)

func sampleEvent() event.Event {
	return event.Event{
		ID: 3, Title: "Концерт", Annotation: "Аннотация", Description: "Описание",
		Category:  category.Category{ID: 1, Name: "Музыка"},
		Initiator: event.Initiator{ID: 7, Name: "Иван"},
		Location:  event.Location{Lat: 55.75, Lon: 37.62},
		EventDate: sampleDate, CreatedOn: sampleDate.Add(-time.Hour),
		Paid: true, ParticipantLimit: 5, RequestModeration: true, State: event.Pending,
	}
}

func (f *fakeEvents) Create(_ context.Context, userID int64, in event.NewInput) (event.Event, error) {
	f.userID, f.input = userID, in
	return sampleEvent(), f.err
}

func (f *fakeEvents) ListByUser(_ context.Context, userID int64, page paging.Page) ([]event.Event, error) {
	f.userID, f.page = userID, page
	return []event.Event{sampleEvent()}, f.err
}

func (f *fakeEvents) GetByUser(_ context.Context, userID, eventID int64) (event.Event, error) {
	f.userID, f.eventID = userID, eventID
	return sampleEvent(), f.err
}

func (f *fakeEvents) UpdateByUser(_ context.Context, userID, eventID int64, p event.Patch, a event.UserAction) (event.Event, error) {
	f.userID, f.eventID, f.patch, f.userAction = userID, eventID, p, a
	return sampleEvent(), f.err
}

func (f *fakeEvents) Search(_ context.Context, flt event.AdminFilter, page paging.Page) ([]event.Event, error) {
	f.filter, f.page = flt, page
	return []event.Event{sampleEvent()}, f.err
}

func (f *fakeEvents) UpdateByAdmin(_ context.Context, eventID int64, p event.Patch, a event.AdminAction) (event.Event, error) {
	f.eventID, f.patch, f.adminAction = eventID, p, a
	return sampleEvent(), f.err
}

const newEventBody = `{"title":"Концерт","annotation":"Аннотация","description":"Описание","category":1,
 "eventDate":"2031-05-01 18:30:00","location":{"lat":55.75,"lon":37.62},"paid":true,"participantLimit":5}`

func TestCreateEvent(t *testing.T) {
	f := newFixture(t, fakePinger{})
	resp := f.do(t, http.MethodPost, "/users/7/events", newEventBody)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201", resp.StatusCode)
	}
	body := decode[map[string]any](t, resp)
	if body["id"] != float64(3) || body["state"] != "PENDING" || body["eventDate"] != "2031-05-01 18:30:00" ||
		body["publishedOn"] != nil || body["views"] != float64(0) || body["confirmedRequests"] != float64(0) {
		t.Errorf("body = %v", body)
	}
	if c, _ := body["category"].(map[string]any); c["name"] != "Музыка" {
		t.Errorf("category = %v", body["category"])
	}

	in := f.events.input
	if f.events.userID != 7 || in.CategoryID != 1 || !in.EventDate.Equal(sampleDate) || !in.Paid ||
		in.ParticipantLimit != 5 || in.Location.Lat != 55.75 {
		t.Errorf("service saw user=%d input=%+v", f.events.userID, in)
	}
	if !in.RequestModeration {
		t.Error("requestModeration must default to true")
	}
}

func TestCreateEventKeepsExplicitNoModeration(t *testing.T) {
	f := newFixture(t, fakePinger{})
	body := strings.Replace(newEventBody, `"paid":true`, `"paid":true,"requestModeration":false`, 1)
	f.do(t, http.MethodPost, "/users/7/events", body)
	if f.events.input.RequestModeration {
		t.Error("requestModeration=false was lost")
	}
}

func TestCreateEventBadRequests(t *testing.T) {
	tests := map[string]string{
		"bad date":         strings.Replace(newEventBody, "2031-05-01 18:30:00", "завтра", 1),
		"no date":          strings.Replace(newEventBody, `"eventDate":"2031-05-01 18:30:00",`, "", 1),
		"no location":      strings.Replace(newEventBody, `"location":{"lat":55.75,"lon":37.62},`, "", 1),
		"half a location":  strings.Replace(newEventBody, `"lat":55.75,`, "", 1),
		"unknown field":    strings.Replace(newEventBody, `"paid"`, `"free":1,"paid"`, 1),
		"not json":         `{`,
		"wrong field type": strings.Replace(newEventBody, `"category":1`, `"category":"1"`, 1),
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, fakePinger{})
			if resp := f.do(t, http.MethodPost, "/users/7/events", body); resp.StatusCode != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", resp.StatusCode)
			}
		})
	}
	f := newFixture(t, fakePinger{})
	if resp := f.do(t, http.MethodPost, "/users/abc/events", newEventBody); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("bad user id: status = %d, want 400", resp.StatusCode)
	}
}

func TestEventErrorsAreMapped(t *testing.T) {
	tests := []struct {
		err  error
		want int
	}{
		{apperr.New(apperr.Invalid, "x"), http.StatusBadRequest},
		{apperr.New(apperr.NotFound, "x"), http.StatusNotFound},
		{apperr.New(apperr.Conflict, "x"), http.StatusConflict},
	}
	for _, tt := range tests {
		f := newFixture(t, fakePinger{})
		f.events.err = tt.err
		for _, req := range []struct{ method, path, body string }{
			{http.MethodPost, "/users/7/events", newEventBody},
			{http.MethodGet, "/users/7/events", ""},
			{http.MethodGet, "/users/7/events/3", ""},
			{http.MethodPatch, "/users/7/events/3", `{}`},
			{http.MethodGet, "/admin/events", ""},
			{http.MethodPatch, "/admin/events/3", `{}`},
		} {
			if resp := f.do(t, req.method, req.path, req.body); resp.StatusCode != tt.want {
				t.Errorf("%s %s with %v: status = %d, want %d", req.method, req.path, tt.err, resp.StatusCode, tt.want)
			}
		}
	}
}

func TestListUserEvents(t *testing.T) {
	f := newFixture(t, fakePinger{})
	resp := f.do(t, http.MethodGet, "/users/7/events?from=5&size=20", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	list := decode[[]map[string]any](t, resp)
	if len(list) != 1 || list[0]["title"] != "Концерт" {
		t.Fatalf("list = %v", list)
	}
	if _, has := list[0]["description"]; has {
		t.Error("the short form must not carry the description")
	}
	if f.events.userID != 7 || f.events.page != (paging.Page{From: 5, Size: 20}) {
		t.Errorf("service saw user=%d page=%+v", f.events.userID, f.events.page)
	}
	if resp := f.do(t, http.MethodGet, "/users/7/events?size=0", ""); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("size=0: status = %d, want 400", resp.StatusCode)
	}
}

func TestGetUserEvent(t *testing.T) {
	f := newFixture(t, fakePinger{})
	resp := f.do(t, http.MethodGet, "/users/7/events/3", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if body := decode[map[string]any](t, resp); body["description"] != "Описание" {
		t.Errorf("body = %v", body)
	}
	if f.events.userID != 7 || f.events.eventID != 3 {
		t.Errorf("service saw user=%d event=%d", f.events.userID, f.events.eventID)
	}
	if resp := f.do(t, http.MethodGet, "/users/7/events/0", ""); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("event 0: status = %d, want 400", resp.StatusCode)
	}
}

func TestUpdateUserEvent(t *testing.T) {
	f := newFixture(t, fakePinger{})
	body := `{"title":"Новое","eventDate":"2031-06-01 10:00:00","location":{"lat":1,"lon":2},"paid":false,"stateAction":"SEND_TO_REVIEW"}`
	if resp := f.do(t, http.MethodPatch, "/users/7/events/3", body); resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	p := f.events.patch
	if p.Title == nil || *p.Title != "Новое" || p.EventDate == nil || p.EventDate.Month() != time.June ||
		p.Location == nil || p.Location.Lon != 2 || p.Paid == nil || *p.Paid || p.Annotation != nil {
		t.Errorf("patch = %+v", p)
	}
	if f.events.userAction != event.SendToReview || f.events.userID != 7 || f.events.eventID != 3 {
		t.Errorf("service saw action=%q user=%d event=%d", f.events.userAction, f.events.userID, f.events.eventID)
	}

	for name, body := range map[string]string{
		"admin action":  `{"stateAction":"PUBLISH_EVENT"}`,
		"bad date":      `{"eventDate":"завтра"}`,
		"half location": `{"location":{"lat":1}}`,
		"unknown field": `{"state":"PUBLISHED"}`,
	} {
		if resp := f.do(t, http.MethodPatch, "/users/7/events/3", body); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", name, resp.StatusCode)
		}
	}
}

func TestSearchEvents(t *testing.T) {
	f := newFixture(t, fakePinger{})
	url := "/admin/events?users=1,2&users=3&states=PENDING&states=PUBLISHED&categories=4" +
		"&rangeStart=2031-01-01%2000:00:00&rangeEnd=2031-12-31%2023:59:59&from=2&size=5"
	resp := f.do(t, http.MethodGet, url, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if list := decode[[]map[string]any](t, resp); len(list) != 1 || list[0]["state"] != "PENDING" {
		t.Errorf("list = %v", list)
	}
	flt := f.events.filter
	if len(flt.Users) != 3 || len(flt.States) != 2 || flt.States[1] != event.Published || len(flt.Categories) != 1 ||
		flt.RangeStart == nil || flt.RangeStart.Year() != 2031 || flt.RangeEnd == nil || flt.RangeEnd.Month() != time.December {
		t.Errorf("filter = %+v", flt)
	}
	if f.events.page != (paging.Page{From: 2, Size: 5}) {
		t.Errorf("page = %+v", f.events.page)
	}

	resp = f.do(t, http.MethodGet, "/admin/events", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	flt = f.events.filter
	if flt.Users != nil || flt.States != nil || flt.Categories != nil || flt.RangeStart != nil || flt.RangeEnd != nil {
		t.Errorf("empty query gave filter %+v", flt)
	}

	for _, q := range []string{"users=a", "users=0", "categories=-1", "states=DRAFT", "rangeStart=вчера", "rangeEnd=2031-01-01"} {
		if resp := f.do(t, http.MethodGet, "/admin/events?"+q, ""); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", q, resp.StatusCode)
		}
	}
}

func TestUpdateAdminEvent(t *testing.T) {
	f := newFixture(t, fakePinger{})
	resp := f.do(t, http.MethodPatch, "/admin/events/3", `{"stateAction":"PUBLISH_EVENT","title":"Тема"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if f.events.eventID != 3 || f.events.adminAction != event.PublishEvent || f.events.patch.Title == nil {
		t.Errorf("service saw event=%d action=%q patch=%+v", f.events.eventID, f.events.adminAction, f.events.patch)
	}
	if resp := f.do(t, http.MethodPatch, "/admin/events/3", `{"stateAction":"CANCEL_REVIEW"}`); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("user action: status = %d, want 400", resp.StatusCode)
	}
}

func (f *fakeEvents) SearchPublic(_ context.Context, flt event.PublicFilter, sortBy event.Sort, page paging.Page, v event.Visit) ([]event.Event, error) {
	f.publicFilter, f.sortBy, f.page, f.visit = flt, sortBy, page, v
	e := sampleEvent()
	e.State, e.Views = event.Published, 4
	return []event.Event{e}, f.err
}

func (f *fakeEvents) GetPublic(_ context.Context, id int64, v event.Visit) (event.Event, error) {
	f.eventID, f.visit = id, v
	e := sampleEvent()
	e.State, e.PublishedOn, e.Views = event.Published, sampleDate.Add(-time.Hour), 4
	return e, f.err
}

func TestSearchPublicEvents(t *testing.T) {
	f := newFixture(t, fakePinger{})
	url := "/events?text=%D0%BA%D0%BE%D0%BD%D1%86%D0%B5%D1%80%D1%82&categories=1,2&paid=true&onlyAvailable=true" +
		"&rangeStart=2031-01-01%2000:00:00&rangeEnd=2031-12-31%2023:59:59&sort=VIEWS&from=1&size=3"
	resp := f.do(t, http.MethodGet, url, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	list := decode[[]map[string]any](t, resp)
	if len(list) != 1 || list[0]["views"] != float64(4) {
		t.Errorf("list = %v", list)
	}
	flt := f.events.publicFilter
	if flt.Text != "концерт" || len(flt.Categories) != 2 || flt.Paid == nil || !*flt.Paid || !flt.OnlyAvailable ||
		flt.RangeStart == nil || flt.RangeEnd == nil {
		t.Errorf("filter = %+v", flt)
	}
	if f.events.sortBy != event.ByViews || f.events.page != (paging.Page{From: 1, Size: 3}) {
		t.Errorf("sort=%q page=%+v", f.events.sortBy, f.events.page)
	}
	if f.events.visit.URI != "/events" || f.events.visit.IP != "127.0.0.1" {
		t.Errorf("visit = %+v", f.events.visit)
	}

	f.do(t, http.MethodGet, "/events", "")
	if f.events.sortBy != event.ByEventDate || f.events.publicFilter.Paid != nil || f.events.publicFilter.OnlyAvailable {
		t.Errorf("defaults: sort=%q filter=%+v", f.events.sortBy, f.events.publicFilter)
	}

	for _, q := range []string{"sort=RANDOM", "paid=maybe", "onlyAvailable=2", "categories=x", "rangeStart=вчера", "size=0"} {
		if resp := f.do(t, http.MethodGet, "/events?"+q, ""); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", q, resp.StatusCode)
		}
	}
}

func TestGetPublicEvent(t *testing.T) {
	f := newFixture(t, fakePinger{})
	resp := f.do(t, http.MethodGet, "/events/3", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	body := decode[map[string]any](t, resp)
	if body["state"] != "PUBLISHED" || body["publishedOn"] != "2031-05-01 17:30:00" || body["views"] != float64(4) {
		t.Errorf("body = %v", body)
	}
	if f.events.eventID != 3 || f.events.visit.URI != "/events/3" {
		t.Errorf("service saw event=%d visit=%+v", f.events.eventID, f.events.visit)
	}
	if resp := f.do(t, http.MethodGet, "/events/x", ""); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("bad id: status = %d, want 400", resp.StatusCode)
	}
	f.events.err = apperr.New(apperr.NotFound, "no")
	if resp := f.do(t, http.MethodGet, "/events/3", ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404", resp.StatusCode)
	}
}
