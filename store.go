package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

var ErrTaskNotFound = errors.New("task not found")

// Store manages tasks in memory.
type Store struct {
	mu      sync.RWMutex
	tasks   map[int]*Task
	changed map[int]chan struct{}
	nextID  int
}

// NewStore creates and initializes an empty task store.
func NewStore() *Store {
	return &Store{
		tasks:   make(map[int]*Task),
		changed: make(map[int]chan struct{}),
		nextID:  1,
	}
}

// Create assigns an ID to a task and stores it.
func (s *Store) Create(task *Task) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if task == nil {
		return errors.New("task cannot be nil")
	}

	if task.ID != 0 {
		return errors.New("task already has an ID")
	}

	if task.State != StatePending {
		return errors.New("new task must be pending")
	}

	if task.Result != nil {
		return errors.New("new task cannot have a result")
	}

	task.ID = s.nextID
	s.nextID++

	s.tasks[task.ID] = task
	s.changed[task.ID] = make(chan struct{})

	return nil
}

// GetByID retrieves a task by its ID.
func (s *Store) GetByID(id int) (*Task, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	task, exists := s.tasks[id]
	if !exists {
		return nil, fmt.Errorf("%w: ID %d", ErrTaskNotFound, id)
	}

	return cloneTask(task), nil
}

// List returns all stored tasks.
func (s *Store) List() []*Task {
	s.mu.RLock()
	defer s.mu.RUnlock()

	tasks := make([]*Task, 0, len(s.tasks))

	for _, task := range s.tasks {
		tasks = append(tasks, cloneTask(task))
	}

	return tasks
}

// Delete removes a task from the in-memory store.
func (s *Store) Delete(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	task, exists := s.tasks[id]
	if !exists {
		return fmt.Errorf("%w: ID %d", ErrTaskNotFound, id)
	}
	if task.State == StateQueued || task.State == StateProcessing {
		return fmt.Errorf("cannot delete task %d while it is %q", id, task.State)
	}

	delete(s.tasks, id)
	s.notifyLocked(id)
	delete(s.changed, id)
	return nil
}

func (s *Store) WaitForTask(ctx context.Context, id int) (*Task, error) {
	if ctx == nil {
		return nil, errors.New("wait context cannot be nil")
	}
	for {
		s.mu.RLock()
		task, exists := s.tasks[id]
		if !exists {
			s.mu.RUnlock()
			return nil, fmt.Errorf("%w: ID %d", ErrTaskNotFound, id)
		}
		snapshot := cloneTask(task)
		changed := s.changed[id]
		s.mu.RUnlock()

		if snapshot.State == StateCompleted ||
			(snapshot.State == StatePending && snapshot.ProcessingError != "") {
			return snapshot, nil
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}

func (s *Store) beginProcessing(id int, allowQueued bool) (*Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	task, exists := s.tasks[id]
	if !exists {
		return nil, fmt.Errorf("%w: ID %d", ErrTaskNotFound, id)
	}

	validState := task.State == StatePending
	if allowQueued {
		validState = task.State == StateQueued
	}
	if !validState {
		return nil, fmt.Errorf(
			"cannot process task %d: state is %q",
			id,
			task.State,
		)
	}

	task.State = StateProcessing
	s.notifyLocked(id)
	return cloneTask(task), nil
}

func (s *Store) markQueued(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	task, exists := s.tasks[id]
	if !exists {
		return fmt.Errorf("%w: ID %d", ErrTaskNotFound, id)
	}
	if task.State != StatePending {
		return fmt.Errorf("cannot queue task %d: state is %q", id, task.State)
	}

	task.State = StateQueued
	s.notifyLocked(id)
	return nil
}

func (s *Store) unqueue(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	task, exists := s.tasks[id]
	if !exists {
		return fmt.Errorf("%w: ID %d", ErrTaskNotFound, id)
	}
	if task.State == StateQueued {
		task.State = StatePending
		s.notifyLocked(id)
	}
	return nil
}

func (s *Store) finishProcessing(id int, result any, processErr error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	task, exists := s.tasks[id]
	if !exists {
		return fmt.Errorf("%w: ID %d", ErrTaskNotFound, id)
	}
	if task.State != StateProcessing {
		return fmt.Errorf("task %d is not processing", id)
	}

	if processErr != nil {
		task.State = StatePending
		task.Result = nil
		task.ProcessingError = processErr.Error()
		s.notifyLocked(id)
		return nil
	}

	task.Result = result
	task.State = StateCompleted
	task.ProcessingError = ""
	s.notifyLocked(id)
	return nil
}

func (s *Store) updatePayload(id int, payload any) (*Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	task, exists := s.tasks[id]
	if !exists {
		return nil, fmt.Errorf("%w: ID %d", ErrTaskNotFound, id)
	}
	if task.State != StatePending {
		return nil, fmt.Errorf(
			"cannot update task %d: state is %q",
			id,
			task.State,
		)
	}

	task.Payload = payload
	s.notifyLocked(id)
	return cloneTask(task), nil
}

func (s *Store) notifyLocked(id int) {
	if changed, exists := s.changed[id]; exists {
		close(changed)
	}
	s.changed[id] = make(chan struct{})
}

func cloneTask(task *Task) *Task {
	copy := *task
	return &copy
}
