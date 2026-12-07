package trip

import (
	"context"

	"github.com/google/uuid"

	tripv1 "github.com/olgapark/avito-labs/internal/generated/trip/v1"
	"github.com/olgapark/avito-labs/internal/grpc/trip/addposition"
	"github.com/olgapark/avito-labs/internal/grpc/trip/create"
	"github.com/olgapark/avito-labs/internal/grpc/trip/finish"
	"github.com/olgapark/avito-labs/internal/grpc/trip/get"
	"github.com/olgapark/avito-labs/internal/grpc/trip/listpositions"
	"github.com/olgapark/avito-labs/internal/model"
)

//go:generate go tool mockgen -source server.go -destination mocks_test.go -package trip_test

type creator interface {
	Execute(context.Context, model.CreateTrip) (model.Trip, error)
}

type tripOperation interface {
	Execute(context.Context, uuid.UUID) (model.Trip, error)
}

type positions interface {
	Save(context.Context, uuid.UUID, model.PositionData) (model.Position, error)
	List(context.Context, uuid.UUID) ([]model.Position, error)
}

type Server struct {
	tripv1.UnimplementedTripServiceServer
	create *create.Handler
	get    *get.Handler
	finish *finish.Handler
	add    *addposition.Handler
	list   *listpositions.Handler
}

func New(createTrip creator, getTrip, finishTrip tripOperation, tripPositions positions) *Server {
	return &Server{
		create: create.New(createTrip), get: get.New(getTrip), finish: finish.New(finishTrip),
		add: addposition.New(tripPositions), list: listpositions.New(tripPositions),
	}
}

func (s *Server) CreateTrip(ctx context.Context, request *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	return s.create.CreateTrip(ctx, request)
}

func (s *Server) GetTrip(ctx context.Context, request *tripv1.GetTripRequest) (*tripv1.Trip, error) {
	return s.get.GetTrip(ctx, request)
}

func (s *Server) FinishTrip(ctx context.Context, request *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	return s.finish.FinishTrip(ctx, request)
}

func (s *Server) AddPosition(ctx context.Context, request *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	return s.add.AddPosition(ctx, request)
}

func (s *Server) ListPositions(ctx context.Context, request *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	return s.list.ListPositions(ctx, request)
}
