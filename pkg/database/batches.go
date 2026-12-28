package database

import (
	"context"
	"time"
)

// DefaultBatchSize is a batch size for DeleteInBatches: a statement of a
// thousand rows takes milliseconds, so it holds its locks and its share of
// the connection pool for as long as a query of the app.
const DefaultBatchSize = 1000

// DeleteInBatches deletes rows a batch at a time: it calls deleteBatch, each
// call with its own timeout, until a batch deletes fewer than size rows, a
// batch fails or ctx is canceled. It returns how many rows it deleted, those
// of the batches before a failure included. A size below 1 is 1; a timeout of
// zero or less sets none but the deadline of ctx.
//
// Each batch is a statement of its own, committed on its own: a cleanup of
// millions of rows takes many short statements instead of one that locks the
// rows for minutes, outlasts any timeout and, when it fails, deletes nothing.
// What a batch deleted stays deleted, so the next cleanup goes on from there.
//
// deleteBatch deletes at most limit of the rows to delete. A statement that
// runs on PostgreSQL, MySQL and MariaDB alike selects them in a derived table,
// as MySQL and MariaDB take no LIMIT in a subquery of IN:
//
//	DELETE FROM tokens WHERE id IN
//	  (SELECT id FROM (SELECT id FROM tokens WHERE expires_at < ? LIMIT ?) AS batch)
//
// Keep an index on the condition, or each batch reads the whole table.
func DeleteInBatches(
	ctx context.Context,
	size int,
	timeout time.Duration,
	deleteBatch func(ctx context.Context, limit int) (int64, error),
) (int64, error) {
	size = max(size, 1)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		deleted, err := deleteOneBatch(ctx, size, timeout, deleteBatch)
		total += deleted
		if err != nil {
			return total, err
		}
		if deleted < int64(size) {
			return total, nil
		}
	}
}

func deleteOneBatch(
	ctx context.Context,
	size int,
	timeout time.Duration,
	deleteBatch func(ctx context.Context, limit int) (int64, error),
) (int64, error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	return deleteBatch(ctx, size)
}
