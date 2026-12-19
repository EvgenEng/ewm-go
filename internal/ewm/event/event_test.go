package event_test

import (
	"strings"
	"testing"
	"time"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/category"
	"github.com/EvgenEng/ewm-go/internal/ewm/event"
)

var now = time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

func wantKind(t *testing.T, err error, want apperr.Kind) {
	t.Helper()
	kind, ok := apperr.KindOf(err)
	if !ok || kind != want {
		t.Fatalf("err = %v, want an error of kind %v", err, want)
	}
}

func ptr[T any](v T) *T { return &v }

func stored(state event.State, date time.Time) event.Event {
	return event.Event{
		ID: 5, Title: "Концерт", Annotation: strings.Repeat("а", 30), Description: strings.Repeat("б", 30),
		Category:  category.Category{ID: 1, Name: "Музыка"},
		Initiator: event.Initiator{ID: 10, Name: "Автор"},
		EventDate: date, State: state,
	}
}

func TestNewInputValidation(t *testing.T) {
	good := event.NewInput{
		Title: "Концерт", Annotation: strings.Repeat("а", 20), Description: strings.Repeat("б", 20),
		CategoryID: 1, EventDate: now.Add(3 * time.Hour),
	}
	tests := []struct {
		name   string
		mutate func(*event.NewInput)
		want   apperr.Kind
	}{
		{"short title", func(in *event.NewInput) { in.Title = "ab" }, apperr.Invalid},
		{"long title", func(in *event.NewInput) { in.Title = strings.Repeat("я", 121) }, apperr.Invalid},
		{"blank title", func(in *event.NewInput) { in.Title = "   " }, apperr.Invalid},
		{"short annotation", func(in *event.NewInput) { in.Annotation = "мало" }, apperr.Invalid},
		{"long description", func(in *event.NewInput) { in.Description = strings.Repeat("я", 7001) }, apperr.Invalid},
		{"no category", func(in *event.NewInput) { in.CategoryID = 0 }, apperr.Invalid},
		{"bad lat", func(in *event.NewInput) { in.Location.Lat = 91 }, apperr.Invalid},
		{"bad lon", func(in *event.NewInput) { in.Location.Lon = -181 }, apperr.Invalid},
		{"negative limit", func(in *event.NewInput) { in.ParticipantLimit = -1 }, apperr.Invalid},
		{"no date", func(in *event.NewInput) { in.EventDate = time.Time{} }, apperr.Invalid},
		{"too soon", func(in *event.NewInput) { in.EventDate = now.Add(time.Hour + 59*time.Minute) }, apperr.Conflict},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := good
			tt.mutate(&in)
			_, err := event.NewService(nil, event.WithClock(func() time.Time { return now })).Create(t.Context(), 1, in)
			wantKind(t, err, tt.want)
		})
	}
}

func TestChangedByAuthor(t *testing.T) {
	future := now.Add(24 * time.Hour)
	tests := []struct {
		name      string
		event     event.Event
		user      int64
		patch     event.Patch
		action    event.UserAction
		wantState event.State
		wantErr   apperr.Kind
	}{
		{
			name: "edit pending", event: stored(event.Pending, future), user: 10,
			patch: event.Patch{Title: ptr("Новое")}, wantState: event.Pending,
		},
		{
			name: "send canceled to review", event: stored(event.Canceled, future), user: 10,
			action: event.SendToReview, wantState: event.Pending,
		},
		{
			name: "cancel pending", event: stored(event.Pending, future), user: 10,
			action: event.CancelReview, wantState: event.Canceled,
		},
		{
			name: "published is final", event: stored(event.Published, future), user: 10,
			patch: event.Patch{Title: ptr("Новое")}, wantErr: apperr.Conflict,
		},
		{name: "someone else's", event: stored(event.Pending, future), user: 11, wantErr: apperr.NotFound},
		{
			name: "date too soon", event: stored(event.Pending, future), user: 10,
			patch: event.Patch{EventDate: ptr(now.Add(time.Hour))}, wantErr: apperr.Conflict,
		},
		{
			name: "date in time", event: stored(event.Pending, future), user: 10,
			patch: event.Patch{EventDate: ptr(now.Add(5 * time.Hour))}, wantState: event.Pending,
		},
		{
			name: "old date stays untouched", event: stored(event.Pending, now.Add(time.Hour)), user: 10,
			patch: event.Patch{Title: ptr("Новое")}, wantState: event.Pending,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.event.ChangedByAuthor(tt.user, tt.patch, tt.action, now)
			if tt.wantErr != 0 {
				wantKind(t, err, tt.wantErr)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.State != tt.wantState {
				t.Errorf("state = %s, want %s", got.State, tt.wantState)
			}
			if tt.patch.Title != nil && got.Title != *tt.patch.Title {
				t.Errorf("title = %q", got.Title)
			}
		})
	}
}

