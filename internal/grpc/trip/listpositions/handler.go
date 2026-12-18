package listpositions

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/olgapark/avito-labs/internal/domain/trip"
	tripv1 "github.com/olgapark/avito-labs/internal/generated/trip/v1"
	"github.com/olgapark/avito-labs/internal/grpc/domainerror"
	"github.com/olgapark/avito-labs/internal/grpc/trip/convert"
	"github.com/olgapark/avito-labs/internal/model"
)

type usecase interface {
	List(context.Context, uuid.UUID) ([]model.Position, error)
}

type Handler struct{ usecase usecase }

func New(usecase usecase) *Handler { return &Handler{usecase: usecase} }

func (h *Handler) ListPositions(ctx context.Context, request *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	id, err := convert.UUID("trip_id", request.GetTripId())
	if err != nil {
		return nil, domainerror.Status(err)
	}
	filter, err := parseFilter(request)
	if err != nil {
		return nil, domainerror.Status(err)
	}
	positions, err := h.usecase.List(ctx, id)
	if err != nil {
		return nil, domainerror.Status(err)
	}
	return &tripv1.ListPositionsResponse{Positions: filter.apply(positions)}, nil
}

type positionFilter struct {
	from, to       time.Time
	hasFrom, hasTo bool
	limit          int
}

func parseFilter(request *tripv1.ListPositionsRequest) (positionFilter, error) {
	from, err := convert.ParseTime("from", request.GetFrom())
	if err != nil {
		return positionFilter{}, err
	}
	to, err := convert.ParseTime("to", request.GetTo())
	if err != nil {
		return positionFilter{}, err
	}
	hasFrom, hasTo := request.GetFrom() != nil, request.GetTo() != nil
	if hasFrom && hasTo && from.After(to) {
		return positionFilter{}, &trip.ValidationError{Field: "from", Message: "must not be after to"}
	}
	limit := int(request.GetLimit())
	if limit < 0 {
		return positionFilter{}, &trip.ValidationError{Field: "limit", Message: "must be non-negative"}
	}
	return positionFilter{from: from, to: to, hasFrom: hasFrom, hasTo: hasTo, limit: limit}, nil
}

func (f positionFilter) apply(positions []model.Position) []*tripv1.Position {
	result := make([]*tripv1.Position, 0)
	for _, position := range positions {
		if f.hasFrom && position.RecordedAt.Before(f.from) {
			continue
		}
		if f.hasTo && position.RecordedAt.After(f.to) {
			break
		}
		result = append(result, convert.Position(position))
		if f.limit > 0 && len(result) == f.limit {
			break
		}
	}
	return result
}
