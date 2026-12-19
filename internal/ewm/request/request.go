// Package request holds the requests of users to take part in events and the
// rules by which they are made, confirmed, rejected and withdrawn.
package request

import (
	"slices"
	"time"

	"github.com/EvgenEng/ewm-go/internal/apperr"
)

// Status is a step of the life cycle of a request.
type Status string

// The statuses of a request.
const (
	// Pending: waiting for the decision of the event's initiator.
	Pending Status = "PENDING"
	// Confirmed: the requester has a place.
	Confirmed Status = "CONFIRMED"
	// Rejected: refused by the initiator, or by a lack of places.
	Rejected Status = "REJECTED"
	// Canceled: withdrawn by the requester.
	Canceled Status = "CANCELED"
)

// ParseDecision converts the status an initiator wants to give to requests.
func ParseDecision(s string) (Status, error) {
	switch st := Status(s); st {
	case Confirmed, Rejected:
		return st, nil
	}
	return "", apperr.New(apperr.Invalid, "status: must be CONFIRMED or REJECTED")
}

// Request is a user's wish to take part in an event.
type Request struct {
	ID        int64
	Event     int64
	Requester int64
	Created   time.Time
	Status    Status
}

// EventInfo is what the rules need to know about an event, as it is at the
// moment of the decision.
type EventInfo struct {
	ID          int64
	InitiatorID int64
	Published   bool
	// Limit is the number of places; 0 means no limit.
	Limit int
	// Moderation: the initiator confirms requests by hand.
	Moderation bool
	// Confirmed is the number of requests that have a place now.
	Confirmed int
}

func (i EventInfo) full() bool {
	return i.Limit > 0 && i.Confirmed >= i.Limit
}

func (i EventInfo) notFound() error {
	return apperr.New(apperr.NotFound, "event with id=%d was not found", i.ID)
}

// StatusForNew decides what happens to a new request of the given user: it
// gets a place at once if the initiator need not confirm, or waits.
func StatusForNew(info EventInfo, requester int64) (Status, error) {
	switch {
	case info.InitiatorID == requester:
		return "", apperr.New(apperr.Conflict, "the initiator cannot take part in their own event")
	case !info.Published:
		return "", apperr.New(apperr.Conflict, "the event is not published")
	case info.full():
		return "", apperr.New(apperr.Conflict, "the event has no free places")
	case info.Limit == 0 || !info.Moderation:
		return Confirmed, nil
	}
	return Pending, nil
}

// Moderate applies the decision of the initiator to the requests ids, which
// are among the requests of the event, and returns the requests it changed
// with their new statuses, ordered by ID.
//
// Only pending requests can be decided. When confirming, requests that do not
// fit into the free places are rejected, and once the last place is taken,
// every other pending request of the event is rejected as well.
func Moderate(info EventInfo, userID int64, requests []Request, ids []int64, decision Status) ([]Request, error) {
	if info.InitiatorID != userID {
		return nil, info.notFound()
	}

	byID := make(map[int64]Request, len(requests))
	for _, r := range requests {
		byID[r.ID] = r
	}
	chosen := slices.Clone(ids)
	slices.Sort(chosen)
	chosen = slices.Compact(chosen)

	selected := make(map[int64]bool, len(chosen))
	for _, id := range chosen {
		r, ok := byID[id]
		if !ok {
			return nil, apperr.New(apperr.NotFound, "request with id=%d was not found in this event", id)
		}
		if r.Status != Pending {
			return nil, apperr.New(apperr.Conflict, "request with id=%d is not pending", id)
		}
		selected[id] = true
	}

	var changed []Request
	set := func(id int64, status Status) {
		r := byID[id]
		r.Status = status
		changed = append(changed, r)
	}

	if decision == Rejected {
		for _, id := range chosen {
			set(id, Rejected)
		}
		return changed, nil
	}

	if info.full() {
		return nil, apperr.New(apperr.Conflict, "the event has no free places")
	}
	for _, id := range chosen {
		if info.Limit == 0 || info.Confirmed < info.Limit {
			set(id, Confirmed)
			info.Confirmed++
		} else {
			set(id, Rejected)
		}
	}
	if info.full() {
		for _, r := range requests { // the places are gone: nobody else can wait
			if r.Status == Pending && !selected[r.ID] {
				set(r.ID, Rejected)
			}
		}
	}
	slices.SortFunc(changed, func(a, b Request) int { return int(a.ID - b.ID) })
	return changed, nil
}
