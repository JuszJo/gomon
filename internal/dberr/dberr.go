package dberr

import (
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Sentinels: what kind of failure it was.
var (
	ErrNotFound        = errors.New("not found")
	ErrUniqueViolation = errors.New("unique violation")
	ErrForeignKey      = errors.New("foreign key violation")
	ErrNotNull         = errors.New("not null violation")
	ErrCheckViolation  = errors.New("check violation")
	ErrInvalidInput    = errors.New("invalid input")
	ErrRetryable       = errors.New("retryable transaction failure")
)

// Postgres SQLSTATE codes.
const (
	codeNotNull       = "23502"
	codeForeignKey    = "23503"
	codeUnique        = "23505"
	codeCheck         = "23514"
	codeInvalidText   = "22P02"
	codeStringTooLong = "22001"
	codeSerialization = "40001"
	codeDeadlock      = "40P01"
)

// Error wraps the original error with its classification and details.
type DbError struct {
	Kind       error  // one of the sentinels above
	Code       string // SQLSTATE, empty for ErrNotFound
	Constraint string // constraint name, when Postgres reports one
	Table      string
	Column     string
	Detail     string // e.g. "Key (email)=(a@x.com) already exists."
	Err        error  // the original error
}

func (e *DbError) Error() string {
	if e.Constraint != "" {
		return fmt.Sprintf("%v (%s, constraint %s)", e.Kind, e.Code, e.Constraint)
	}
	return fmt.Sprintf("%v: %v", e.Kind, e.Err)
}

// Unwrap lets errors.Is match both the sentinel and the original error.
func (e *DbError) Unwrap() []error { return []error{e.Kind, e.Err} }

// Classify converts a database error into an *Error.
// Errors it doesn't recognize are returned unchanged, and nil stays nil.
func Classify(err error) error {
	if err == nil {
		return nil
	}

	if errors.Is(err, pgx.ErrNoRows) {
		return &DbError{Kind: ErrNotFound, Err: err}
	}

	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err
	}

	var kind error
	switch pgErr.Code {
	case codeUnique:
		kind = ErrUniqueViolation
	case codeForeignKey:
		kind = ErrForeignKey
	case codeNotNull:
		kind = ErrNotNull
	case codeCheck:
		kind = ErrCheckViolation
	case codeInvalidText, codeStringTooLong:
		kind = ErrInvalidInput
	case codeSerialization, codeDeadlock:
		kind = ErrRetryable
	default:
		return err
	}

	return &DbError{
		Kind:       kind,
		Code:       pgErr.Code,
		Constraint: pgErr.ConstraintName,
		Table:      pgErr.TableName,
		Column:     pgErr.ColumnName,
		Detail:     pgErr.Detail,
		Err:        err,
	}
}

// Constraint returns the violated constraint's name, or "" if there isn't one.
func Constraint(err error) string {
	var e *DbError
	if errors.As(err, &e) {
		return e.Constraint
	}
	return ""
}
