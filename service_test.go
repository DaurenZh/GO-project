package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// newTestService creates an empty service for each test.
func newTestService() *Service {
	return NewService(NewStore())
}

// TestTaskCreation checks that valid tasks are created correctly.
func TestTaskCreation(t *testing.T) {
	service := newTestService()

	task, err := service.CreateTask(TypeHabit, Habit{
		Name:          "Exercise",
		Note:          Note{Title: "Exercise", Body: "Exercise regularly"},
		CompletedDays: 5,
		TotalDays:     7,
	})

	if err != nil {
		t.Fatalf("expected task creation to succeed, got error: %v", err)
	}

	if task.ID == 0 {
		t.Fatal("expected task to receive a non-zero ID")
	}

	if task.Type != TypeHabit {
		t.Errorf("expected type %q, got %q", TypeHabit, task.Type)
	}

	if task.State != StatePending {
		t.Errorf("expected state %q, got %q", StatePending, task.State)
	}

	if task.Result != nil {
		t.Error("expected a newly created task to have no result")
	}
}

// TestInvalidInput checks that invalid payloads are rejected.
func TestInvalidInput(t *testing.T) {
	service := newTestService()

	tests := []struct {
		name     string
		taskType TaskType
		payload  any
	}{
		{
			name:     "empty habit name",
			taskType: TypeHabit,
			payload: Habit{
				Name:          " ",
				CompletedDays: 1,
				TotalDays:     7,
			},
		},
		{
			name:     "empty note title",
			taskType: TypeNote,
			payload: Note{
				Title: " ",
				Body:  "Some content",
			},
		},
		{
			name:     "invalid to-do priority",
			taskType: TypeTodo,
			payload: Todo{
				Note:     Note{Title: "Study Go", Body: "Practice"},
				Priority: "critical",
			},
		},
		{
			name:     "wrong payload type",
			taskType: TypeHabit,
			payload:  "this is not a Habit",
		},
		{
			name:     "unsupported task type",
			taskType: "unknown",
			payload:  "some payload",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			task, err := service.CreateTask(test.taskType, test.payload)

			if err == nil {
				t.Fatal("expected an error for invalid input")
			}

			if task != nil {
				t.Error("expected no task to be returned for invalid input")
			}
		})
	}
}

