package privacy

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"healthmata/internal/config"
)

// JobDispatcher decouples Flow 10 export and deletion background jobs from HTTP requests.
type JobDispatcher interface {
	EnqueueExport(exportID string)
	EnqueueDeletion(requestID, accountID string)
}

// BoundedWorker runs Flow 10 export & account deletion purge jobs in-process with a semaphore cap.
// ponytail: in-process bounded goroutine + PostgreSQL durable job; upgrade path: Redis/RabbitMQ worker nodes at high scale.
type BoundedWorker struct {
	repo  Repository
	sem   chan struct{}
	wg    sync.WaitGroup
	nowFn func() time.Time
}

// NewBoundedWorker constructs a concurrency-bounded background worker for Flow 10.
func NewBoundedWorker(repo Repository, maxConcurrency int) *BoundedWorker {
	if maxConcurrency <= 0 {
		maxConcurrency = config.PrivacyWorkerConcurrency
	}
	return &BoundedWorker{
		repo:  repo,
		sem:   make(chan struct{}, maxConcurrency),
		nowFn: func() time.Time { return time.Now().UTC() },
	}
}

// EnqueueExport schedules exportID for background JSON generation.
func (w *BoundedWorker) EnqueueExport(exportID string) {
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		w.sem <- struct{}{}
		defer func() { <-w.sem }()
		ctx, cancel := context.WithTimeout(context.Background(), config.PrivacyWorkerJobTimeout)
		defer cancel()
		w.ProcessExportJob(ctx, exportID)
	}()
}

// EnqueueDeletion schedules account purge for requestID/accountID.
func (w *BoundedWorker) EnqueueDeletion(requestID, accountID string) {
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		w.sem <- struct{}{}
		defer func() { <-w.sem }()
		ctx, cancel := context.WithTimeout(context.Background(), config.PrivacyWorkerJobTimeout)
		defer cancel()
		_ = w.repo.ExecuteAccountPurge(ctx, requestID, accountID, w.nowFn())
	}()
}

// Shutdown waits for in-flight privacy jobs to finish or until ctx expires.
func (w *BoundedWorker) Shutdown(ctx context.Context) error {
	if w == nil {
		return nil
	}
	done := make(chan struct{})
	go func() {
		w.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// RecoverStaleJobs re-enqueues queued or interrupted export and deletion jobs after a server restart.
func (w *BoundedWorker) RecoverStaleJobs(ctx context.Context) {
	staleBefore := w.nowFn().Add(-config.PrivacyStaleJobTimeout)
	if exportIDs, err := w.repo.ListStaleOrQueuedExports(ctx, staleBefore, config.PrivacyRecoveryBatchLimit); err == nil {
		for _, id := range exportIDs {
			w.EnqueueExport(id)
		}
	}
	if dels, err := w.repo.ListStaleOrPendingDeletions(ctx, staleBefore, config.PrivacyRecoveryBatchLimit); err == nil {
		for _, d := range dels {
			if d.AccountID != nil && *d.AccountID != "" {
				w.EnqueueDeletion(d.ID, *d.AccountID)
			}
		}
	}
}

// ProcessExportJob claims a queued export job, gathers raw data up to cutoff_at, and persists the JSON artifact.
func (w *BoundedWorker) ProcessExportJob(ctx context.Context, exportID string) {
	nowUTC := w.nowFn()
	staleBefore := nowUTC.Add(-config.PrivacyStaleJobTimeout)
	job, claimed, err := w.repo.ClaimExportJob(ctx, exportID, staleBefore, nowUTC)
	if err != nil || !claimed {
		return
	}
	bundle, err := w.repo.BuildExportBundle(ctx, *job)
	if err != nil {
		_ = w.repo.MarkExportFailed(ctx, exportID, "EXPORT_BUILD_FAILED", err.Error(), w.nowFn())
		return
	}
	rawJSON, err := json.Marshal(bundle)
	if err != nil {
		_ = w.repo.MarkExportFailed(ctx, exportID, "EXPORT_SERIALIZE_FAILED", err.Error(), w.nowFn())
		return
	}
	shaHex := sha256Hex(rawJSON)
	doneAt := w.nowFn()
	expiresAt := doneAt.Add(config.PrivacyExportTTL)
	if err := w.repo.SaveExportReadyTx(ctx, exportID, bundle, rawJSON, shaHex, expiresAt, doneAt); err != nil {
		_ = w.repo.MarkExportFailed(ctx, exportID, "EXPORT_PERSIST_FAILED", err.Error(), w.nowFn())
	}
}
