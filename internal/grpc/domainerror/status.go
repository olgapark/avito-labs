package domainerror

import (
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/olgapark/avito-labs/internal/domain/trip"
)

func Status(err error) error {
	switch validation, ok := errors.AsType[*trip.ValidationError](err); {
	case ok:
		return status.Error(codes.InvalidArgument, validation.Error())
	case errors.Is(err, trip.ErrTripNotFound):
		return status.Error(codes.NotFound, "trip not found")
	case errors.Is(err, trip.ErrTripCompleted):
		return status.Error(codes.FailedPrecondition, "trip already completed")
	case errors.Is(err, trip.ErrDriverBusy):
		return status.Error(codes.AlreadyExists, "driver already has an active trip")
	default:
		return internalError{cause: err}
	}
}

type internalError struct{ cause error }

func (e internalError) Error() string { return "internal server error" }
func (e internalError) Unwrap() error { return e.cause }

func (e internalError) GRPCStatus() *status.Status {
	return status.New(codes.Internal, e.Error())
}
