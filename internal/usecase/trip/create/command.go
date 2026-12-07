package create

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/olgapark/avito-labs/internal/domain/trip"
	"github.com/olgapark/avito-labs/internal/model"
)

type inbox interface {
	ClaimCommand(ctx context.Context, commandID, tripID uuid.UUID) (bool, error)
}

type CommandUsecase struct {
	create *Usecase
	inbox  inbox
}

func NewCommand(create *Usecase, inbox inbox) *CommandUsecase {
	return &CommandUsecase{create: create, inbox: inbox}
}

func (u *CommandUsecase) Execute(ctx context.Context, commandID uuid.UUID, input model.CreateTrip) (bool, error) {
	created, err := trip.New(input, u.create.newID(), u.create.now())
	if err != nil {
		return false, fmt.Errorf("validate create trip command: %w", err)
	}

	var claimed bool
	err = u.create.tx.Do(ctx, func(ctx context.Context) error {
		inserted, err := u.inbox.ClaimCommand(ctx, commandID, created.ID)
		if err != nil {
			return err
		}
		claimed = inserted
		if !claimed {
			return nil
		}
		return u.create.save(ctx, created)
	})
	if err != nil {
		return false, fmt.Errorf("create trip from command transaction: %w", err)
	}
	if claimed {
		u.create.recordCreated(ctx, created)
	}
	return !claimed, nil
}
