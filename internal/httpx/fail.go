package httpx

import (
	"log/slog"
	"net/http"

	"github.com/EvgenEng/ewm-go/internal/apperr"
)

// Reasons returned with each class of error, as in the EWM specifications.
const (
	reasonInvalid  = "Incorrectly made request."
	reasonNotFound = "The required object was not found."
	reasonConflict = "Integrity constraint has been violated."
	reasonUnauth   = "Authentication is required."
	reasonForbid   = "For the requested operation the conditions are not met."
	reasonInternal = "Unexpected error."
)

// Fail writes the response for err. Errors classified by apperr become 400,
// 404 or 409 with their own message; anything else is logged and reported to
// the client as an opaque 500, so that internal details never leak.
func Fail(log *slog.Logger, w http.ResponseWriter, r *http.Request, err error) {
	kind, ok := apperr.KindOf(err)
	if !ok {
		log.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		WriteError(w, r, http.StatusInternalServerError, reasonInternal, "internal server error")
		return
	}

	msg, _ := apperr.Message(err)
	switch kind {
	case apperr.Invalid:
		WriteError(w, r, http.StatusBadRequest, reasonInvalid, msg)
	case apperr.NotFound:
		WriteError(w, r, http.StatusNotFound, reasonNotFound, msg)
	case apperr.Conflict:
		WriteError(w, r, http.StatusConflict, reasonConflict, msg)
	case apperr.Unauthorized:
		w.Header().Set("WWW-Authenticate", `Bearer realm="ewm"`)
		WriteError(w, r, http.StatusUnauthorized, reasonUnauth, msg)
	case apperr.Forbidden:
		WriteError(w, r, http.StatusForbidden, reasonForbid, msg)
	}
}
