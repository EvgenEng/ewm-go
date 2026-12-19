package paging_test

import (
	"testing"

	"github.com/EvgenEng/ewm-go/internal/apperr"
	"github.com/EvgenEng/ewm-go/internal/ewm/paging"
)

func TestNew(t *testing.T) {
	got, err := paging.New(20, 5)
	if err != nil || got != (paging.Page{From: 20, Size: 5}) {
		t.Errorf("New(20, 5) = %+v, %v", got, err)
	}
	for _, tt := range []struct{ from, size int }{{-1, 10}, {0, 0}, {0, -3}, {0, paging.MaxSize + 1}} {
		_, err := paging.New(tt.from, tt.size)
		if kind, ok := apperr.KindOf(err); !ok || kind != apperr.Invalid {
			t.Errorf("New(%d, %d) err = %v, want invalid", tt.from, tt.size, err)
		}
	}
	if _, err := paging.New(0, paging.MaxSize); err != nil {
		t.Errorf("the maximum size was rejected: %v", err)
	}
}
