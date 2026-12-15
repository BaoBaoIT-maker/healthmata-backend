package report

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"healthmata/internal/config"
	"healthmata/pkg/id"
	"healthmata/pkg/locale"
)

// JobDispatcher decouples report creation from background execution.
// ponytail: in-process bounded goroutine + PostgreSQL durable job; upgrade path: implement JobDispatcher with Redis/RabbitMQ when scaling to separate worker nodes.
type JobDispatcher interface {
	Enqueue(reportID, loc string)
	RecoverStaleJobs(ctx context.Context)
}

// SnapshotNarrator generates a localized narrative from a frozen ReportSnapshot (SOLID ISP/DIP).
type SnapshotNarrator interface {
	GenerateOnDemandNarrative(ctx context.Context, snap ReportSnapshot, reportID, loc string) AIReportGeneration
}

// BoundedWorker processes report jobs in-process with a semaphore cap and 4-layer medical safety validation.
type BoundedWorker struct {
	repo       Repository
	geminiGen  NarrativeGenerator
	fallback   NarrativeGenerator
	validator  *OutputValidator
	aiProvider string
	sem        chan struct{}
	wg         sync.WaitGroup
	nowFn      func() time.Time
}

// NewBoundedWorker constructs a concurrency-bounded background worker for Flow 12 reports.
func NewBoundedWorker(repo Repository, geminiGen, fallback NarrativeGenerator, validator *OutputValidator, aiProvider string, maxConcurrency int) *BoundedWorker {
	if maxConcurrency <= 0 {
		maxConcurrency = config.ReportWorkerMaxConcurrency
	}
	if validator == nil {
		validator = NewOutputValidator()
	}
	return &BoundedWorker{
		repo:       repo,
		geminiGen:  geminiGen,
		fallback:   fallback,
		validator:  validator,
		aiProvider: strings.ToUpper(strings.TrimSpace(aiProvider)),
		sem:        make(chan struct{}, maxConcurrency),
		nowFn:      func() time.Time { return time.Now().UTC() },
	}
}

// Enqueue schedules reportID for asynchronous background generation without blocking the HTTP request.
func (w *BoundedWorker) Enqueue(reportID, loc string) {
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		w.sem <- struct{}{}
		defer func() { <-w.sem }()
		timeout := config.GeminiReportTimeout*time.Duration(config.ReportWorkerMaxGeminiAttempts) + config.ReportWorkerJobTimeoutPadding
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		w.ProcessJob(ctx, reportID, loc)
	}()
}

// Shutdown waits for in-flight background jobs to complete or until ctx expires.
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

// RecoverStaleJobs re-enqueues queued or interrupted jobs after a server restart.
func (w *BoundedWorker) RecoverStaleJobs(ctx context.Context) {
	staleBefore := w.nowFn().Add(-config.ReportStaleJobTimeout)
	jobs, err := w.repo.ListStaleOrQueuedJobs(ctx, staleBefore, config.ReportRecoveryBatchLimit)
	if err != nil {
		log.Printf("report worker recovery scan failed: %v", err)
		return
	}
	for _, j := range jobs {
		w.Enqueue(j.ID, j.DefaultLocale)
	}
}

func (w *BoundedWorker) generateNarrative(ctx context.Context, snap ReportSnapshot, reportID, loc string, maxAttempts int) AIReportGeneration {
	normLoc := locale.Normalize(loc)
	inputHash := hashSnapshot(snap)
	nowUTC := w.nowFn()

	useGemini := w.aiProvider != config.AIProviderRule && w.geminiGen != nil
	if useGemini {
		for attempt := 0; attempt < maxAttempts; attempt++ {
			gen, err := w.geminiGen.Generate(ctx, snap, normLoc, inputHash)
			if err != nil {
				break
			}
			val := w.validator.Validate(snap, gen.Sections)
			if val.Passed {
				gen.ID = id.NewUUID()
				gen.ReportID = reportID
				gen.Validation = val
				gen.CreatedAt = nowUTC
				return gen
			}
		}
	}

	fb, _ := w.fallback.Generate(ctx, snap, normLoc, inputHash)
	fb.ID = id.NewUUID()
	fb.ReportID = reportID
	fb.Validation = w.validator.Validate(snap, fb.Sections)
	fb.CreatedAt = nowUTC
	return fb
}

// GenerateNarrativeForSnapshot runs Gemini (up to configured attempts on validation failure) and falls back deterministically.
func (w *BoundedWorker) GenerateNarrativeForSnapshot(ctx context.Context, snap ReportSnapshot, reportID, loc string) AIReportGeneration {
	return w.generateNarrative(ctx, snap, reportID, loc, config.ReportWorkerMaxGeminiAttempts)
}

// GenerateOnDemandNarrative generates an alternate locale narrative within HTTP WriteTimeout bounds and respects worker semaphore.
func (w *BoundedWorker) GenerateOnDemandNarrative(ctx context.Context, snap ReportSnapshot, reportID, loc string) AIReportGeneration {
	onDemandCtx, cancel := context.WithTimeout(ctx, config.ReportOnDemandTimeout)
	defer cancel()

	select {
	case w.sem <- struct{}{}:
		defer func() { <-w.sem }()
		return w.generateNarrative(onDemandCtx, snap, reportID, loc, 1)
	case <-onDemandCtx.Done():
		// Under heavy worker load, serve deterministic fallback immediately instead of timing out the HTTP GET.
		return w.generateNarrative(onDemandCtx, snap, reportID, loc, 0)
	}
}

// ProcessJob atomically claims a report job, runs AI generation + 4-layer validation, and marks it READY.
func (w *BoundedWorker) ProcessJob(ctx context.Context, reportID, loc string) {
	nowUTC := w.nowFn()
	staleBefore := nowUTC.Add(-config.ReportStaleJobTimeout)
	job, claimed, err := w.repo.ClaimReportJob(ctx, reportID, staleBefore, nowUTC)
	if err != nil || !claimed {
		return
	}

	targetLoc := locale.Normalize(loc)
	if strings.TrimSpace(loc) == "" {
		targetLoc = job.DefaultLocale
	}

	_ = w.repo.MarkJobValidating(ctx, reportID, w.nowFn())
	gen := w.GenerateNarrativeForSnapshot(ctx, job.Snapshot, reportID, targetLoc)
	if !gen.Validation.Passed {
		_ = w.repo.MarkJobFailed(ctx, reportID, "REPORT_VALIDATION_FAILED", strings.Join(gen.Validation.Failures, "; "), w.nowFn())
		return
	}
	if err := w.repo.SaveGenerationAndMarkReadyTx(ctx, gen, w.nowFn()); err != nil {
		_ = w.repo.MarkJobFailed(ctx, reportID, "REPORT_PERSIST_FAILED", err.Error(), w.nowFn())
	}
}
