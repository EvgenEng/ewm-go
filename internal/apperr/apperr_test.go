package apperr_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/EvgenEng/ewm-go/internal/apperr"
)

func TestKindOf(t *testing.T) {
	err := apperr.New(apperr.Conflict, "user %q already exists", "a@b.c")
	wrapped := fmt.Errorf("create user: %w", err)

	kind, ok := apperr.KindOf(wrapped)
	if !ok || kind != apperr.Conflict {
		t.Errorf("KindOf = %v, %v", kind, ok)
	}
	if msg, _ := apperr.Message(wrapped); msg != `user "a@b.c" already exists` {
		t.Errorf("Message = %q", msg)
	}
}

func TestUnclassifiedErrors(t *testing.T) {
	err := errors.New("connection refused")
	if _, ok := apperr.KindOf(err); ok {
		t.Error("KindOf classified a plain error")
	}
	if _, ok := apperr.Message(err); ok {
		t.Error("Message exposed a plain error")
	}
	if _, ok := apperr.KindOf(nil); ok {
		t.Error("KindOf classified nil")
	}
}

func TestKindString(t *testing.T) {
	for kind, want := range map[apperr.Kind]string{
		apperr.Invalid: "invalid", apperr.NotFound: "not found", apperr.Conflict: "conflict",
		apperr.Unauthorized: "unauthorized", apperr.Forbidden: "forbidden", 0: "unknown",
	} {
		if got := kind.String(); got != want {
			t.Errorf("Kind(%d) = %q, want %q", int(kind), got, want)
		}
	}
}
