package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func newTestAPI(t *testing.T, workers, queueCapacity int) (*Service, *WorkerPool, http.Handler) {
	t.Helper()
	service := newTestService()
	pool, err := NewWorkerPool(service, workers, queueCapacity)
	if err != nil {
		t.Fatalf("create worker pool: %v", err)
	}
	handler, err := NewHTTPHandler(service, pool)
	if err != nil {
		pool.Stop()
		t.Fatalf("create HTTP handler: %v", err)
	}
	t.Cleanup(func() {
		pool.Stop()
	})
	return service, pool, handler
}

func performJSONRequest(handler http.Handler, method, target string, body any) *httptest.ResponseRecorder {
	var requestBody bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&requestBody).Encode(body)
	}
	request := httptest.NewRequest(method, target, &requestBody)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestHTTPCreateAndRetrieveTask(t *testing.T) {
	service, _, handler := newTestAPI(t, 2, 4)

	created := performJSONRequest(handler, http.MethodPost, "/tasks", map[string]any{
		"type": "note",
		"payload": map[string]any{
			"title": "Go",
			"body":  "Learn context cancellation",
		},
	})
	if created.Code != http.StatusAccepted {
		t.Fatalf("POST status = %d, want %d: %s", created.Code, http.StatusAccepted, created.Body)
	}

	var response taskResponse
	if err := json.Unmarshal(created.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if response.ID <= 0 || response.State != StateQueued && response.State != StateProcessing && response.State != StateCompleted {
		t.Fatalf("unexpected create response: %+v", response)
	}

	request := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/tasks/%d?wait=true&timeout=2s", response.ID), nil)
	result := httptest.NewRecorder()
	handler.ServeHTTP(result, request)
	if result.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want %d: %s", result.Code, http.StatusOK, result.Body)
	}
	if err := json.Unmarshal(result.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode task response: %v", err)
	}
	if response.State != StateCompleted {
		t.Fatalf("task state = %q, want %q", response.State, StateCompleted)
	}
	noteResult, ok := response.Result.(map[string]any)
	if !ok || noteResult["word_count"] != float64(3) || noteResult["character_count"] != float64(26) {
		t.Fatalf("HTTP result = %#v, want 3 words and 26 characters", response.Result)
	}

	stored, err := service.GetTask(response.ID)
	if err != nil {
		t.Fatalf("get stored task: %v", err)
	}
	note, ok := stored.Result.(NoteResult)
	if !ok || note.WordCount != 3 || note.CharacterCount != 26 {
		t.Fatalf("stored result = %#v, want 3 words and 26 characters", stored.Result)
	}
}

func TestHTTPCreateSupportsEveryDomainType(t *testing.T) {
	service, pool, handler := newTestAPI(t, 3, 4)
	requests := []string{
		`{"type":"habit","payload":{"name":"Reading","title":"Books","body":"Read daily","completed_days":3,"total_days":7}}`,
		`{"type":"note","payload":{"title":"Go","body":"Learn Go"}}`,
		`{"type":"todo","payload":{"title":"Assignment","body":"Finish project","priority":"high"}}`,
	}
	for _, body := range requests {
		request := httptest.NewRequest(http.MethodPost, "/tasks", bytes.NewBufferString(body))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusAccepted {
			t.Errorf("POST status = %d, want %d: %s", response.Code, http.StatusAccepted, response.Body)
		}
	}

	if err := pool.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown worker pool: %v", err)
	}
	tasks, err := service.GetAllTasks()
	if err != nil {
		t.Fatalf("list tasks: %v", err)
	}
	if len(tasks) != len(requests) {
		t.Fatalf("stored tasks = %d, want %d", len(tasks), len(requests))
	}
	for _, task := range tasks {
		if task.State != StateCompleted {
			t.Errorf("task %d state = %q, want %q", task.ID, task.State, StateCompleted)
		}
	}
}

func TestHTTPRejectsInvalidAndMalformedRequests(t *testing.T) {
	_, _, handler := newTestAPI(t, 2, 4)

	tests := []struct {
		name string
		body string
	}{
		{
			name: "invalid note",
			body: `{"type":"note","payload":{"title":" ","body":"text"}}`,
		},
		{
			name: "malformed JSON",
			body: `{"type":"note","payload":`,
		},
		{
			name: "unknown type",
			body: `{"type":"unknown","payload":{}}`,
		},
		{
			name: "extra JSON value",
			body: `{"type":"note","payload":{"title":"t","body":"b"}} {}`,
		},
		{
			name: "unknown payload field",
			body: `{"type":"note","payload":{"title":"t","body":"b","unexpected":true}}`,
		},
		{
			name: "null payload",
			body: `{"type":"note","payload":null}`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/tasks", bytes.NewBufferString(test.body))
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want %d: %s", response.Code, http.StatusBadRequest, response.Body)
			}
		})
	}
}

