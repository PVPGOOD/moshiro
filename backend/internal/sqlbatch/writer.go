// Package sqlbatch 将并发写入合并到短事务，提交后再唤醒调用方。
package sqlbatch

import (
	"context"
	"database/sql"
	"time"
)

type Write func(context.Context, *sql.Tx) error
type request struct {
	write Write
	done  chan error
}

type Writer struct {
	db     *sql.DB
	queue  chan request
	leader chan struct{}
}

func New(db *sql.DB) *Writer {
	return &Writer{db: db, queue: make(chan request, 128), leader: make(chan struct{}, 1)}
}

// Do 在队列满时向调用方施加背压。入队后等待最终结果，防止提前释放样本或发送回执。
func (w *Writer) Do(ctx context.Context, write Write) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	req := request{write, make(chan error, 1)}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case w.queue <- req:
	}
	// 由调用方轮流提交，无常驻工作协程。
	for {
		select {
		case err := <-req.done:
			return err
		case w.leader <- struct{}{}:
		}
		select {
		case err := <-req.done:
			<-w.leader
			return err
		default:
		}
		batch := []request{<-w.queue}
		timer := time.NewTimer(3 * time.Millisecond)
	collect:
		for len(batch) < 64 {
			select {
			case next := <-w.queue:
				batch = append(batch, next)
			case <-timer.C:
				break collect
			}
		}
		timer.Stop()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		w.commit(ctx, batch)
		cancel()
		<-w.leader
	}
}

func (w *Writer) commit(ctx context.Context, batch []request) {
	tx, err := w.db.BeginTx(ctx, nil)
	if err == nil {
		defer tx.Rollback()
		for _, r := range batch {
			if err = r.write(ctx, tx); err != nil {
				break
			}
		}
		if err == nil {
			err = tx.Commit()
		} else if rollback := tx.Rollback(); rollback == nil && len(batch) > 1 && ctx.Err() == nil {
			// 只有已确认回滚的批次可以拆分重试，隔离单条坏数据。
			for _, r := range batch {
				w.commit(ctx, []request{r})
			}
			return
		}
	}
	for _, r := range batch {
		r.done <- err
	}
}
