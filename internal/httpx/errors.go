package httpx

import (
	"errors"
	"log"
	"net/http"
	"regexp"
	"strings"

	"github.com/JuszJo/api-reliability/internal/dberr"
	"github.com/JuszJo/api-reliability/internal/response"
)

// HTTPError is your TS HttpError: an expected failure with its own status.
type HTTPError struct {
	Status  int
	Message string
}

func (e *HTTPError) Error() string { return e.Message }

var keyRe = regexp.MustCompile(`Key \((.+?)\)=\(`)
var wrappedRe = regexp.MustCompile(`^\w+\((\w+)\)$`) // lower(email) -> email

// duplicateMessage builds "Specified email already exists" from the pg detail.
func duplicateMessage(err error) string {
	var dbErr *dberr.DbError
	if errors.As(err, &dbErr) {
		if m := keyRe.FindStringSubmatch(dbErr.Detail); m != nil {
			fields := strings.Split(m[1], ", ")
			for i, f := range fields {
				if w := wrappedRe.FindStringSubmatch(f); w != nil {
					fields[i] = w[1]
				}
			}
			return "Specified " + strings.Join(fields, ", ") + " already exists"
		}
	}
	return "already exists"
}

func HandleError(w http.ResponseWriter, err error) {
	// 1. Expected failures that carry their own status
	var httpErr *HTTPError
	if errors.As(err, &httpErr) {
		response.WriteJSON(w, httpErr.Status, map[string]string{"message": httpErr.Message})
		return
	}

	// 2. Database errors
	err = dberr.Classify(err)

	switch {
	case errors.Is(err, dberr.ErrNotFound):
		response.WriteJSON(w, http.StatusNotFound, map[string]string{"message": "resource not found"})
	case errors.Is(err, dberr.ErrUniqueViolation):
		response.WriteJSON(w, http.StatusConflict, map[string]string{"message": duplicateMessage(err)})
	case errors.Is(err, dberr.ErrForeignKey):
		response.WriteJSON(w, http.StatusBadRequest, map[string]string{"message": "referenced item does not exist"})
	case errors.Is(err, dberr.ErrCheckViolation),
		errors.Is(err, dberr.ErrNotNull),
		errors.Is(err, dberr.ErrInvalidInput):
		log.Println("invalid/constraint:", err)
		response.WriteJSON(w, http.StatusBadRequest, map[string]string{"message": "invalid input"})
	default:
		log.Println("unhandled error:", err)
		response.WriteJSON(w, http.StatusInternalServerError, map[string]string{"message": "something went wrong, please try again later"})
	}
}
