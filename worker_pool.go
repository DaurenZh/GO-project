package main

import (
	"context"
	"errors"
	"sync"
)

// WorkerPool processes submitted tasks with a fixed number of workers.
type WorkerPool struct {
	service *Service
	queue   chan int
	wg      sync.WaitGroup

	mu            sync.Mutex
	accepting     bool
	stopOnce      sync.Once
	processingCtx context.Context
	cancel        context.CancelFunc
	done          chan struct{}
}

// NewWorkerPool starts a worker pool with a bounded task queue.
func NewWorkerPool(service *Service, workerCount, queueCapacity int) (*WorkerPool, error) {
	if service == nil {
		return nil, errors.New("service cannot be nil")
	}
	if service.store == nil {
		return nil, errors.New("service store is not initialized")
	}
	if workerCount < 2 {
		return nil, errors.New("worker pool requires at least 2 workers")
	}
	if queueCapacity <= 0 {
		return nil, errors.New("queue capacity must be greater than zero")
	}

	processingCtx, cancel := context.WithCancel(context.Background())
	pool := &WorkerPool{
		service:       service,
		queue:         make(chan int, queueCapacity),
		accepting:     true,
		processingCtx: processingCtx,
		cancel:        cancel,
		done:          make(chan struct{}),
	}
	pool.wg.Add(workerCount)
	for range workerCount {
		go pool.worker()
	}
	go func() {
		pool.wg.Wait()
		close(pool.done)
	}()
	return pool, nil
}

func (p *WorkerPool) worker() {
	defer p.wg.Done()
	for taskID := range p.queue {
		p.service.processQueuedTask(p.processingCtx, taskID)
	}
}

// SubmitTask queues a pending task without waiting for processing to finish.
// Submission is rejected when the bounded queue is full or the pool is stopped.
func (p *WorkerPool) SubmitTask(id int) error {
	return p.SubmitTaskContext(context.Background(), id)
}

// SubmitTaskContext observes cancellation while admitting a task. Once accepted,
// processing uses the pool context and is independent of the request context.
func (p *WorkerPool) SubmitTaskContext(ctx context.Context, id int) error {
	if ctx == nil {
		return errors.New("submission context cannot be nil")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.accepting {
		return errors.New("worker pool has stopped")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := p.service.store.markQueued(id); err != nil {
		return err
	}

	select {
	case p.queue <- id:
		return nil
	case <-ctx.Done():
		_ = p.service.store.unqueue(id)
		return ctx.Err()
	default:
		_ = p.service.store.unqueue(id)
		return errors.New("task queue is full")
	}
}

// BeginShutdown rejects further submissions and lets workers drain the queue.
func (p *WorkerPool) BeginShutdown() {
	p.stopOnce.Do(func() {
		p.mu.Lock()
		p.accepting = false
		close(p.queue)
		p.mu.Unlock()
	})
}

// Shutdown drains accepted work and waits for workers until ctx expires.
// If the deadline expires, it cancels processing and returns the context error.
func (p *WorkerPool) Shutdown(ctx context.Context) error {
	if ctx == nil {
		return errors.New("shutdown context cannot be nil")
	}
	p.BeginShutdown()

	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		select {
		case <-p.done:
			return nil
		default:
		}
		p.cancel()
		return ctx.Err()
	}
}

// Stop is retained for tests and callers that want an unbounded graceful wait.
func (p *WorkerPool) Stop() {
	_ = p.Shutdown(context.Background())
}