func TestChangedByAdmin(t *testing.T) {
	future := now.Add(24 * time.Hour)
	tests := []struct {
		name      string
		event     event.Event
		patch     event.Patch
		action    event.AdminAction
		wantState event.State
		published bool
		wantErr   apperr.Kind
	}{
		{
			name: "publish", event: stored(event.Pending, future), action: event.PublishEvent,
			wantState: event.Published, published: true,
		},
		{name: "publish canceled", event: stored(event.Canceled, future), action: event.PublishEvent, wantErr: apperr.Conflict},
		{name: "publish twice", event: stored(event.Published, future), action: event.PublishEvent, wantErr: apperr.Conflict},
		{
			name: "publish too late", event: stored(event.Pending, now.Add(30*time.Minute)),
			action: event.PublishEvent, wantErr: apperr.Conflict,
		},
		{
			name: "publish after moving the date", event: stored(event.Pending, now.Add(30*time.Minute)),
			patch: event.Patch{EventDate: ptr(future)}, action: event.PublishEvent,
			wantState: event.Published, published: true,
		},
		{name: "reject", event: stored(event.Pending, future), action: event.RejectEvent, wantState: event.Canceled},
		{name: "reject published", event: stored(event.Published, future), action: event.RejectEvent, wantErr: apperr.Conflict},
		{
			name: "edit without action keeps state", event: stored(event.Published, future),
			patch: event.Patch{Paid: ptr(true)}, wantState: event.Published,
		},
		{
			name: "edit of an old event is fine", event: stored(event.Pending, now.Add(time.Minute)),
			patch: event.Patch{Paid: ptr(true)}, wantState: event.Pending,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.event.ChangedByAdmin(tt.patch, tt.action, now)
			if tt.wantErr != 0 {
				wantKind(t, err, tt.wantErr)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.State != tt.wantState {
				t.Errorf("state = %s, want %s", got.State, tt.wantState)
			}
			if got.PublishedOn.IsZero() == tt.published {
				t.Errorf("PublishedOn = %v, published = %v", got.PublishedOn, tt.published)
			}
		})
	}
}

func TestPatchValidate(t *testing.T) {
	bad := []event.Patch{
		{Title: ptr("ab")},
		{Annotation: ptr("short")},
		{Description: ptr("short")},
		{CategoryID: ptr(int64(0))},
		{Location: &event.Location{Lat: 100}},
		{ParticipantLimit: ptr(-5)},
	}
	for _, p := range bad {
		wantKind(t, p.Validate(), apperr.Invalid)
	}
	if err := (event.Patch{}).Validate(); err != nil {
		t.Errorf("empty patch: %v", err)
	}
}

func TestParsers(t *testing.T) {
	if _, err := event.ParseState("DRAFT"); err == nil {
		t.Error("unknown state accepted")
	}
	if s, err := event.ParseState("PUBLISHED"); err != nil || s != event.Published {
		t.Errorf("ParseState = %v, %v", s, err)
	}
	if _, err := event.ParseUserAction("PUBLISH_EVENT"); err == nil {
		t.Error("admin action accepted for user")
	}
	if _, err := event.ParseAdminAction("SEND_TO_REVIEW"); err == nil {
		t.Error("user action accepted for admin")
	}
	for _, s := range []string{"", "SEND_TO_REVIEW", "CANCEL_REVIEW"} {
		if _, err := event.ParseUserAction(s); err != nil {
			t.Errorf("ParseUserAction(%q): %v", s, err)
		}
	}
	for _, s := range []string{"", "PUBLISH_EVENT", "REJECT_EVENT"} {
		if _, err := event.ParseAdminAction(s); err != nil {
			t.Errorf("ParseAdminAction(%q): %v", s, err)
		}
	}
}