func TestHTTPTaskNotFoundAndInvalidID(t *testing.T) {
	_, _, handler := newTestAPI(t, 2, 2)

	for _, test := range []struct {
		path string
		want int
	}{
		{path: "/tasks/999", want: http.StatusNotFound},
		{path: "/tasks/nope", want: http.StatusBadRequest},
	} {
		response := performJSONRequest(handler, http.MethodGet, test.path, nil)
		if response.Code != test.want {
			t.Errorf("GET %s status = %d, want %d", test.path, response.Code, test.want)
		}
	}
}

func TestHTTPMethodNotAllowed(t *testing.T) {
	_, _, handler := newTestAPI(t, 2, 2)
	response := performJSONRequest(handler, http.MethodPut, "/tasks", map[string]string{"value": "ignored"})
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT status = %d, want %d", response.Code, http.StatusMethodNotAllowed)
	}
}

func TestHTTPConcurrentTaskCreation(t *testing.T) {
	service, pool, handler := newTestAPI(t, 3, 32)
	server := httptest.NewServer(handler)
	defer server.Close()

	const count = 24
	var wg sync.WaitGroup
	errs := make(chan error, count)
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			body := fmt.Sprintf(
				`{"type":"note","payload":{"title":"note-%d","body":"parallel requests"}}`,
				i,
			)
			response, err := http.Post(server.URL+"/tasks", "application/json", bytes.NewBufferString(body))
			if err != nil {
				errs <- err
				return
			}
			defer response.Body.Close()
			if response.StatusCode != http.StatusAccepted {
				errs <- fmt.Errorf("request %d returned %d", i, response.StatusCode)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}

	if err := pool.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown worker pool: %v", err)
	}
	tasks, err := service.GetAllTasks()
	if err != nil {
		t.Fatalf("list tasks: %v", err)
	}
	if len(tasks) != count {
		t.Fatalf("stored tasks = %d, want %d", len(tasks), count)
	}
	for _, task := range tasks {
		if task.State != StateCompleted {
			t.Errorf("task %d state = %q, want %q", task.ID, task.State, StateCompleted)
		}
	}
}

func TestHTTPQueueFullAndSubmissionAfterShutdown(t *testing.T) {
	service, pool, handler := newTestAPI(t, 2, 1)
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	first := newBlockingTask(t, service, started, release)
	second := newBlockingTask(t, service, started, release)
	if err := pool.SubmitTask(first.ID); err != nil {
		t.Fatalf("submit first task: %v", err)
	}
	waitForWorkers(t, started, 1)
	if err := pool.SubmitTask(second.ID); err != nil {
		t.Fatalf("submit second task: %v", err)
	}
	waitForWorkers(t, started, 1)

	third := newBlockingTask(t, service, started, release)
	if err := pool.SubmitTask(third.ID); err != nil {
		t.Fatalf("fill queue: %v", err)
	}
	fourth := performJSONRequest(handler, http.MethodPost, "/tasks", map[string]any{
		"type":    "note",
		"payload": map[string]any{"title": "third", "body": "queue is full"},
	})
	if fourth.Code != http.StatusServiceUnavailable {
		t.Fatalf("full queue status = %d, want %d", fourth.Code, http.StatusServiceUnavailable)
	}
	tasks, err := service.GetAllTasks()
	if err != nil {
		t.Fatalf("list tasks after full queue rejection: %v", err)
	}
	if len(tasks) != 3 {
		t.Fatalf("stored tasks after rejected request = %d, want 3", len(tasks))
	}

	pool.BeginShutdown()
	afterStop := performJSONRequest(handler, http.MethodPost, "/tasks", map[string]any{
		"type":    "note",
		"payload": map[string]any{"title": "after stop", "body": "rejected"},
	})
	if afterStop.Code != http.StatusServiceUnavailable {
		t.Fatalf("post-shutdown status = %d, want %d", afterStop.Code, http.StatusServiceUnavailable)
	}

	close(release)
	if err := pool.Shutdown(context.Background()); err != nil {
		t.Fatalf("finish pool shutdown: %v", err)
	}
}

func TestHTTPWaitCancellationAndTimeout(t *testing.T) {
	service, _, handler := newTestAPI(t, 2, 2)
	task, err := service.CreateTask(TypeNote, Note{Title: "Pending", Body: "Await result"})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	canceledRequest := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/tasks/%d?wait=true", task.ID), nil).
		WithContext(canceledCtx)
	canceledResponse := httptest.NewRecorder()
	handler.ServeHTTP(canceledResponse, canceledRequest)
	if canceledResponse.Code != http.StatusRequestTimeout {
		t.Fatalf("canceled wait status = %d, want %d", canceledResponse.Code, http.StatusRequestTimeout)
	}

	timeoutResponse := performJSONRequest(
		handler,
		http.MethodGet,
		fmt.Sprintf("/tasks/%d?wait=true&timeout=15ms", task.ID),
		nil,
	)
	if timeoutResponse.Code != http.StatusRequestTimeout {
		t.Fatalf("timed wait status = %d, want %d", timeoutResponse.Code, http.StatusRequestTimeout)
	}
	if task.State != StatePending {
		t.Errorf("waiting changed task state to %q; want %q", task.State, StatePending)
	}
}

