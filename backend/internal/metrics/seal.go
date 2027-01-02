package metrics

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type sealDay func(context.Context, *sql.Tx, int64, int64, int64) (int, error)

// Process only one node-day per transaction. Commit the replacement and deletion
// together so cancellation, corrupt input, or a failed write leaves the source intact.
func (s *Store) sealDays(ctx context.Context, cutoff int64, oldest string, seal sealDay) (chunks, rows int, err error) {
	s.archiveMu.Lock()
	defer s.archiveMu.Unlock()
	var node, next int64
	var firstErr error
	for {
		var ts int64
		err = s.db.QueryRowContext(ctx, oldest, node, next, cutoff).Scan(&node, &ts)
		if errors.Is(err, sql.ErrNoRows) {
			return chunks, rows, firstErr
		}
		if err != nil {
			return chunks, rows, err
		}
		if ts <= 0 {
			next = 1
			firstErr = ErrCorruptChunk
			continue
		}
		day := truncateDay(ts)
		next = day + DaySeconds
		n, err := s.sealNext(ctx, node, day, min(next, cutoff), seal)
		if err != nil {
			// Leave the failed day for the next pass without starving other nodes.
			if firstErr == nil {
				firstErr = err
			}
		} else if n > 0 {
			chunks++
			rows += n
		}
		select {
		case <-ctx.Done():
			return chunks, rows, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (s *Store) sealNext(ctx context.Context, node, day, until int64, seal sealDay) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	n, err := seal(ctx, tx, node, day, until)
	if err != nil {
		return 0, err
	}
	return n, tx.Commit()
}
