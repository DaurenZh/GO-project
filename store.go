package main

import (
	"errors"
	"fmt"
	"sync"
)

// Store manages tasks in memory.
type Store struct {
	mu     sync.RWMutex
	tasks  map[int]*Task
	nextID int
}

// NewStore creates and initializes an empty task store.
func NewStore() *Store {
	return &Store{
		tasks:  make(map[int]*Task),
		nextID: 1,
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

	return nil
}

// GetByID retrieves a task by its ID.
func (s *Store) GetByID(id int) (*Task, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	task, exists := s.tasks[id]
	if !exists {
		return nil, fmt.Errorf("task with ID %d not found", id)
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
		return fmt.Errorf("task with ID %d not found", id)
	}
	if task.State == StateQueued || task.State == StateProcessing {
		return fmt.Errorf("cannot delete task %d while it is %q", id, task.State)
	}

	delete(s.tasks, id)
	return nil
}

func (s *Store) beginProcessing(id int, allowQueued bool) (*Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	task, exists := s.tasks[id]
	if !exists {
		return nil, fmt.Errorf("task with ID %d not found", id)
	}

	if task.State != StatePending && (!allowQueued || task.State != StateQueued) {
		return nil, fmt.Errorf(
			"cannot process task %d: state is %q",
			id,
			task.State,
		)
	}

	task.State = StateProcessing
	return cloneTask(task), nil
}

func (s *Store) markQueued(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	task, exists := s.tasks[id]
	if !exists {
		return fmt.Errorf("task with ID %d not found", id)
	}
	if task.State != StatePending {
		return fmt.Errorf("cannot queue task %d: state is %q", id, task.State)
	}

	task.State = StateQueued
	return nil
}

func (s *Store) unqueue(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	task, exists := s.tasks[id]
	if !exists {
		return fmt.Errorf("task with ID %d not found", id)
	}
	if task.State == StateQueued {
		task.State = StatePending
	}
	return nil
}

func (s *Store) finishProcessing(id int, result any, processErr error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	task, exists := s.tasks[id]
	if !exists {
		return fmt.Errorf("task with ID %d not found", id)
	}
	if task.State != StateProcessing {
		return fmt.Errorf("task %d is not processing", id)
	}

	if processErr != nil {
		task.State = StatePending
		task.Result = nil
		task.ProcessingError = processErr.Error()
		return nil
	}

	task.Result = result
	task.State = StateCompleted
	task.ProcessingError = ""
	return nil
}

func (s *Store) updatePayload(id int, payload any) (*Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	task, exists := s.tasks[id]
	if !exists {
		return nil, fmt.Errorf("task with ID %d not found", id)
	}
	if task.State != StatePending {
		return nil, fmt.Errorf(
			"cannot update task %d: state is %q",
			id,
			task.State,
		)
	}

	task.Payload = payload
	return cloneTask(task), nil
}

func cloneTask(task *Task) *Task {
	copy := *task
	return &copy
}
