package trip_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/olgapark/avito-labs/internal/domain/trip"
	tripv1 "github.com/olgapark/avito-labs/internal/generated/trip/v1"
	tripgrpc "github.com/olgapark/avito-labs/internal/grpc/trip"
	"github.com/olgapark/avito-labs/internal/model"
)

func TestServer_TripRPCs(t *testing.T) {
	tripID := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	userID := uuid.MustParse("00000000-0000-4000-8000-000000000002")
	driverID := uuid.MustParse("00000000-0000-4000-8000-000000000003")
	startedAt := time.Date(2026, time.November, 19, 9, 0, 0, 0, time.UTC)
	finishedAt := startedAt.Add(time.Minute)
	data := model.CreateTrip{UserID: userID, DriverID: driverID, Price: 50}
	active := model.Trip{ID: tripID, Data: data, Status: trip.StatusActive, StartedAt: startedAt}
	completed := active
	completed.Status = trip.StatusCompleted
	completed.FinishedAt = &finishedAt
	positionData := model.PositionData{Latitude: 9, Longitude: 2, RecordedAt: startedAt}
	position := model.Position{ID: 1, TripID: tripID, PositionData: positionData}

	wantActive := &tripv1.Trip{
		Id: tripID.String(), UserId: userID.String(), DriverId: driverID.String(), Price: data.Price,
		StartPoint: &tripv1.Coordinates{}, EndPoint: &tripv1.Coordinates{},
		Status: tripv1.TripStatus_TRIP_STATUS_ACTIVE, StartedAt: timestamppb.New(startedAt),
	}
	wantCompleted := proto.CloneOf(wantActive)
	wantCompleted.Status = tripv1.TripStatus_TRIP_STATUS_COMPLETED
	wantCompleted.FinishedAt = timestamppb.New(finishedAt)
	wantPosition := &tripv1.Position{
		Id: position.ID, TripId: tripID.String(), RecordedAt: timestamppb.New(startedAt),
		Coordinates: &tripv1.Coordinates{Latitude: positionData.Latitude, Longitude: positionData.Longitude},
	}

	methods := []struct {
		name    string
		call    func(t *testing.T, usecaseErr error) (proto.Message, error)
		wantRes proto.Message
	}{
		{
			name: "CreateTrip",
			call: func(t *testing.T, usecaseErr error) (proto.Message, error) {
				usecase := NewMockcreator(gomock.NewController(t))
				usecase.EXPECT().Execute(gomock.Any(), data).Return(active, usecaseErr)
				server := tripgrpc.New(usecase, nil, nil, nil)

				return server.CreateTrip(t.Context(), &tripv1.CreateTripRequest{
					UserId: userID.String(), DriverId: driverID.String(), Price: data.Price,
					StartPoint: &tripv1.Coordinates{}, EndPoint: &tripv1.Coordinates{},
				})
			},
			wantRes: wantActive,
		},
		{
			name: "GetTrip",
			call: func(t *testing.T, usecaseErr error) (proto.Message, error) {
				usecase := NewMocktripOperation(gomock.NewController(t))
				usecase.EXPECT().Execute(gomock.Any(), tripID).Return(active, usecaseErr)
				server := tripgrpc.New(nil, usecase, nil, nil)

				return server.GetTrip(t.Context(), &tripv1.GetTripRequest{TripId: tripID.String()})
			},
			wantRes: wantActive,
		},
		{
			name: "FinishTrip",
			call: func(t *testing.T, usecaseErr error) (proto.Message, error) {
				usecase := NewMocktripOperation(gomock.NewController(t))
				usecase.EXPECT().Execute(gomock.Any(), tripID).Return(completed, usecaseErr)
				server := tripgrpc.New(nil, nil, usecase, nil)

				return server.FinishTrip(t.Context(), &tripv1.FinishTripRequest{TripId: tripID.String()})
			},
			wantRes: wantCompleted,
		},
		{
			name: "AddPosition",
			call: func(t *testing.T, usecaseErr error) (proto.Message, error) {
				usecase := NewMockpositions(gomock.NewController(t))
				usecase.EXPECT().Save(gomock.Any(), tripID, positionData).Return(position, usecaseErr)
				server := tripgrpc.New(nil, nil, nil, usecase)

				return server.AddPosition(t.Context(), &tripv1.AddPositionRequest{
					TripId: tripID.String(), Coordinates: wantPosition.GetCoordinates(), RecordedAt: timestamppb.New(startedAt),
				})
			},
			wantRes: wantPosition,
		},
		{
			name: "ListPositions",
			call: func(t *testing.T, usecaseErr error) (proto.Message, error) {
				usecase := NewMockpositions(gomock.NewController(t))
				usecase.EXPECT().List(gomock.Any(), tripID).Return([]model.Position{position}, usecaseErr)
				server := tripgrpc.New(nil, nil, nil, usecase)

				return server.ListPositions(t.Context(), &tripv1.ListPositionsRequest{TripId: tripID.String()})
			},
			wantRes: &tripv1.ListPositionsResponse{Positions: []*tripv1.Position{wantPosition}},
		},
	}

	tests := []struct {
		name       string
		usecaseErr error
		wantCode   codes.Code
	}{
		{name: "успешный ответ", wantCode: codes.OK},
		{name: "ошибка валидации", usecaseErr: &trip.ValidationError{Field: "price", Message: "must be non-negative"}, wantCode: codes.InvalidArgument},
		{name: "поездка не найдена", usecaseErr: trip.ErrTripNotFound, wantCode: codes.NotFound},
		{name: "поездка завершена", usecaseErr: trip.ErrTripCompleted, wantCode: codes.FailedPrecondition},
		{name: "водитель занят", usecaseErr: trip.ErrDriverBusy, wantCode: codes.AlreadyExists},
		{name: "внутренняя ошибка", usecaseErr: assert.AnError, wantCode: codes.Internal},
	}

	for _, method := range methods {
		for _, tt := range tests {
			t.Run(method.name+"/"+tt.name, func(t *testing.T) {
				got, err := method.call(t, tt.usecaseErr)

				assert.Equal(t, tt.wantCode, status.Code(err))
				if tt.wantCode == codes.OK {
					assert.Truef(t, proto.Equal(method.wantRes, got), "получено %v, ожидалось %v", got, method.wantRes)
				}
			})
		}
	}
}