func TestHTTPCreateRequestCancellationDoesNotAcceptTask(t *testing.T) {
	service, _, handler := newTestAPI(t, 2, 2)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	request := httptest.NewRequest(
		http.MethodPost,
		"/tasks",
		bytes.NewBufferString(`{"type":"note","payload":{"title":"cancelled","body":"request"}}`),
	).WithContext(ctx)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusRequestTimeout {
		t.Fatalf("canceled submit status = %d, want %d", response.Code, http.StatusRequestTimeout)
	}
	tasks, err := service.GetAllTasks()
	if err != nil {
		t.Fatalf("list tasks: %v", err)
	}
	if len(tasks) != 0 {
		t.Fatalf("canceled submission left %d stored tasks, want none", len(tasks))
	}
}

func TestAcceptedHTTPTaskSurvivesRequestCancellation(t *testing.T) {
	service, pool, handler := newTestAPI(t, 2, 1)
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseWorkers := func() {
		releaseOnce.Do(func() {
			close(release)
		})
	}
	defer releaseWorkers()

	first := newBlockingTask(t, service, started, release)
	second := newBlockingTask(t, service, started, release)
	if err := pool.SubmitTask(first.ID); err != nil {
		t.Fatalf("submit first blocking task: %v", err)
	}
	waitForWorkers(t, started, 1)
	if err := pool.SubmitTask(second.ID); err != nil {
		t.Fatalf("submit second blocking task: %v", err)
	}
	waitForWorkers(t, started, 1)

	requestCtx, cancelRequest := context.WithCancel(context.Background())
	request := httptest.NewRequest(
		http.MethodPost,
		"/tasks",
		bytes.NewBufferString(`{"type":"note","payload":{"title":"Accepted","body":"survives disconnect"}}`),
	).WithContext(requestCtx)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("POST status = %d, want %d: %s", response.Code, http.StatusAccepted, response.Body)
	}

	var created taskResponse
	if err := json.Unmarshal(response.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if created.State != StateQueued {
		t.Fatalf("accepted task state = %q, want %q while workers are occupied", created.State, StateQueued)
	}

	cancelRequest()
	releaseWorkers()

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelShutdown()
	if err := pool.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("shutdown worker pool: %v", err)
	}

	processed, err := service.GetTask(created.ID)
	if err != nil {
		t.Fatalf("retrieve accepted task: %v", err)
	}
	if processed.State != StateCompleted {
		t.Fatalf("accepted task state after request cancellation = %q, want %q", processed.State, StateCompleted)
	}
	if _, ok := processed.Result.(NoteResult); !ok {
		t.Fatalf("accepted task result = %T, want NoteResult", processed.Result)
	}
	if processed.ProcessingError != "" {
		t.Fatalf("accepted task processing error = %q, want none", processed.ProcessingError)
	}
}

func TestWorkerPoolShutdownDeadlineCancelsProcessing(t *testing.T) {
	service, pool, _ := newTestAPI(t, 2, 2)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	task := newBlockingTask(t, service, started, release)
	if err := pool.SubmitTask(task.ID); err != nil {
		t.Fatalf("submit task: %v", err)
	}
	waitForWorkers(t, started, 1)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err := pool.Shutdown(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown error = %v, want deadline exceeded", err)
	}
	if err := pool.Shutdown(context.Background()); err != nil {
		t.Fatalf("wait for canceled workers: %v", err)
	}

	stored, err := service.GetTask(task.ID)
	if err != nil {
		t.Fatalf("retrieve task: %v", err)
	}
	if stored.State == StateCompleted {
		t.Fatal("canceled task was marked completed")
	}
	if stored.ProcessingError == "" {
		t.Fatal("expected cancellation error to be recorded")
	}
}

func TestHTTPServerGracefulShutdownWaitsForRequestAndWorker(t *testing.T) {
	service, pool, handler := newTestAPI(t, 2, 2)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	task := newBlockingTask(t, service, started, release)
	if err := pool.SubmitTask(task.ID); err != nil {
		t.Fatalf("submit task: %v", err)
	}
	waitForWorkers(t, started, 1)

	handlerStarted := make(chan struct{})
	wrappedHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(handlerStarted)
		handler.ServeHTTP(w, r)
	})
	server := httptest.NewUnstartedServer(wrappedHandler)
	server.Start()
	defer server.Close()

	responseDone := make(chan error, 1)
	go func() {
		response, err := http.Get(fmt.Sprintf("%s/tasks/%d?wait=true&timeout=2s", server.URL, task.ID))
		if err != nil {
			responseDone <- err
			return
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			responseDone <- fmt.Errorf("GET returned %d", response.StatusCode)
			return
		}
		responseDone <- nil
	}()
	<-handlerStarted

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	serverShutdown := make(chan error, 1)
	go func() {
		serverShutdown <- server.Config.Shutdown(ctx)
	}()

	close(release)
	if err := <-responseDone; err != nil {
		t.Fatalf("waiting HTTP request: %v", err)
	}
	if err := <-serverShutdown; err != nil {
		t.Fatalf("HTTP server shutdown: %v", err)
	}
	if err := pool.Shutdown(ctx); err != nil {
		t.Fatalf("worker pool shutdown: %v", err)
	}
}
