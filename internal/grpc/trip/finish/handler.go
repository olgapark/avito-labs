package finish

import (
	"context"

	"github.com/google/uuid"

	tripv1 "github.com/olgapark/avito-labs/internal/generated/trip/v1"
	"github.com/olgapark/avito-labs/internal/grpc/domainerror"
	"github.com/olgapark/avito-labs/internal/grpc/trip/convert"
	"github.com/olgapark/avito-labs/internal/model"
)

type usecase interface {
	Execute(context.Context, uuid.UUID) (model.Trip, error)
}

type Handler struct{ usecase usecase }

func New(usecase usecase) *Handler { return &Handler{usecase: usecase} }

func (h *Handler) FinishTrip(ctx context.Context, request *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	id, err := convert.UUID("trip_id", request.GetTripId())
	if err != nil {
		return nil, domainerror.Status(err)
	}
	result, err := h.usecase.Execute(ctx, id)
	if err != nil {
		return nil, domainerror.Status(err)
	}
	return convert.Trip(result), nil
}
