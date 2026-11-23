package main

import (
	"errors"
	"fmt"
	"sync"
)

// WorkerPool processes submitted tasks with a fixed number of workers.
type WorkerPool struct {
	service *Service
	queue   chan int
	workers int
	wg      sync.WaitGroup

	mu        sync.Mutex
	accepting bool
	stopOnce  sync.Once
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

	pool := &WorkerPool{
		service:   service,
		queue:     make(chan int, queueCapacity),
		workers:   workerCount,
		accepting: true,
	}
	pool.wg.Add(workerCount)
	for range workerCount {
		go pool.worker()
	}

	return pool, nil
}

func (p *WorkerPool) worker() {
	defer p.wg.Done()
	for taskID := range p.queue {
		p.service.processQueuedTask(taskID)
	}
}

// SubmitTask queues a pending task without waiting for processing to finish.
// Submission is rejected when the bounded queue is full or the pool is stopped.
func (p *WorkerPool) SubmitTask(id int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.accepting {
		return errors.New("worker pool has stopped")
	}
	if err := p.service.store.markQueued(id); err != nil {
		return err
	}

	select {
	case p.queue <- id:
		return nil
	default:
		_ = p.service.store.unqueue(id)
		return fmt.Errorf("task queue is full")
	}
}

// Stop stops accepting tasks, drains accepted tasks, and waits for workers.
func (p *WorkerPool) Stop() {
	p.stopOnce.Do(func() {
		p.mu.Lock()
		p.accepting = false
		close(p.queue)
		p.mu.Unlock()
		p.wg.Wait()
	})
}
