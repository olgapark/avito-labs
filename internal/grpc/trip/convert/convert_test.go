package convert_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/olgapark/avito-labs/internal/domain/trip"
	tripv1 "github.com/olgapark/avito-labs/internal/generated/trip/v1"
	"github.com/olgapark/avito-labs/internal/grpc/trip/convert"
	"github.com/olgapark/avito-labs/internal/model"
)

func TestTrip(t *testing.T) {
	tripID := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	userID := uuid.MustParse("00000000-0000-4000-8000-000000000002")
	driverID := uuid.MustParse("00000000-0000-4000-8000-000000000003")
	startedAt := time.Date(2026, time.November, 19, 9, 0, 0, 0, time.UTC)
	finishedAt := startedAt.Add(time.Minute)
	lastPositionAt := startedAt.Add(time.Second)
	data := model.CreateTrip{UserID: userID, DriverID: driverID, Price: 42, StartLatitude: 55, EndLongitude: 38}

	wantActive := &tripv1.Trip{
		Id: tripID.String(), UserId: userID.String(), DriverId: driverID.String(), Price: data.Price,
		StartPoint: &tripv1.Coordinates{Latitude: 55}, EndPoint: &tripv1.Coordinates{Longitude: 38},
		Status: tripv1.TripStatus_TRIP_STATUS_ACTIVE,
	}
	wantCompleted := proto.CloneOf(wantActive)
	wantCompleted.Status = tripv1.TripStatus_TRIP_STATUS_COMPLETED
	wantCompleted.StartedAt = timestamppb.New(startedAt)
	wantCompleted.FinishedAt = timestamppb.New(finishedAt)
	wantCompleted.LastPositionAt = timestamppb.New(lastPositionAt)

	tests := []struct {
		name    string
		in      model.Trip
		wantRes *tripv1.Trip
	}{
		{
			name: "поездка с временными метками",
			in: model.Trip{
				ID: tripID, Data: data, Status: trip.StatusCompleted, StartedAt: startedAt,
				FinishedAt: &finishedAt, LastPositionAt: &lastPositionAt,
			},
			wantRes: wantCompleted,
		},
		{
			name:    "нулевые и отсутствующие временные метки",
			in:      model.Trip{ID: tripID, Data: data, Status: trip.StatusActive, FinishedAt: new(time.Time)},
			wantRes: wantActive,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := convert.Trip(tt.in)

			assert.Truef(t, proto.Equal(tt.wantRes, got), "получено %v, ожидалось %v", got, tt.wantRes)
		})
	}
}

func TestCreate(t *testing.T) {
	userID := uuid.MustParse("00000000-0000-4000-8000-000000000002")
	driverID := uuid.MustParse("00000000-0000-4000-8000-000000000003")

	tests := []struct {
		name    string
		in      *tripv1.CreateTripRequest
		wantRes model.CreateTrip
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "запрос на создание поездки",
			in: &tripv1.CreateTripRequest{
				UserId: userID.String(), DriverId: driverID.String(), Price: 42,
				StartPoint: &tripv1.Coordinates{Latitude: 55}, EndPoint: &tripv1.Coordinates{Longitude: 38},
			},
			wantRes: model.CreateTrip{UserID: userID, DriverID: driverID, Price: 42, StartLatitude: 55, EndLongitude: 38},
			wantErr: assert.NoError,
		},
		{name: "отсутствующий запрос", wantErr: assert.Error},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := convert.Create(tt.in)

			tt.wantErr(t, err)
			assert.Equal(t, tt.wantRes, got)
		})
	}
}

func TestPosition(t *testing.T) {
	tripID := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	recordedAt := time.Date(2026, time.November, 19, 9, 5, 0, 0, time.UTC)
	tests := []struct {
		name       string
		recordedAt time.Time
		wantTime   *timestamppb.Timestamp
	}{
		{name: "координаты со временем", recordedAt: recordedAt, wantTime: timestamppb.New(recordedAt)},
		{name: "нулевое время"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := convert.Position(model.Position{
				ID: 10, TripID: tripID,
				PositionData: model.PositionData{Latitude: 50, Longitude: 30, RecordedAt: tt.recordedAt},
			})

			assert.EqualValues(t, 10, got.GetId())
			assert.Equal(t, tripID.String(), got.GetTripId())
			assert.Equal(t, float64(50), got.GetCoordinates().GetLatitude())
			assert.Equal(t, float64(30), got.GetCoordinates().GetLongitude())
			assert.Equal(t, tt.wantTime, got.GetRecordedAt())
		})
	}
}

func TestPositionData(t *testing.T) {
	recordedAt := time.Date(2026, time.November, 19, 9, 5, 0, 0, time.UTC)
	coordinates := &tripv1.Coordinates{Latitude: 50, Longitude: 30}
	tests := []struct {
		name    string
		in      *tripv1.AddPositionRequest
		wantRes model.PositionData
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name:    "запрос на добавление координат",
			in:      &tripv1.AddPositionRequest{Coordinates: coordinates, RecordedAt: timestamppb.New(recordedAt)},
			wantRes: model.PositionData{Latitude: 50, Longitude: 30, RecordedAt: recordedAt},
			wantErr: assert.NoError,
		},
		{
			name:    "нулевое время",
			in:      &tripv1.AddPositionRequest{Coordinates: coordinates, RecordedAt: timestamppb.New(time.Time{})},
			wantRes: model.PositionData{Latitude: 50, Longitude: 30},
			wantErr: assert.NoError,
		},
		{
			name:    "отсутствующее время",
			in:      &tripv1.AddPositionRequest{Coordinates: coordinates},
			wantErr: assert.Error,
		},
		{name: "отсутствующий запрос", wantErr: assert.Error},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := convert.PositionData(tt.in)

			tt.wantErr(t, err)
			assert.Equal(t, tt.wantRes, got)
		})
	}
}
