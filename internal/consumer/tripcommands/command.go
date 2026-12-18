package tripcommands

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/olgapark/avito-labs/internal/model"
)

var errInvalidCommand = errors.New("expected a JSON command with UUIDs, both points, price and issued_at")

type point struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

func (p *point) complete() bool { return p != nil && p.Latitude != nil && p.Longitude != nil }

func decode(data []byte) (uuid.UUID, model.CreateTrip, error) {
	var command struct {
		ID       uuid.UUID  `json:"command_id"`
		UserID   uuid.UUID  `json:"user_id"`
		DriverID uuid.UUID  `json:"driver_id"`
		Start    *point     `json:"start_point"`
		End      *point     `json:"end_point"`
		Price    *int64     `json:"price"`
		IssuedAt *time.Time `json:"issued_at"`
	}
	if err := json.Unmarshal(data, &command); err != nil {
		return uuid.Nil, model.CreateTrip{}, errInvalidCommand
	}
	if command.ID == uuid.Nil || command.Price == nil || command.IssuedAt == nil ||
		!command.Start.complete() || !command.End.complete() {
		return uuid.Nil, model.CreateTrip{}, errInvalidCommand
	}
	return command.ID, model.CreateTrip{
		UserID: command.UserID, DriverID: command.DriverID,
		StartLatitude: *command.Start.Latitude, StartLongitude: *command.Start.Longitude,
		EndLatitude: *command.End.Latitude, EndLongitude: *command.End.Longitude, Price: *command.Price,
	}, nil
}
