package actions

import (
	"context"

	"github.com/carson-networks/budget-server/internal/storage"
)

type IAction interface {
	Perform(ctx context.Context, writer *storage.Writer) error
}

// IPostCommitAction is implemented by actions that run side effects only after commit succeeds.
type IPostCommitAction interface {
	AfterCommit()
}
