package convert

import (
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/olgapark/avito-labs/internal/domain/trip"
	tripv1 "github.com/olgapark/avito-labs/internal/generated/trip/v1"
	"github.com/olgapark/avito-labs/internal/model"
)

func UUID(field, raw string) (uuid.UUID, error) {
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, &trip.ValidationError{Field: field, Message: "must be a non-zero UUID"}
	}
	return id, nil
}

func Create(request *tripv1.CreateTripRequest) (model.CreateTrip, error) {
	userID, err := UUID("user_id", request.GetUserId())
	if err != nil {
		return model.CreateTrip{}, err
	}
	driverID, err := UUID("driver_id", request.GetDriverId())
	if err != nil {
		return model.CreateTrip{}, err
	}
	start, end := request.GetStartPoint(), request.GetEndPoint()
	if start == nil || end == nil {
		return model.CreateTrip{}, &trip.ValidationError{Field: "start_point/end_point", Message: "both points are required"}
	}
	return model.CreateTrip{
		UserID: userID, DriverID: driverID, Price: request.GetPrice(),
		StartLatitude: start.GetLatitude(), StartLongitude: start.GetLongitude(),
		EndLatitude: end.GetLatitude(), EndLongitude: end.GetLongitude(),
	}, nil
}

func PositionData(request *tripv1.AddPositionRequest) (model.PositionData, error) {
	coordinates := request.GetCoordinates()
	if coordinates == nil {
		return model.PositionData{}, &trip.ValidationError{Field: "coordinates", Message: "is required"}
	}
	recordedAt, err := ParseTime("recorded_at", request.GetRecordedAt())
	if err != nil {
		return model.PositionData{}, err
	}
	if request.GetRecordedAt() == nil {
		return model.PositionData{}, &trip.ValidationError{Field: "recorded_at", Message: "is required"}
	}
	return model.PositionData{Latitude: coordinates.GetLatitude(), Longitude: coordinates.GetLongitude(), RecordedAt: recordedAt}, nil
}

func ParseTime(field string, value *timestamppb.Timestamp) (time.Time, error) {
	if value == nil {
		return time.Time{}, nil
	}
	if err := value.CheckValid(); err != nil {
		return time.Time{}, &trip.ValidationError{Field: field, Message: "must be a valid timestamp"}
	}
	return value.AsTime(), nil
}

func timestamp(value time.Time) *timestamppb.Timestamp {
	if value.IsZero() {
		return nil
	}
	return timestamppb.New(value)
}

func optionalTimestamp(value *time.Time) *timestamppb.Timestamp {
	if value == nil {
		return nil
	}
	return timestamp(*value)
}

func Trip(value model.Trip) *tripv1.Trip {
	state := tripv1.TripStatus_TRIP_STATUS_UNSPECIFIED
	switch value.Status {
	case trip.StatusActive:
		state = tripv1.TripStatus_TRIP_STATUS_ACTIVE
	case trip.StatusCompleted:
		state = tripv1.TripStatus_TRIP_STATUS_COMPLETED
	}
	return &tripv1.Trip{
		Id: value.ID.String(), UserId: value.UserID.String(), DriverId: value.DriverID.String(),
		Price: value.Price, Status: state, StartedAt: timestamp(value.StartedAt),
		FinishedAt: optionalTimestamp(value.FinishedAt), LastPositionAt: optionalTimestamp(value.LastPositionAt),
		StartPoint: &tripv1.Coordinates{Latitude: value.StartLatitude, Longitude: value.StartLongitude},
		EndPoint:   &tripv1.Coordinates{Latitude: value.EndLatitude, Longitude: value.EndLongitude},
	}
}

func Position(value model.Position) *tripv1.Position {
	return &tripv1.Position{
		Id: value.ID, TripId: value.TripID.String(), RecordedAt: timestamp(value.RecordedAt),
		Coordinates: &tripv1.Coordinates{Latitude: value.Latitude, Longitude: value.Longitude},
	}
}
