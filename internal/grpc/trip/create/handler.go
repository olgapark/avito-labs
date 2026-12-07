package create

import (
	"context"

	tripv1 "github.com/olgapark/avito-labs/internal/generated/trip/v1"
	"github.com/olgapark/avito-labs/internal/grpc/domainerror"
	"github.com/olgapark/avito-labs/internal/grpc/trip/convert"
	"github.com/olgapark/avito-labs/internal/model"
)

type usecase interface {
	Execute(context.Context, model.CreateTrip) (model.Trip, error)
}

type Handler struct{ usecase usecase }

func New(usecase usecase) *Handler { return &Handler{usecase: usecase} }

func (h *Handler) CreateTrip(ctx context.Context, request *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	input, err := convert.Create(request)
	if err != nil {
		return nil, domainerror.Status(err)
	}
	created, err := h.usecase.Execute(ctx, input)
	if err != nil {
		return nil, domainerror.Status(err)
	}
	return convert.Trip(created), nil
}
