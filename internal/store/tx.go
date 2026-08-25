package store

import (
	"context"
	"database/sql"
)

// WithTx runs fn inside a transaction, committing on success and rolling back
// on any error.
func WithTx(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return transactionContextError(ctx, err)
	}
	if err := fn(tx); err != nil {
		_ = rollbackTx(ctx, tx)
		return transactionContextError(ctx, err)
	}
	return commitTx(ctx, tx)
}

func rollbackTx(ctx context.Context, tx *sql.Tx) error {
	return transactionContextError(ctx, tx.Rollback())
}

func commitTx(ctx context.Context, tx *sql.Tx) error {
	if err := ctx.Err(); err != nil {
		_ = rollbackTx(ctx, tx)
		return transactionContextError(ctx, err)
	}
	return transactionContextError(ctx, tx.Commit())
}

func transactionContextError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return err
}
