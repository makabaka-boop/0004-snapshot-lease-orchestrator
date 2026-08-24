package store

import (
	"context"
	"database/sql"
)

// InTx runs fn inside a transaction on this store's connection, committing on
// success and rolling back on error. It is a convenience wrapper over WithTx.
func (s *Store) InTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	return WithTx(ctx, s.db, fn)
}
