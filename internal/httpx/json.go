package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/EvgenEng/ewm-go/internal/apperr"
)

// maxBodyBytes bounds the request bodies the services are willing to read.
const maxBodyBytes = 1 << 20

// WriteJSON writes v as a JSON response with the given status code.
func WriteJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.WarnContext(r.Context(), "write response", "err", err)
	}
}

// WriteError writes an APIError for the given status code.
func WriteError(w http.ResponseWriter, r *http.Request, status int, reason, message string) {
	WriteJSON(w, r, status, newAPIError(status, reason, message, time.Now()))
}

// DecodeJSON reads a single JSON document from the request body into dst.
// Unknown fields and trailing data are rejected.
func DecodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return describeDecodeError(err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return apperr.New(apperr.Invalid, "request body must contain a single JSON object")
	}
	return nil
}

func describeDecodeError(err error) error {
	var (
		syntax  *json.SyntaxError
		typeErr *json.UnmarshalTypeError
		tooBig  *http.MaxBytesError
	)
	switch {
	case errors.Is(err, io.EOF):
		return apperr.New(apperr.Invalid, "request body is empty")
	case errors.Is(err, io.ErrUnexpectedEOF):
		return apperr.New(apperr.Invalid, "malformed JSON: unexpected end of body")
	case errors.As(err, &syntax):
		return apperr.New(apperr.Invalid, "malformed JSON at position %d", syntax.Offset)
	case errors.As(err, &typeErr):
		return apperr.New(apperr.Invalid, "field %q must be of type %s", typeErr.Field, typeErr.Type)
	case errors.As(err, &tooBig):
		return apperr.New(apperr.Invalid, "request body is larger than %d bytes", tooBig.Limit)
	default:
		return apperr.New(apperr.Invalid, "invalid request body: %v", err)
	}
}
