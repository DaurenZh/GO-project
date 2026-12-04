package main

import (
	"context"
	"errors"
	"fmt"
)

// Service coordinates task creation and processing.
type Service struct {
	store *Store
}

// NewService creates a service using the provided store.
func NewService(store *Store) *Service {
	return &Service{
		store: store,
	}
}

// CreateTask validates and stores a new task.
func (s *Service) CreateTask(taskType TaskType, payload any) (*Task, error) {
	if s.store == nil {
		return nil, errors.New("task store is not initialized")
	}

	var processor Processor

	switch taskType {
	case TypeHabit:
		value, ok := payload.(Habit)
		if !ok {
			return nil, errors.New("habit task requires a Habit payload")
		}
		processor = value

	case TypeNote:
		value, ok := payload.(Note)
		if !ok {
			return nil, errors.New("note task requires a Note payload")
		}
		processor = value

	case TypeTodo:
		value, ok := payload.(Todo)
		if !ok {
			return nil, errors.New("to-do task requires a Todo payload")
		}
		processor = value

	default:
		return nil, fmt.Errorf("unsupported task type: %q", taskType)
	}

	switch value := processor.(type) {
	case Habit:
		if err := value.Validate(); err != nil {
			return nil, err
		}
	case Note:
		if err := value.Validate(); err != nil {
			return nil, err
		}
	case Todo:
		if err := value.Validate(); err != nil {
			return nil, err
		}
	}

	task := &Task{
		Type:    taskType,
		Payload: payload,
		State:   StatePending,
	}

	if err := s.store.Create(task); err != nil {
		return nil, err
	}

	return s.store.GetByID(task.ID)
}

// GetAllTasks retrieves all tasks from the store.
func (s *Service) GetAllTasks() ([]*Task, error) {
	if s.store == nil {
		return nil, errors.New("task store is not initialized")
	}

	return s.store.List(), nil
}

// GetTask retrieves a task by ID.
func (s *Service) GetTask(id int) (*Task, error) {
	if s.store == nil {
		return nil, errors.New("task store is not initialized")
	}

	return s.store.GetByID(id)
}

// ProcessTask processes a pending task and stores its result.
func (s *Service) ProcessTask(id int) (*Task, error) {
	return s.processTask(context.Background(), id, false)
}

func (s *Service) processQueuedTask(ctx context.Context, id int) {
	// Processing failures are recorded on the task for callers to inspect.
	_, _ = s.processTask(ctx, id, true)
}

func (s *Service) processTask(ctx context.Context, id int, allowQueued bool) (*Task, error) {
	if s.store == nil {
		return nil, errors.New("task store is not initialized")
	}
	if ctx == nil {
		return nil, errors.New("processing context cannot be nil")
	}

	task, err := s.store.beginProcessing(id, allowQueued)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		_ = s.store.finishProcessing(id, nil, err)
		return nil, err
	}

	processor, ok := task.Payload.(Processor)
	if !ok {
		_ = s.store.finishProcessing(id, nil, errors.New("task payload does not implement Processor"))
		return nil, errors.New("task payload does not implement Processor")
	}

	result, err := processor.Process(ctx)
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
		result = nil
	}
	if finishErr := s.store.finishProcessing(id, result, err); finishErr != nil {
		return nil, finishErr
	}
	if err != nil {
		return nil, fmt.Errorf("process task %d: %w", id, err)
	}

	return s.GetTask(id)

}

// WaitTask waits until a task completes, fails, is removed, or the context ends.
func (s *Service) WaitTask(ctx context.Context, id int) (*Task, error) {
	if s.store == nil {
		return nil, errors.New("task store is not initialized")
	}
	if ctx == nil {
		return nil, errors.New("wait context cannot be nil")
	}
	return s.store.WaitForTask(ctx, id)
}

// UpdateTask replaces a pending task's payload after validating it.
func (s *Service) UpdateTask(id int, payload any) (*Task, error) {
	task, err := s.GetTask(id)
	if err != nil {
		return nil, err
	}

	if task.State != StatePending {
		return nil, fmt.Errorf(
			"cannot update task %d: state is %q",
			id,
			task.State,
		)
	}

	var processor Processor

	switch task.Type {
	case TypeHabit:
		value, ok := payload.(Habit)
		if !ok {
			return nil, errors.New("habit task requires a Habit payload")
		}
		processor = value

	case TypeNote:
		value, ok := payload.(Note)
		if !ok {
			return nil, errors.New("note task requires a Note payload")
		}
		processor = value

	case TypeTodo:
		value, ok := payload.(Todo)
		if !ok {
			return nil, errors.New("to-do task requires a Todo payload")
		}
		processor = value

	default:
		return nil, fmt.Errorf("unsupported task type: %q", task.Type)
	}

	switch value := processor.(type) {
	case Habit:
		if err := value.Validate(); err != nil {
			return nil, err
		}
	case Note:
		if err := value.Validate(); err != nil {
			return nil, err
		}
	case Todo:
		if err := value.Validate(); err != nil {
			return nil, err
		}
	}

	return s.store.updatePayload(id, payload)
}

// DeleteTask removes a task from the store.
func (s *Service) DeleteTask(id int) error {
	if s.store == nil {
		return errors.New("task store is not initialized")
	}

	return s.store.Delete(id)
}