// TestTaskRetrieval checks that a stored task can be retrieved by ID.
func TestTaskRetrieval(t *testing.T) {
	service := newTestService()

	created, err := service.CreateTask(TypeNote, Note{
		Title: "My Note",
		Body:  "Remember to study Go",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	retrieved, err := service.GetTask(created.ID)
	if err != nil {
		t.Fatalf("expected retrieval to succeed, got error: %v", err)
	}

	if retrieved.ID != created.ID {
		t.Errorf("expected ID %d, got %d", created.ID, retrieved.ID)
	}
}

// TestMissingTask checks that retrieving a nonexistent task returns an error.
func TestMissingTask(t *testing.T) {
	service := newTestService()

	_, err := service.GetTask(999)

	if err == nil {
		t.Fatal("expected an error for a missing task")
	}

	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("expected a not-found error, got: %v", err)
	}
}

// TestTaskProcessing checks that processing completes a pending task.
func TestTaskProcessing(t *testing.T) {
	service := newTestService()

	task, err := service.CreateTask(TypeHabit, Habit{
		Name:          "Reading",
		Note:          Note{Title: "Reading", Body: "Read every day"},
		CompletedDays: 3,
		TotalDays:     5,
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	processed, err := service.ProcessTask(task.ID)
	if err != nil {
		t.Fatalf("expected processing to succeed, got error: %v", err)
	}

	if processed.State != StateCompleted {
		t.Errorf("expected state %q, got %q", StateCompleted, processed.State)
	}

	if processed.Result == nil {
		t.Fatal("expected processing to store a result")
	}
}

// TestResultCorrectness checks that processing calculates the correct result.
func TestResultCorrectness(t *testing.T) {
	service := newTestService()

	task, err := service.CreateTask(TypeHabit, Habit{
		Name:          "Exercise",
		Note:          Note{Title: "Exercise", Body: "Exercise regularly"},
		CompletedDays: 3,
		TotalDays:     4,
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	processed, err := service.ProcessTask(task.ID)
	if err != nil {
		t.Fatalf("process task: %v", err)
	}

	result, ok := processed.Result.(HabitResult)
	if !ok {
		t.Fatalf("expected HabitResult, got %T", processed.Result)
	}

	expectedPercent := 75.0
	if result.CompletionPercent != expectedPercent {
		t.Errorf(
			"expected completion percentage %.1f, got %.1f",
			expectedPercent,
			result.CompletionPercent,
		)
	}

	if result.CompletedDays != 3 || result.TotalDays != 4 {
		t.Errorf("unexpected habit statistics: %+v", result)
	}
}

// TestTaskState checks the task lifecycle from pending to completed.
func TestTaskState(t *testing.T) {
	service := newTestService()

	task, err := service.CreateTask(TypeNote, Note{
		Title: "Learning",
		Body:  "Learning Go testing",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	if task.State != StatePending {
		t.Fatalf("new task should be pending, got %q", task.State)
	}

	processed, err := service.ProcessTask(task.ID)
	if err != nil {
		t.Fatalf("process task: %v", err)
	}

	if processed.State != StateCompleted {
		t.Errorf("processed task should be completed, got %q", processed.State)
	}
}

// TestInvalidOperation checks that a completed task cannot be processed again.
func TestInvalidOperation(t *testing.T) {
	service := newTestService()

	task, err := service.CreateTask(TypeNote, Note{
		Title: "Testing",
		Body:  "Check task state",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	if _, err := service.ProcessTask(task.ID); err != nil {
		t.Fatalf("first processing should succeed: %v", err)
	}

	_, err = service.ProcessTask(task.ID)
	if err == nil {
		t.Fatal("expected an error when processing a completed task again")
	}
}

// TestMultipleTasks checks that tasks have independent IDs and results.
func TestMultipleTasks(t *testing.T) {
	service := newTestService()

	first, err := service.CreateTask(TypeNote, Note{
		Title: "First Note",
		Body:  "First body",
	})
	if err != nil {
		t.Fatalf("create first task: %v", err)
	}

	second, err := service.CreateTask(TypeTodo, Todo{
		Note:     Note{Title: "Second Task", Body: "Second body"},
		Priority: PriorityHigh,
	})
	if err != nil {
		t.Fatalf("create second task: %v", err)
	}

	if first.ID == second.ID {
		t.Fatalf("expected unique IDs, but both tasks have ID %d", first.ID)
	}

	if _, err := service.ProcessTask(first.ID); err != nil {
		t.Fatalf("process first task: %v", err)
	}

	if _, err := service.ProcessTask(second.ID); err != nil {
		t.Fatalf("process second task: %v", err)
	}

	firstStored, err := service.GetTask(first.ID)
	if err != nil {
		t.Fatalf("retrieve first task: %v", err)
	}

	secondStored, err := service.GetTask(second.ID)
	if err != nil {
		t.Fatalf("retrieve second task: %v", err)
	}

	if firstStored.Type != TypeNote {
		t.Errorf("expected first task type %q, got %q", TypeNote, firstStored.Type)
	}

	if secondStored.Type != TypeTodo {
		t.Errorf("expected second task type %q, got %q", TypeTodo, secondStored.Type)
	}

	if firstStored.Result == nil || secondStored.Result == nil {
		t.Error("expected both tasks to have independent processing results")
	}
}

func TestUpdatePendingTask(t *testing.T) {
	service := newTestService()

	task, err := service.CreateTask(TypeNote, Note{
		Title: "Old title",
		Body:  "Old body",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	originalID := task.ID

	updated, err := service.UpdateTask(task.ID, Note{
		Title: "New title",
		Body:  "New body",
	})
	if err != nil {
		t.Fatalf("update task: %v", err)
	}

	if updated.ID != originalID {
		t.Errorf("expected ID %d, got %d", originalID, updated.ID)
	}

	note, ok := updated.Payload.(Note)
	if !ok {
		t.Fatalf("expected Note payload, got %T", updated.Payload)
	}

	if note.Title != "New title" {
		t.Errorf("expected updated title, got %q", note.Title)
	}

	if note.Body != "New body" {
		t.Errorf("expected updated body, got %q", note.Body)
	}

	if updated.State != StatePending {
		t.Errorf("expected pending state, got %q", updated.State)
	}
}

func TestUpdateRejectsInvalidPayload(t *testing.T) {
	service := newTestService()

	task, err := service.CreateTask(TypeNote, Note{
		Title: "Original",
		Body:  "Original body",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	_, err = service.UpdateTask(task.ID, Note{
		Title: " ",
		Body:  "Updated body",
	})

	if err == nil {
		t.Fatal("expected an error for an invalid updated note")
	}

	stored, err := service.GetTask(task.ID)
	if err != nil {
		t.Fatalf("retrieve task: %v", err)
	}

	note := stored.Payload.(Note)
	if note.Title != "Original" {
		t.Errorf("invalid update changed the title to %q", note.Title)
	}
}

func TestUpdateRejectsWrongPayloadType(t *testing.T) {
	service := newTestService()

	task, err := service.CreateTask(TypeNote, Note{
		Title: "Original",
		Body:  "Original body",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	_, err = service.UpdateTask(task.ID, Habit{
		Name:          "Exercise",
		CompletedDays: 1,
		TotalDays:     7,
	})

	if err == nil {
		t.Fatal("expected an error when payload type does not match task type")
	}
}

func TestUpdateRejectsCompletedTask(t *testing.T) {
	service := newTestService()

	task, err := service.CreateTask(TypeNote, Note{
		Title: "Original",
		Body:  "Original body",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	if _, err := service.ProcessTask(task.ID); err != nil {
		t.Fatalf("process task: %v", err)
	}

	_, err = service.UpdateTask(task.ID, Note{
		Title: "Changed",
		Body:  "Changed body",
	})

	if err == nil {
		t.Fatal("expected an error when updating a completed task")
	}
}

func TestDeletePendingTask(t *testing.T) {
	service := newTestService()

	task, err := service.CreateTask(TypeNote, Note{
		Title: "Temporary note",
		Body:  "This note will be deleted",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	if err := service.DeleteTask(task.ID); err != nil {
		t.Fatalf("delete task: %v", err)
	}

	_, err = service.GetTask(task.ID)
	if err == nil {
		t.Fatal("expected an error when retrieving a deleted task")
	}
}

func TestDeleteCompletedTask(t *testing.T) {
	service := newTestService()

	task, err := service.CreateTask(TypeNote, Note{
		Title: "Completed note",
		Body:  "This note has been processed",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	if _, err := service.ProcessTask(task.ID); err != nil {
		t.Fatalf("process task: %v", err)
	}

	err = service.DeleteTask(task.ID)
	if err != nil {
		t.Fatalf("delete completed task: %v", err)
	}

	if _, err := service.GetTask(task.ID); err == nil {
		t.Fatal("expected deleted completed task to be unavailable")
	}
}

func TestDeleteMissingTask(t *testing.T) {
	service := newTestService()

	err := service.DeleteTask(999)
	if err == nil {
		t.Fatal("expected an error when deleting a nonexistent task")
	}
}

func newTestNote(service *Service, title string) *Task {
	task, err := service.CreateTask(TypeNote, Note{
		Title: title,
		Body:  "Concurrent processing test",
	})
	if err != nil {
		panic(err)
	}
	return task
}

func TestWorkerPoolProcessesTasks(t *testing.T) {
	service := newTestService()
	pool, err := NewWorkerPool(service, 2, 4)
	if err != nil {
		t.Fatalf("create worker pool: %v", err)
	}

	tasks := make([]*Task, 0, 4)
	for i := 0; i < 4; i++ {
		tasks = append(tasks, newTestNote(service, fmt.Sprintf("Note %d", i)))
	}
	for _, task := range tasks {
		if err := pool.SubmitTask(task.ID); err != nil {
			t.Fatalf("submit task %d: %v", task.ID, err)
		}
	}
	pool.Stop()

	for _, task := range tasks {
		processed, err := service.GetTask(task.ID)
		if err != nil {
			t.Fatalf("retrieve task %d: %v", task.ID, err)
		}
		if processed.State != StateCompleted {
			t.Errorf("task %d state = %q, want %q", task.ID, processed.State, StateCompleted)
		}
		if _, ok := processed.Result.(NoteResult); !ok {
			t.Errorf("task %d result type = %T, want NoteResult", task.ID, processed.Result)
		}
		result := processed.Result.(NoteResult)
		if result.WordCount != 3 || result.CharacterCount != 26 {
			t.Errorf("task %d result = %+v, want 3 words and 26 characters", task.ID, result)
		}
	}
}

func TestWorkerPoolRejectsDuplicateAndStoppedSubmissions(t *testing.T) {
	service := newTestService()
	pool, err := NewWorkerPool(service, 2, 2)
	if err != nil {
		t.Fatalf("create worker pool: %v", err)
	}

	task := newTestNote(service, "Duplicate")
	if err := pool.SubmitTask(task.ID); err != nil {
		t.Fatalf("submit task: %v", err)
	}
	if err := pool.SubmitTask(task.ID); err == nil {
		t.Fatal("expected duplicate submission to fail")
	}

	pool.Stop()
	pool.Stop()
	if err := pool.SubmitTask(task.ID); err == nil {
		t.Fatal("expected submission after shutdown to fail")
	}
}

func TestWorkerPoolConcurrentSubmitAndStop(t *testing.T) {
	service := newTestService()
	const taskCount = 32

	pool, err := NewWorkerPool(service, 2, taskCount)
	if err != nil {
		t.Fatalf("create worker pool: %v", err)
	}

	tasks := make([]*Task, 0, taskCount)
	for i := 0; i < taskCount; i++ {
		tasks = append(tasks, newTestNote(service, fmt.Sprintf("Concurrent shutdown %d", i)))
	}

	type submitOutcome struct {
		taskID int
		err    error
	}
	start := make(chan struct{})
	outcomes := make(chan submitOutcome, taskCount)
	var submitters sync.WaitGroup

	for _, task := range tasks {
		submitters.Add(1)
		go func(taskID int) {
			defer submitters.Done()
			<-start
			outcomes <- submitOutcome{taskID: taskID, err: pool.SubmitTask(taskID)}
		}(task.ID)
	}

	stopDone := make(chan struct{})
	go func() {
		<-start
		pool.Stop()
		close(stopDone)
	}()

	close(start)
	submitters.Wait()
	close(outcomes)
	<-stopDone

	submitted := make(map[int]error, taskCount)
	for outcome := range outcomes {
		submitted[outcome.taskID] = outcome.err
	}

	for _, task := range tasks {
		err, exists := submitted[task.ID]
		if !exists {
			t.Errorf("task %d has no submission outcome", task.ID)
			continue
		}

		stored, getErr := service.GetTask(task.ID)
		if getErr != nil {
			t.Fatalf("retrieve task %d: %v", task.ID, getErr)
		}

		if err == nil {
			if stored.State != StateCompleted {
				t.Errorf("accepted task %d state = %q, want %q", task.ID, stored.State, StateCompleted)
			}
			continue
		}

		if stored.State != StatePending {
			t.Errorf("rejected task %d state = %q, want %q", task.ID, stored.State, StatePending)
		}
	}
}

func TestWorkerPoolConcurrentRetrieval(t *testing.T) {
	service := newTestService()
	pool, err := NewWorkerPool(service, 3, 8)
	if err != nil {
		t.Fatalf("create worker pool: %v", err)
	}

	tasks := make([]*Task, 0, 8)
	for i := 0; i < 8; i++ {
		task := newTestNote(service, fmt.Sprintf("Concurrent %d", i))
		tasks = append(tasks, task)
		if err := pool.SubmitTask(task.ID); err != nil {
			t.Fatalf("submit task %d: %v", task.ID, err)
		}
	}

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, task := range tasks {
				if _, err := service.GetTask(task.ID); err != nil {
					t.Errorf("retrieve task %d: %v", task.ID, err)
				}
			}
		}()
	}
	wg.Wait()
	pool.Stop()
}

type blockingProcessor struct {
	started chan<- struct{}
	release <-chan struct{}
}

func (p blockingProcessor) Process(ctx context.Context) (any, error) {
	p.started <- struct{}{}
	select {
	case <-p.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return "processed", nil
}

func newBlockingTask(t *testing.T, service *Service, started chan<- struct{}, release <-chan struct{}) *Task {
	t.Helper()
	task := &Task{
		Type:    "blocking-test",
		Payload: blockingProcessor{started: started, release: release},
		State:   StatePending,
	}
	if err := service.store.Create(task); err != nil {
		t.Fatalf("create blocking task: %v", err)
	}
	return task
}

func waitForWorkers(t *testing.T, started <-chan struct{}, count int) {
	t.Helper()
	for i := 0; i < count; i++ {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for worker %d", i+1)
		}
	}
}

func TestWorkerPoolProcessesTasksConcurrently(t *testing.T) {
	service := newTestService()
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	pool, err := NewWorkerPool(service, 2, 2)
	if err != nil {
		t.Fatalf("create worker pool: %v", err)
	}

	first := newBlockingTask(t, service, started, release)
	second := newBlockingTask(t, service, started, release)
	if err := pool.SubmitTask(first.ID); err != nil {
		t.Fatalf("submit first task: %v", err)
	}
	if err := pool.SubmitTask(second.ID); err != nil {
		t.Fatalf("submit second task: %v", err)
	}

	waitForWorkers(t, started, 2)
	close(release)
	pool.Stop()

	for _, task := range []*Task{first, second} {
		processed, err := service.GetTask(task.ID)
		if err != nil {
			t.Fatalf("retrieve task %d: %v", task.ID, err)
		}
		if processed.State != StateCompleted {
			t.Errorf("task %d state = %q, want %q", task.ID, processed.State, StateCompleted)
		}
	}
}

func TestWorkerPoolRejectsFullQueue(t *testing.T) {
	service := newTestService()
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	pool, err := NewWorkerPool(service, 2, 1)
	if err != nil {
		t.Fatalf("create worker pool: %v", err)
	}

	first := newBlockingTask(t, service, started, release)
	second := newBlockingTask(t, service, started, release)
	third := newBlockingTask(t, service, started, release)
	fourth := newBlockingTask(t, service, started, release)

	if err := pool.SubmitTask(first.ID); err != nil {
		t.Fatalf("submit first active task: %v", err)
	}
	waitForWorkers(t, started, 1)
	if err := pool.SubmitTask(second.ID); err != nil {
		t.Fatalf("submit second active task: %v", err)
	}
	waitForWorkers(t, started, 1)

	if err := pool.SubmitTask(third.ID); err != nil {
		t.Fatalf("submit queued task: %v", err)
	}
	if err := service.DeleteTask(first.ID); err == nil {
		t.Fatal("expected deletion of a processing task to fail")
	}
	if err := service.DeleteTask(third.ID); err == nil {
		t.Fatal("expected deletion of a queued task to fail")
	}
	if err := pool.SubmitTask(fourth.ID); err == nil {
		t.Fatal("expected full queue submission to fail")
	}

	if task, err := service.GetTask(fourth.ID); err != nil {
		t.Fatalf("retrieve rejected task: %v", err)
	} else if task.State != StatePending {
		t.Errorf("rejected task state = %q, want %q", task.State, StatePending)
	}

	close(release)
	pool.Stop()
}

type failingProcessor struct{}

func (failingProcessor) Process(context.Context) (any, error) {
	return nil, errors.New("deliberate processing failure")
}

func TestWorkerPoolExposesProcessingFailure(t *testing.T) {
	service := newTestService()
	pool, err := NewWorkerPool(service, 2, 1)
	if err != nil {
		t.Fatalf("create worker pool: %v", err)
	}

	task := &Task{
		Type:    "failing-test",
		Payload: failingProcessor{},
		State:   StatePending,
	}
	if err := service.store.Create(task); err != nil {
		t.Fatalf("create failing task: %v", err)
	}
	if err := pool.SubmitTask(task.ID); err != nil {
		t.Fatalf("submit failing task: %v", err)
	}
	pool.Stop()

	processed, err := service.GetTask(task.ID)
	if err != nil {
		t.Fatalf("retrieve failed task: %v", err)
	}
	if processed.State != StatePending {
		t.Errorf("failed task state = %q, want %q", processed.State, StatePending)
	}
	if processed.ProcessingError != "deliberate processing failure" {
		t.Errorf("processing error = %q, want %q", processed.ProcessingError, "deliberate processing failure")
	}
	if processed.Result != nil {
		t.Errorf("failed task result = %v, want nil", processed.Result)
	}
}
