package request_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/request"
)

func wantKind(t *testing.T, err error, want apperr.Kind) {
	t.Helper()
	kind, ok := apperr.KindOf(err)
	if !ok || kind != want {
		t.Fatalf("err = %v, want an error of kind %v", err, want)
	}
}

func info(mutate func(*request.EventInfo)) request.EventInfo {
	i := request.EventInfo{ID: 1, InitiatorID: 10, Published: true, Limit: 2, Moderation: true}
	if mutate != nil {
		mutate(&i)
	}
	return i
}

func TestStatusForNew(t *testing.T) {
	tests := []struct {
		name    string
		info    request.EventInfo
		user    int64
		want    request.Status
		wantErr apperr.Kind
	}{
		{"moderated event waits", info(nil), 5, request.Pending, 0},
		{"no moderation confirms at once", info(func(i *request.EventInfo) { i.Moderation = false }), 5, request.Confirmed, 0},
		{"no limit confirms at once", info(func(i *request.EventInfo) { i.Limit = 0 }), 5, request.Confirmed, 0},
		{"initiator", info(nil), 10, "", apperr.Conflict},
		{"unpublished", info(func(i *request.EventInfo) { i.Published = false }), 5, "", apperr.Conflict},
		{"full", info(func(i *request.EventInfo) { i.Confirmed = 2 }), 5, "", apperr.Conflict},
		{"last free place", info(func(i *request.EventInfo) { i.Confirmed = 1 }), 5, request.Pending, 0},
		{"full without moderation", info(func(i *request.EventInfo) { i.Moderation = false; i.Confirmed = 2 }), 5, "", apperr.Conflict},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := request.StatusForNew(tt.info, tt.user)
			if tt.wantErr != 0 {
				wantKind(t, err, tt.wantErr)
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("status = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func pending(ids ...int64) []request.Request {
	var out []request.Request
	for _, id := range ids {
		out = append(out, request.Request{ID: id, Event: 1, Requester: 100 + id, Status: request.Pending})
	}
	return out
}

// outcome is the list of "id:status" of the changed requests.
func outcome(changed []request.Request) []string {
	var out []string
	for _, r := range changed {
		out = append(out, string(rune('0'+r.ID))+":"+string(r.Status))
	}
	return out
}

func TestModerate(t *testing.T) {
	all := pending(1, 2, 3, 4)
	all = append(all, request.Request{ID: 5, Event: 1, Status: request.Confirmed})
	tests := []struct {
		name     string
		info     request.EventInfo
		user     int64
		ids      []int64
		decision request.Status
		want     []string
		wantErr  apperr.Kind
	}{
		{
			"confirm one", info(func(i *request.EventInfo) { i.Limit = 5 }), 10,
			[]int64{2},
			request.Confirmed,
			[]string{"2:CONFIRMED"},
			0,
		},
		{
			"reject some", info(nil), 10,
			[]int64{3, 1},
			request.Rejected,
			[]string{"1:REJECTED", "3:REJECTED"},
			0,
		},
		{
			"limit exhausted rejects the rest", info(nil), 10,
			[]int64{1, 2},
			request.Confirmed,
			[]string{"1:CONFIRMED", "2:CONFIRMED", "3:REJECTED", "4:REJECTED"},
			0,
		},
		{
			"too many chosen: the overflow is rejected", info(func(i *request.EventInfo) { i.Limit = 3; i.Confirmed = 1 }), 10,
			[]int64{4, 3, 2},
			request.Confirmed,
			[]string{"2:CONFIRMED", "3:CONFIRMED", "4:REJECTED", "1:REJECTED"},
			0,
		},
		{
			"no limit confirms everyone", info(func(i *request.EventInfo) { i.Limit = 0 }), 10,
			[]int64{1, 2, 3, 4},
			request.Confirmed,
			[]string{"1:CONFIRMED", "2:CONFIRMED", "3:CONFIRMED", "4:CONFIRMED"},
			0,
		},
		{
			"duplicates in the list count once", info(func(i *request.EventInfo) { i.Limit = 5 }), 10,
			[]int64{2, 2},
			request.Confirmed,
			[]string{"2:CONFIRMED"},
			0,
		},
		{"event is full already", info(func(i *request.EventInfo) { i.Confirmed = 2 }), 10, []int64{1}, request.Confirmed, nil, apperr.Conflict},
		{
			"rejecting works on a full event", info(func(i *request.EventInfo) { i.Confirmed = 2 }), 10,
			[]int64{1},
			request.Rejected,
			[]string{"1:REJECTED"},
			0,
		},
		{"not pending", info(nil), 10, []int64{5}, request.Confirmed, nil, apperr.Conflict},
		{"unknown request", info(nil), 10, []int64{9}, request.Confirmed, nil, apperr.NotFound},
		{"someone else's event", info(nil), 11, []int64{1}, request.Confirmed, nil, apperr.NotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			changed, err := request.Moderate(tt.info, tt.user, all, tt.ids, tt.decision)
			if tt.wantErr != 0 {
				wantKind(t, err, tt.wantErr)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := outcome(changed)
			slices.Sort(got)
			want := slices.Clone(tt.want)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("changed = %v, want %v", outcome(changed), tt.want)
			}
		})
	}
}

func TestModerateDoesNotChangeItsInput(t *testing.T) {
	all := pending(1, 2)
	ids := []int64{2, 1}
	if _, err := request.Moderate(info(nil), 10, all, ids, request.Confirmed); err != nil {
		t.Fatal(err)
	}
	if all[0].Status != request.Pending || all[1].Status != request.Pending || !slices.Equal(ids, []int64{2, 1}) {
		t.Errorf("input changed: %v %v", all, ids)
	}
}

func TestParseDecision(t *testing.T) {
	for _, s := range []string{"CONFIRMED", "REJECTED"} {
		if _, err := request.ParseDecision(s); err != nil {
			t.Errorf("ParseDecision(%q): %v", s, err)
		}
	}
	for _, s := range []string{"", "PENDING", "CANCELED", "confirmed"} {
		if _, err := request.ParseDecision(s); err == nil {
			t.Errorf("ParseDecision(%q) succeeded", s)
		}
	}
}

type fakeStore struct {
	err  error
	info request.EventInfo
	all  []request.Request
}

func (f *fakeStore) Create(_ context.Context, eventID, requesterID int64, created time.Time, decide func(request.EventInfo) (request.Status, error)) (request.Request, error) {
	if f.err != nil {
		return request.Request{}, f.err
	}
	status, err := decide(f.info)
	return request.Request{ID: 1, Event: eventID, Requester: requesterID, Created: created, Status: status}, err
}

func (f *fakeStore) ListByRequester(context.Context, int64) ([]request.Request, error) {
	return f.all, f.err
}

func (f *fakeStore) ListByEvent(_ context.Context, _ int64, allowed func(request.EventInfo) error) ([]request.Request, error) {
	if err := allowed(f.info); err != nil {
		return nil, err
	}
	return f.all, f.err
}

func (f *fakeStore) Cancel(_ context.Context, userID, requestID int64) (request.Request, error) {
	return request.Request{ID: requestID, Requester: userID, Status: request.Canceled}, f.err
}

func (f *fakeStore) Decide(_ context.Context, _ int64, decide func(request.EventInfo, []request.Request) ([]request.Request, error)) ([]request.Request, error) {
	if f.err != nil {
		return nil, f.err
	}
	return decide(f.info, f.all)
}

func TestService(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	store := &fakeStore{info: info(nil), all: pending(1, 2, 3)}
	svc := request.NewService(store, request.WithClock(func() time.Time { return now }))

	r, err := svc.Create(ctx, 5, 1)
	if err != nil || r.Status != request.Pending || !r.Created.Equal(now) || r.Requester != 5 {
		t.Errorf("Create = %+v, %v", r, err)
	}
	_, err = svc.Create(ctx, 10, 1)
	wantKind(t, err, apperr.Conflict)

	if list, err := svc.ListByUser(ctx, 5); err != nil || len(list) != 3 {
		t.Errorf("ListByUser = %v, %v", list, err)
	}
	if list, err := svc.ListByEvent(ctx, 10, 1); err != nil || len(list) != 3 {
		t.Errorf("ListByEvent = %v, %v", list, err)
	}
	_, err = svc.ListByEvent(ctx, 11, 1)
	wantKind(t, err, apperr.NotFound)

	if c, err := svc.Cancel(ctx, 5, 7); err != nil || c.Status != request.Canceled {
		t.Errorf("Cancel = %+v, %v", c, err)
	}

	res, err := svc.Moderate(ctx, 10, 1, []int64{1, 2}, request.Confirmed)
	if err != nil || len(res.Confirmed) != 2 || len(res.Rejected) != 1 {
		t.Errorf("Moderate = %+v, %v", res, err)
	}
	res, err = svc.Moderate(ctx, 10, 1, []int64{1}, request.Rejected)
	if err != nil || res.Confirmed == nil || len(res.Rejected) != 1 {
		t.Errorf("Moderate rejecting = %+v, %v", res, err)
	}
}

func TestServiceValidation(t *testing.T) {
	svc := request.NewService(&fakeStore{info: info(nil)})
	ctx := context.Background()
	for _, ids := range [][]int64{nil, {}, {0}, {1, -2}} {
		_, err := svc.Moderate(ctx, 10, 1, ids, request.Confirmed)
		wantKind(t, err, apperr.Invalid)
	}
	_, err := svc.Moderate(ctx, 10, 1, []int64{1}, request.Pending)
	wantKind(t, err, apperr.Invalid)
}

func TestServiceWrapsStoreErrors(t *testing.T) {
	boom := errors.New("db down")
	svc := request.NewService(&fakeStore{err: boom, info: info(nil)})
	ctx := context.Background()

	checks := map[string]error{}
	_, checks["create"] = svc.Create(ctx, 1, 1)
	_, checks["list user"] = svc.ListByUser(ctx, 1)
	_, checks["list event"] = svc.ListByEvent(ctx, 10, 1)
	_, checks["cancel"] = svc.Cancel(ctx, 1, 1)
	_, checks["moderate"] = svc.Moderate(ctx, 1, 1, []int64{1}, request.Confirmed)
	for name, err := range checks {
		if !errors.Is(err, boom) {
			t.Errorf("%s: err = %v, want it to wrap the store's error", name, err)
		}
	}
}
