package finish

import (
	"context"

	"github.com/google/uuid"

	"github.com/olgapark/avito-labs/internal/model"
)

type publisher interface {
	TripCompleted(context.Context, model.Trip)
}

type WithEvents struct {
	finish *Usecase
	events publisher
}

func PublishOnFinish(finish *Usecase, events publisher) *WithEvents {
	return &WithEvents{finish: finish, events: events}
}

func (u *WithEvents) Execute(ctx context.Context, id uuid.UUID) (model.Trip, error) {
	completed, err := u.finish.Execute(ctx, id)
	if err != nil {
		return completed, err
	}
	u.events.TripCompleted(ctx, completed)
	return completed, nil
}
