package addposition

import (
	"context"

	"github.com/google/uuid"

	tripv1 "github.com/olgapark/avito-labs/internal/generated/trip/v1"
	"github.com/olgapark/avito-labs/internal/grpc/domainerror"
	"github.com/olgapark/avito-labs/internal/grpc/trip/convert"
	"github.com/olgapark/avito-labs/internal/model"
)

type usecase interface {
	Save(context.Context, uuid.UUID, model.PositionData) (model.Position, error)
}

type Handler struct{ usecase usecase }

func New(usecase usecase) *Handler { return &Handler{usecase: usecase} }

func (h *Handler) AddPosition(ctx context.Context, request *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	id, err := convert.UUID("trip_id", request.GetTripId())
	if err != nil {
		return nil, domainerror.Status(err)
	}
	input, err := convert.PositionData(request)
	if err != nil {
		return nil, domainerror.Status(err)
	}
	position, err := h.usecase.Save(ctx, id, input)
	if err != nil {
		return nil, domainerror.Status(err)
	}
	return convert.Position(position), nil
}
