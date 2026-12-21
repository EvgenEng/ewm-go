package paging_test

import (
	"testing"
	"time"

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

func TestCursorRoundTrip(t *testing.T) {
	at := time.Date(2027, 1, 2, 3, 4, 5, 678000, time.UTC)
	for _, c := range []paging.Cursor{
		{Kind: paging.ByID, ID: 7},
		{Kind: paging.ByCreated, ID: 8, At: at},
		{Kind: paging.ByDate, ID: 9, At: at},
		{Kind: paging.ByViews, ID: 10, At: at, Views: 123456},
	} {
		got, err := paging.Decode(c.Encode(), c.Kind)
		if err != nil || got != c {
			t.Errorf("round trip of %+v = %+v, %v", c, got, err)
		}
	}
}

func TestDecodeRejectsForeignAndBrokenTokens(t *testing.T) {
	byDate := paging.Cursor{Kind: paging.ByDate, ID: 1, At: time.Unix(0, 0)}.Encode()
	for name, token := range map[string]string{
		"another list": byDate,
		"empty":        "",
		"not base64":   "%%%",
		"not json":     "bm90IGpzb24",
		"no id":        "eyJrIjoiaWQiLCJpIjowfQ",
	} {
		if _, err := paging.Decode(token, paging.ByID); err == nil {
			t.Errorf("%s: token %q was accepted", name, token)
		}
	}
	if _, err := paging.Decode(paging.Cursor{Kind: paging.ByID, ID: 3}.Encode(), paging.ByViews); err == nil {
		t.Error("an id cursor was accepted by a views list")
	}
}

func TestAfterKeepsSizeLimits(t *testing.T) {
	c := paging.Cursor{Kind: paging.ByID, ID: 5}
	p, err := paging.After(c, 20)
	if err != nil || p.From != 0 || p.Size != 20 || p.After == nil || *p.AfterID() != 5 {
		t.Errorf("After = %+v, %v", p, err)
	}
	if _, err := paging.After(c, 0); err == nil {
		t.Error("size 0 was accepted")
	}
	if (paging.Page{}).AfterID() != nil || (paging.Page{}).AfterAt() != nil || (paging.Page{}).AfterViews() != nil {
		t.Error("a page without a cursor must have no keys")
	}
}
